package setup_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

const typedSecret = "a-secret-1"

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
		if err := s.Take(typed); err != nil {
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
		err := s.Take(typed)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), typedSecret) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
