package setup_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

const typedSecret = "a-secret-1"

// services are the ones that Croft knows in these tests.
var services = pack.Known{
	pack.UsenetProvider: {
		{ID: "quick", Name: "Quick News", Site: "quick.example.test", Values: map[string]string{"address": "news.quick.example.test"}},
		{ID: "slow", Name: "Slow News", Site: "slow.example.test", Values: map[string]string{"address": "news.slow.example.test"}},
	},
	pack.UsenetIndexer: {
		{ID: "finder", Name: "Finder", Site: "finder.example.test", Values: map[string]string{"address": "https://api.finder.example.test"}},
		{ID: "open", Name: "Open Finder", Site: "open.example.test", Values: map[string]string{"address": "https://open.example.test", "key": ""}},
	},
}

// account is what somebody types for the login and the provider.
func account(change ...[2]string) map[string]string {
	typed := map[string]string{
		"login.name": "sam", "login.password": typedSecret,
		"usenet-provider.address": "news.example.test", "usenet-provider.name": "sam@example.test", "usenet-provider.password": typedSecret + "-2", "usenet-provider.connections": "20",
	}
	for _, c := range change {
		typed[c[0]] = c[1]
	}
	return typed
}

// asking is a stack whose loader takes a login and a usenet provider.
func asking(t *testing.T, apps string) setup.Stack {
	t.Helper()
	known := packs(t)
	for i := range known {
		p := &known[i]
		if p.ID != "loader" {
			continue
		}
		p.Calls["accounts"] = pack.Call{Get: "/accounts"}
		p.Calls["settings"] = pack.Call{Get: "/settings"}
		p.Calls["join"] = pack.Call{Post: "/join", Body: map[string]any{"name": "{login.name}", "password": "{login.password}"}}
		p.Calls["save"] = pack.Call{Patch: "/settings", Body: map[string]any{
			"revision": "{answer revision}", "host": "{usenet-provider.host}", "port": "{usenet-provider.port}", "tls": "{usenet-provider.encrypted}",
			"user": "{usenet-provider.name}", "password": "{usenet-provider.password}", "most": "{usenet-provider.connections}",
		}}
		p.Calls["try"] = pack.Call{Post: "/try", Body: map[string]any{"password": "{usenet-provider.password}"}}
		p.Run.Accounts = []pack.Account{
			{Ask: pack.UsenetProvider, Call: "save", List: "settings", Each: "providers", Try: &pack.Try{Call: "try", Wrong: "error"}},
			{Ask: pack.Login, Call: "join", List: "accounts", Each: ".", Same: []pack.Test{{At: "taken", Is: true}}},
		}
		p.Run.Finish, p.Run.Left = "Make an account in the loader.", ""
	}
	s, err := setup.Read([]byte(wanted(apps, "")), known)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAccounts(t *testing.T) {
	plan := func(t *testing.T, typed map[string]string) (setup.Work, []engine.Step) {
		t.Helper()
		s := asking(t, "keeper, loader")
		if err := s.Take(typed, services); err != nil {
			t.Fatal(err)
		}
		work, err := s.Work(nil, running(nil))
		if err != nil {
			t.Fatal(err)
		}
		return work, slices.DeleteFunc(slices.Clone(work.Steps), func(step engine.Step) bool { return step.Entry == nil || !step.Entry.Asked })
	}
	work, asked := plan(t, account())
	if len(asked) != 2 || asked[0].Entry.Patch != "/settings" || asked[1].Entry.Post != "/join" {
		t.Fatalf("Croft would do %+v", asked)
	}
	// The apps are connected first.
	if last := work.Steps[len(work.Steps)-1]; last.Entry != asked[1].Entry {
		t.Errorf("the last step is %q", last.Say())
	}
	const want = `{"host":"news.example.test","most":20,"password":"{typed usenet-provider.password}","port":563,"revision":"{answer revision}","tls":true,"user":"sam@example.test"}`
	if e := asked[0].Entry; string(e.Body) != want || string(e.Try.Body) != `{"password":"{typed usenet-provider.password}"}` {
		t.Errorf("the provider is %s, and Croft tries %s", e.Body, e.Try.Body)
	}
	if say := asked[0].Say(); say != "Add your usenet provider to Loader, once it answers." {
		t.Errorf("it says %q", say)
	}
	if text, err := json.Marshal(work); err != nil || strings.Contains(string(text), typedSecret) || strings.Contains(asked[0].Command()+asked[1].Command(), typedSecret) {
		t.Errorf("the plan holds the password: %s, %v", text, err)
	}
	if slices.Contains(work.Finish, "Make an account in the loader.") {
		t.Errorf("there is nothing left to do in the loader, and Croft says %q", work.Finish)
	}

	// Without one of them, there is.
	typed := account()
	for name := range typed {
		if strings.HasPrefix(name, "login.") {
			typed[name] = ""
		}
	}
	if work, asked = plan(t, typed); len(asked) != 1 || !slices.Contains(work.Finish, "Make an account in the loader.") {
		t.Errorf("without a login: %+v, %q", asked, work.Finish)
	}
	if _, asked = plan(t, account([2]string{"usenet-provider.address", "news.example.test:119"})); !strings.Contains(string(asked[0].Entry.Body), `"port":119,"revision":"{answer revision}","tls":false`) {
		t.Errorf("without encryption: %s", asked[0].Entry.Body)
	}
}

func TestAccountsSayWhatIsWrong(t *testing.T) {
	for want, typed := range map[string]map[string]string{
		"your usenet provider has no password":                             account([2]string{"usenet-provider.password", ""}),
		"your login has no name":                                           account([2]string{"login.name", ""}),
		"needs at least 8 characters":                                      account([2]string{"login.password", "short"}),
		"must be a name such as news.example.com":                          account([2]string{"usenet-provider.address", "https://news.example.test"}),
		"a port that isn't a number":                                       account([2]string{"usenet-provider.address", "news.example.test:x"}),
		"a number from 1 to 500":                                           account([2]string{"usenet-provider.connections", "many"}),
		"the username has a space at the start":                            account([2]string{"usenet-provider.name", "sam "}),
		"the password has a space at the start or the end, a line break":   account([2]string{"usenet-provider.password", typedSecret + "\nx"}),
		`doesn't ask for "login.color"`:                                    account([2]string{"login.color", "red"}),
		"none of these apps needs your usenet indexer":                     account([2]string{"usenet-indexer.address", "https://indexer.example.test"}, [2]string{"usenet-indexer.key", typedSecret}),
		"must be such as https://indexer.example.com, without a key in it": {"usenet-indexer.address": "https://indexer.example.test/?apikey=" + typedSecret, "usenet-indexer.key": typedSecret},
	} {
		s := asking(t, "keeper, loader")
		if strings.Contains(want, "without a key") {
			for i := range s.Apps {
				s.Apps[i].Run.Accounts = append(s.Apps[i].Run.Accounts, pack.Account{Ask: pack.UsenetIndexer})
			}
		}
		err := s.Take(typed, services)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), typedSecret) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// several is a stack in which two apps take providers, and one takes indexers.
func several(t *testing.T, apps, more string) (setup.Stack, []pack.Pack) {
	t.Helper()
	known := packs(t)
	server := map[string]any{
		"id": "{usenet-provider.id}", "name": "{usenet-provider.title}", "host": "{usenet-provider.host}", "port": "{usenet-provider.port}",
		"user": "{usenet-provider.name}", "password": "{usenet-provider.password}", "most": "{usenet-provider.connections}", "order": "{usenet-provider.priority}",
	}
	for i := range known {
		p := &known[i]
		switch p.ID {
		case "loader", "fountain":
			p.Calls["servers"] = pack.Call{Get: "/servers", Query: map[string]string{"mode": "list"}}
			p.Calls["save"] = pack.Call{Post: "/servers", Body: server, Form: true}
			p.Calls["remove"] = pack.Call{Post: "/remove", Body: map[string]any{"id": "{usenet-provider.id}"}, Form: true}
			p.Run.Accounts = []pack.Account{{
				Ask: pack.UsenetProvider, Call: "save", List: "servers", Each: ".", Same: []pack.Test{{At: "host", Is: "{usenet-provider.host}"}},
				Undo: "remove", Ours: []pack.Test{{At: "id", Is: "{usenet-provider.id}"}},
			}}
		case "keeper":
			p.Calls["sites"] = pack.Call{Get: "/sites"}
			p.Calls["add-site"] = pack.Call{Post: "/sites", Body: map[string]any{"name": "{usenet-indexer.host}", "at": "{usenet-indexer.address}", "key": "{usenet-indexer.key}"}}
			p.Calls["remove-site"] = pack.Call{Delete: "/sites/{id}"}
			p.Run.Accounts = []pack.Account{{
				Ask: pack.UsenetIndexer, Call: "add-site", List: "sites", Each: ".", Same: []pack.Test{{At: "at", Is: "{usenet-indexer.address}"}},
				Undo: "remove-site", Ours: []pack.Test{{At: "name", Is: "{usenet-indexer.host}"}},
			}}
		}
	}
	s, err := setup.Read([]byte(wanted(apps, more)), known)
	if err != nil {
		t.Fatal(err)
	}
	return s, known
}

// login is what somebody types for one provider.
func login(id, connections string, more ...string) map[string]string {
	name := "usenet-provider@" + id + "."
	typed := map[string]string{name + "name": "sam", name + "password": typedSecret + "-" + id, name + "connections": connections}
	for pair := range slices.Chunk(more, 2) {
		typed[name+pair[0]] = pair[1]
	}
	return typed
}

func together(all ...map[string]string) map[string]string {
	typed := map[string]string{}
	for _, one := range all {
		maps.Copy(typed, one)
	}
	return typed
}

// asked lists what goes into the apps, as "app: body".
func asked(work setup.Work) []string {
	var list []string
	for _, step := range work.Steps {
		if step.Entry != nil && step.Entry.Asked {
			list = append(list, step.Entry.App+": "+string(step.Entry.Body))
		}
	}
	return list
}

func contains(t *testing.T, got []string, want ...[]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d entries, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		for _, part := range want[i] {
			if !strings.Contains(got[i], part) {
				t.Errorf("entry %d is %s, without %s", i+1, got[i], part)
			}
		}
	}
}

func TestSeveralAccounts(t *testing.T) {
	s, _ := several(t, "keeper, loader, fountain", "")
	typed := together(login("quick", "9", "role", "backup"), login("slow", "20", "role", "main"), login("other", "4", "address", "News.Example.test:443"), map[string]string{
		"usenet-indexer@finder.key": typedSecret, "usenet-indexer@open.key": "",
		"usenet-indexer@other.address": "https://one.example.test/", "usenet-indexer@other.key": typedSecret,
		"usenet-indexer@other-2.address": "https://two.example.test",
	})
	if err := s.Take(typed, services); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, running(nil))
	if err != nil {
		t.Fatal(err)
	}
	// The apps share what a provider allows. The first one gets the odd connection.
	contains(t, asked(work),
		[]string{"Loader: ", `"host":"news.slow.example.test"`, `"most":10`, `"order":0`, `"name":"Slow News"`, `"password":"{typed usenet-provider@slow.password}"`},
		[]string{"Fountain: ", `"host":"news.slow.example.test"`, `"most":10`, `"order":0`},
		[]string{"Loader: ", `"host":"news.quick.example.test"`, `"most":5`, `"order":1`, `"port":563`},
		[]string{"Fountain: ", `"host":"news.quick.example.test"`, `"most":4`, `"order":1`},
		[]string{"Loader: ", `"host":"news.example.test"`, `"most":2`, `"order":1`, `"port":443`, `"password":"{typed usenet-provider@other.password}"`},
		[]string{"Fountain: ", `"host":"news.example.test"`, `"most":2`},
		[]string{"Keeper: ", `"at":"https://api.finder.example.test"`, `"key":"{typed usenet-indexer@finder.key}"`},
		[]string{"Keeper: ", `"at":"https://open.example.test"`, `"key":""`},
		[]string{"Keeper: ", `"at":"https://one.example.test"`, `"key":"{typed usenet-indexer@other.key}"`},
		[]string{"Keeper: ", `"at":"https://two.example.test"`, `"key":""`},
	)
	if want := "Loader and Fountain share the 9 connections of your backup usenet provider Quick News."; !strings.Contains(work.Say, want) {
		t.Errorf("it says %q, without %q", work.Say, want)
	}
	text, err := json.Marshal(work)
	if err != nil {
		t.Fatal(err)
	}
	sum, err := s.Summary()
	if err != nil {
		t.Fatal(err)
	}
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range work.Steps {
		text = append(text, step.Say()+step.Command()...)
	}
	if all := string(text) + string(file) + strings.Join(sum.Accounts, " "); strings.Contains(all, typedSecret) {
		t.Errorf("a password got out: %s", all)
	}
	if !slices.Contains(sum.Accounts, "Fountain gets your backup usenet provider Quick News") || !slices.Contains(sum.Accounts, "Keeper gets your usenet indexer two.example.test") {
		t.Errorf("the summary says %q", sum.Accounts)
	}
	if !strings.Contains(string(file), "- news.slow.example.test\n") {
		t.Errorf("the Compose file doesn't list the accounts:\n%s", file)
	}
}

// With no role, the first provider that Croft lists is the main one, and one
// app gets every connection.
func TestFirstProviderIsTheMainOne(t *testing.T) {
	s, _ := several(t, "keeper, loader", "")
	if err := s.Take(together(login("slow", "20"), login("quick", "9")), services); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, running(nil))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, asked(work), []string{"news.quick", `"most":9`, `"order":0`}, []string{"news.slow", `"most":20`, `"order":1`})
	if strings.Contains(work.Say, "share") {
		t.Errorf("it says %q", work.Say)
	}
}

func TestSeveralAccountsSayWhatIsWrong(t *testing.T) {
	for name, tt := range map[string]struct {
		typed map[string]string
		want  string
	}{
		"no password":            {login("quick", "9", "password", ""), "your usenet provider Quick News has no password"},
		"a service without key":  {map[string]string{"usenet-indexer@finder.address": "https://api.finder.example.test"}, "your usenet indexer Finder has no API key"},
		"two main ones":          {together(login("quick", "9", "role", "main"), login("slow", "9", "role", "main")), "can't both be the main one"},
		"another role":           {login("quick", "9", "role", typedSecret), "can only be main or backup"},
		"nobody knows it":        {login("nobody", "9"), `doesn't ask for "usenet-provider@nobody.`},
		"no such number":         {login("other-1", "9"), `doesn't ask for "usenet-provider@other-1.`},
		"several logins":         {map[string]string{"login@other.name": "sam"}, `doesn't ask for "login@other.name"`},
		"an indexer with a role": {map[string]string{"usenet-indexer@finder.role": "main"}, `doesn't ask for "usenet-indexer@finder.role"`},
		"the same one twice":     {together(login("quick", "9"), login("other", "9", "address", "news.quick.example.test")), "your usenet provider news.quick.example.test is there twice"},
		"only a backup":          {login("quick", "9", "role", "backup"), "no other usenet provider is the main one"},
		"too few connections":    {login("quick", "1"), "Loader and Fountain need at least one connection each, and news.quick.example.test allows only 1"},
	} {
		s, _ := several(t, "keeper, loader, fountain", "")
		err := s.Take(tt.typed, services)
		if err == nil {
			_, err = s.Work(nil, running(nil))
		}
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), typedSecret) {
			t.Errorf("%s: want %q, got %v", name, tt.want, err)
		}
	}
}

// With nothing but a role, the person skipped the provider.
func TestSkippedAccounts(t *testing.T) {
	s, _ := several(t, "keeper, loader", "")
	if err := s.Take(map[string]string{"usenet-provider@quick.role": "main", "usenet-provider@quick.name": "", "usenet-indexer@finder.key": ""}, services); err != nil {
		t.Fatal(err)
	}
	if work, err := s.Work(nil, running(nil)); err != nil || len(asked(work)) != 0 {
		t.Errorf("Croft would add %q, %v", asked(work), err)
	}
}

// has is a stack that Croft built with these accounts, as it reads it back.
func has(t *testing.T, apps string, typed map[string]string) (*setup.Stack, []pack.Pack) {
	t.Helper()
	s, known := several(t, apps, "")
	if err := s.Take(typed, services); err != nil {
		t.Fatal(err)
	}
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(file, known)
	if err != nil {
		t.Fatal(err)
	}
	return &old, known
}

func TestAnotherProviderLater(t *testing.T) {
	const apps = "keeper, loader, fountain"
	old, _ := has(t, apps, login("quick", "10"))
	s, _ := several(t, apps, "")
	if err := s.Take(login("slow", "6"), services); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(old, running(old))
	if err != nil {
		t.Fatal(err)
	}
	contains(t, asked(work), []string{"Loader", "news.slow", `"most":3`, `"order":1`}, []string{"Fountain", "news.slow", `"most":3`, `"order":1`})
	if want := "Change the stack in /srv/media: add your backup usenet provider Slow News."; work.Title != want {
		t.Errorf("the title is %q, want %q", work.Title, want)
	}
	var back []string
	for _, b := range work.Back {
		if b.Entry != nil {
			back = append(back, string(b.Do)+" "+b.Entry.What+" from "+b.Entry.App)
		}
	}
	if want := []string{"remove your backup usenet provider Slow News from Loader", "remove your backup usenet provider Slow News from Fountain"}; !slices.Equal(back, want) {
		t.Errorf("undo would %q, want %q", back, want)
	}

	// The same one again is no news, so undo must leave it.
	s, _ = several(t, apps, "")
	if err := s.Take(login("quick", "10"), services); err != nil {
		t.Fatal(err)
	}
	if work, err = s.Work(old, running(old)); err != nil || len(work.Back) != 0 || len(asked(work)) != 2 {
		t.Errorf("the same provider again: %q, back %+v, %v", asked(work), work.Back, err)
	}
	// A second main one would ask both at once.
	s, _ = several(t, apps, "")
	if err := s.Take(login("slow", "6", "role", "main"), services); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Work(old, running(old)); err == nil || !strings.Contains(err.Error(), "news.quick.example.test is your main usenet provider already") {
		t.Errorf("a second main one: %v", err)
	}
}

// An app that is there keeps its connections, so a new one must not take the same ones.
func TestAnotherAppForTheSameProvider(t *testing.T) {
	old, _ := has(t, "keeper, loader", login("quick", "10"))
	s, _ := several(t, "keeper, loader, fountain", "")
	if err := s.Take(login("quick", "10"), services); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Work(old, running(old)); err == nil || !strings.Contains(err.Error(), "Loader has its connections to news.quick.example.test already") || !strings.Contains(err.Error(), "to Fountain on its own page") {
		t.Errorf("got %v", err)
	}
}

func TestTakeAnAccountAway(t *testing.T) {
	const apps = "keeper, loader, fountain"
	old, known := has(t, apps, together(login("quick", "10"), login("slow", "10"), map[string]string{"usenet-indexer@finder.key": typedSecret, "usenet-indexer@open.key": ""}))
	away := func(more string) (setup.Work, []engine.Step) {
		t.Helper()
		s, err := setup.Read([]byte(wanted(apps, more)), known)
		if err != nil {
			t.Fatal(err)
		}
		work, err := s.Work(old, running(old))
		if err != nil {
			t.Fatal(err)
		}
		return work, slices.DeleteFunc(slices.Clone(work.Steps), func(step engine.Step) bool { return step.Do != engine.Remove })
	}
	// A croft.yaml from before there was a list says nothing about them.
	if work, gone := away(""); len(gone) != 0 || work.Title != "Make sure that the stack in /srv/media is as croft.yaml says." {
		t.Errorf("without a list, Croft would %q and take %d away", work.Title, len(gone))
	}
	work, gone := away("accounts: {usenet-provider: [news.quick.example.test], usenet-indexer: [\"https://open.example.test\"]}")
	var say []string
	for _, step := range gone {
		say = append(say, step.Entry.App+" "+step.Entry.What+" "+step.Command())
	}
	if len(gone) != 3 || !strings.Contains(say[0], "Loader news.slow.example.test POST /remove to container croft-loader, with {\"id\":\"") || !strings.Contains(say[1], "Fountain news.slow") || !strings.Contains(say[2], "DELETE /sites/{id} to container croft-keeper") {
		t.Errorf("Croft would %q", say)
	}
	if want := "remove news.slow.example.test and https://api.finder.example.test."; !strings.Contains(work.Title, want) {
		t.Errorf("the title is %q, without %q", work.Title, want)
	}
	// Croft has no password to put it back with, and says so before anybody approves.
	if want := "Croft keeps no logins, so it can't put news.slow.example.test and https://api.finder.example.test back."; !strings.Contains(work.Undo, want) {
		t.Errorf("about undo it says %q", work.Undo)
	}
	// An empty list means none at all.
	if _, gone := away("accounts: {usenet-provider: []}"); len(gone) != 4 {
		t.Errorf("with an empty list, Croft would take %d away", len(gone))
	}
}

// croft.yaml can name an account that Croft has no login for, such as after an undo.
func TestListedWithoutALogin(t *testing.T) {
	_, known := has(t, "keeper, loader", nil)
	s, err := setup.Read([]byte(wanted("keeper, loader", "accounts: {usenet-provider: [News.Example.test]}")), known)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, running(nil))
	if want := "Croft has no login for news.example.test. If your apps don't have it yet, add it there."; err != nil || !strings.Contains(work.Say, want) || len(asked(work)) != 0 {
		t.Errorf("it says %q, %v", work.Say, err)
	}
	old, _ := has(t, "keeper, loader", together(login("quick", "10"), login("slow", "10")))
	for more, want := range map[string]string{
		"accounts: {login: [sam]}":                                                       "accounts can only have usenet-provider and usenet-indexer",
		"accounts: {usenet-provider: [\"a/" + typedSecret + "\"]}":                       "number 1 of usenet-provider is wrong",
		"accounts: {usenet-provider: [a.test, a.test]}":                                  "a.test is there twice",
		"accounts: {usenet-provider: [news.slow.example.test, news.quick.example.test]}": "can't make another usenet provider the main one",
	} {
		s, err := setup.Read([]byte(wanted("keeper, loader", more)), known)
		if err == nil {
			_, err = s.Work(old, running(old))
		}
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), typedSecret) {
			t.Errorf("%s: want %q, got %v", more, want, err)
		}
	}
}

// A stack from before Croft wrote the accounts down may have a provider already.
func TestProviderForAnOlderStack(t *testing.T) {
	const apps = "keeper, loader"
	_, known := several(t, apps, "")
	old := built(t, known, wanted(apps, ""))
	for role, order := range map[string]string{"": `"order":1`, "backup": `"order":1`, "main": `"order":0`} {
		s, _ := several(t, apps, "")
		if err := s.Take(login("slow", "6", "role", role), services); err != nil {
			t.Fatal(err)
		}
		work, err := s.Work(&old, running(&old))
		if err != nil {
			t.Fatal(err)
		}
		contains(t, asked(work), []string{order})
	}
}

// The page's croft.yaml lists the accounts, and croft setup can go on with it.
func TestListFromThePage(t *testing.T) {
	_, known := several(t, "keeper, loader", "")
	s, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1001", Timezone: "Europe/London", Apps: []string{"keeper", "loader"}}, known)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(together(login("quick", "10"), login("slow", "10", "role", "main")), services); err != nil {
		t.Fatal(err)
	}
	now := running(nil)
	now.Read = func(string) ([]byte, error) { return nil, nil }
	work, err := s.Work(nil, now)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.File != nil && step.File.Path == s.List() })
	again, err := setup.Read([]byte(work.Steps[i].File.Text), known)
	if err != nil {
		t.Fatal(err)
	}
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(file, known)
	if err != nil {
		t.Fatal(err)
	}
	if work, err = again.Work(&old, running(&old)); err != nil || work.Title != "Make sure that the stack in /srv/media is as croft.yaml says." || strings.Contains(work.Say, "login") {
		t.Errorf("croft setup would %q and says %q, %v", work.Title, work.Say, err)
	}
}

// scraping is a stack whose keeper takes a scraper, and whose loader asks for the
// debrid service.
func scraping(t *testing.T, more string) (setup.Stack, []pack.Pack) {
	t.Helper()
	_, known := several(t, "keeper, loader", "")
	for i := range known {
		switch known[i].ID {
		case "keeper":
			known[i].Calls["add-scraper"] = pack.Call{Post: "/sites", Body: map[string]any{"name": "{scraper.host}", "at": "{scraper.address}", "key": "{scraper.key}"}}
			known[i].Run.Accounts = append(known[i].Run.Accounts, pack.Account{
				Ask: pack.ScraperSite, Call: "add-scraper", List: "sites", Each: ".", Same: []pack.Test{{At: "at", Is: "{scraper.address}"}},
				Undo: "remove-site", Ours: []pack.Test{{At: "name", Is: "{scraper.host}"}},
			})
			known[i].Run.Finish, known[i].Run.Left = "Add your sites.", "Make a login."
		case "loader":
			known[i].Run.Files = []pack.File{{Path: "/config/own.yml", Text: "cloud: {cloud.service}\n"}}
			known[i].Run.Asks = []pack.Question{{Ask: "cloud", Name: "Your cloud", Fields: []pack.Field{{ID: "service", Name: "Service", Options: []pack.Option{{ID: "one", Name: "One"}, {ID: "two", Name: "Two"}, {ID: "three", Name: "Three"}}}}}}
		}
	}
	s, err := setup.Read([]byte(wanted("keeper, loader", more)), known)
	if err != nil {
		t.Fatal(err)
	}
	return s, known
}

var scrapers = pack.Known{pack.ScraperSite: {{
	ID: "quick", Name: "Quick Search", Site: "quick.example.test", Values: map[string]string{"address": "https://quick.example.test/api"},
	Feeds: map[string]string{"one": "a", "two": "b/cached"},
}}}

// A scraper has an address for each debrid service, and the person says only once
// which one they have.
func TestScraper(t *testing.T) {
	typed := map[string]string{"cloud.service": "two", "scraper@quick.key": typedSecret}
	s, known := scraping(t, "")
	if err := s.Take(typed, scrapers); err != nil {
		t.Fatal(err)
	}
	now := running(nil)
	now.Read = func(string) ([]byte, error) { return nil, nil }
	work, err := s.Work(nil, now)
	if err != nil {
		t.Fatal(err)
	}
	contains(t, asked(work), []string{`{"at":"https://quick.example.test/api/b/cached","key":"{typed scraper@quick.key}","name":"quick.example.test"}`})
	if text, err := json.Marshal(work); err != nil || strings.Contains(string(text), typedSecret) {
		t.Errorf("the plan holds the key: %s, %v", text, err)
	}
	// The usenet indexer is still left to do.
	if !slices.Contains(work.Finish, "Add your sites.") {
		t.Errorf("it says %q", work.Finish)
	}

	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(file), typedSecret) || !strings.Contains(string(file), "https://quick.example.test/api/b/cached") {
		t.Errorf("the Compose file has the key, or not the scraper:\n%s", file)
	}
	old, err := setup.Written(file, known)
	if err != nil {
		t.Fatal(err)
	}
	less, _ := scraping(t, "accounts: {scraper: []}")
	now = running(&old)
	now.Read = func(string) ([]byte, error) { return []byte("cloud: two\n"), nil }
	if work, err = less.Work(&old, now); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(work.Steps, func(step engine.Step) bool { return step.Do == engine.Remove && step.Entry.Delete == "/sites/{id}" }) {
		t.Errorf("Croft wouldn't take the scraper away: %q", work.Title)
	}
}

func TestScraperSaysWhatIsWrong(t *testing.T) {
	const none = "Quick Search has an address for each debrid service, and none for the one that you picked"
	for name, tt := range map[string]struct {
		typed map[string]string
		want  string
	}{
		"no debrid service":      {map[string]string{"scraper@quick.key": typedSecret}, none},
		"another debrid service": {map[string]string{"scraper@quick.key": typedSecret, "cloud.service": "three"}, none},
		"nobody knows it":        {map[string]string{"scraper@nobody.key": typedSecret}, `doesn't ask for "scraper@nobody.key"`},
		"a key in the address":   {map[string]string{"scraper@other.key": typedSecret, "scraper@other.address": "https://a.example.test/?key=" + typedSecret}, "without a key in it"},
	} {
		s, _ := scraping(t, "")
		if err := s.Take(tt.typed, scrapers); err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), typedSecret) {
			t.Errorf("%s: want %q, got %v", name, tt.want, err)
		}
	}
}
