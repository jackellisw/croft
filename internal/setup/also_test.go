package setup_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// The twofold app streams from one source by itself, and takes usenet too once
// there is a provider. It keeps the films in its own mount.
var twofold = made("twofold", "download-client", "source: debrid\nprovides: [streams]\noffers: [sharing]\n"+run("twofold", `  ports: {web: 9999}
  folders: {config: /config}
  asks:
    - ask: vault
      name: Your vault
      what: your vault
      say: Look on its website.
      fields: [{id: token, name: Token, secret: true}]
  files:
    - path: /config/twofold.yml
      text: |
        shared_key: "{random 8 apps}"
        accounts:
        - token: "{vault.token}"
  library: {films: "{streams}/twofold/films", tv: "{streams}/twofold/tv"}
  also:
    source: usenet-streamed
    name: Twofold for usenet
    offers: [loading]
    text: |
      - host: "{usenet-provider.host}"
        name: "{usenet-provider.name}"
        password: "{usenet-provider.password}"
        most: {usenet-provider.connections}
        others: {backups}
      loads: {key: "{random 8 apps}"}
    backup: '{host: "{usenet-provider.host}", password: "{usenet-provider.password}", most: {usenet-provider.connections}}'
`)+slowly(api))

// slowly is an API that says when its app has loaded everything.
func slowly(api string) string {
	return strings.Replace(api, "  - {id: answers, call: info,", "  - {id: answers, call: info, loading: {status: 503, say: It still loads., until: load its library},", 1)
}

// finder looks for books. It can't open what is in a mount.
var finder = made("finder", "book-manager", run("finder", "  ports: {web: 7100}\n  folders: {config: /config}\n")+
	"needs:\n  - {job: download-client}\n  - {folder: library, access: write}\n  - {folder: downloads, access: write}\n"+api)

func twofolds(t *testing.T) []pack.Pack {
	t.Helper()
	known := linked(t)
	for i := range known {
		if known[i].ID == "keeper" {
			for name, kind := range map[string]string{"sharing": "torrent", "loading": "usenet"} {
				connect := known[i].Connect[name]
				connect.Kind = &pack.Test{At: "kind", Is: kind}
				known[i].Connect[name] = connect
			}
			known[i].Links[0].Save.Without = nil
		}
		if known[i].ID == "loader" {
			known[i].Calls["save"] = pack.Call{Post: "/servers", Body: map[string]any{"most": "{usenet-provider.connections}"}}
			known[i].Calls["servers"] = pack.Call{Get: "/servers"}
			known[i].Run.Accounts = []pack.Account{{Ask: pack.UsenetProvider, Call: "save", List: "servers", Each: "."}}
		}
	}
	for _, text := range []string{twofold, finder} {
		p, err := pack.Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		known = append(known, p)
	}
	return known
}

// empty is a machine without anything on it.
func empty() setup.Now {
	now := running(nil)
	now.Read = func(string) ([]byte, error) { return nil, nil }
	return now
}

func planTwofold(t *testing.T, apps string, typed map[string]string) (setup.Stack, setup.Work, error) {
	t.Helper()
	s, err := setup.Read([]byte(wanted(apps, "")), twofolds(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(typed, services); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, empty())
	return s, work, err
}

type twofoldSettings struct {
	Key      string `yaml:"shared_key"`
	Accounts []struct {
		Token, Host, Name, Password string
		Most                        int
		Others                      []struct {
			Host, Password string
			Most           int
		}
	}
	Loads *struct{ Key string }
}

func settingsOf(t *testing.T, work setup.Work, typed map[string]string) (read twofoldSettings) {
	t.Helper()
	i := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Do == engine.WriteFile && step.Container == "croft-twofold" })
	if i < 0 {
		t.Fatal("there are no settings")
	}
	if strings.Contains(work.Steps[i].File.Text, typedSecret) {
		t.Errorf("the plan has a password in it:\n%s", work.Steps[i].File.Text)
	}
	text, missing := work.Steps[i].File.Fill(typed)
	if err := yaml.Load([]byte(text), &read); err != nil || missing {
		t.Fatalf("%v, missing: %t\n%s", err, missing, text)
	}
	return read
}

// clientsOf lists the download clients that the keeper gets.
func clientsOf(work setup.Work) []string {
	var list []string
	for _, step := range work.Steps {
		if step.Do == engine.Add && step.Entry.KeyOf != "" {
			list = append(list, fmt.Sprintf("%s in %s, kind %v", step.Entry.What, step.Entry.App, step.Entry.Same[len(step.Entry.Same)-1].Is))
		}
	}
	return list
}

func TestOneAppForBothSources(t *testing.T) {
	const odd = typedSecret + `"\ {typed vault.token} {random 8}`
	typed := together(login("slow", "6"), login("quick", "20", "role", "main", "name", `sam "the" \man {random 8}`), map[string]string{"vault.token": "vault-token"})
	typed["usenet-provider@quick.password"] = odd
	s, work, err := planTwofold(t, "keeper, twofold", typed)
	if err != nil {
		t.Fatal(err)
	}
	got := settingsOf(t, work, typed)
	if len(got.Accounts) != 2 || got.Accounts[0].Token != "vault-token" || got.Loads == nil {
		t.Fatalf("the settings are %+v", got)
	}
	main := got.Accounts[1]
	if main.Host != "news.quick.example.test" || main.Name != `sam "the" \man {random 8}` || main.Password != odd || main.Most != 20 {
		t.Errorf("the main provider is %+v", main)
	}
	if len(main.Others) != 1 || main.Others[0].Host != "news.slow.example.test" || main.Others[0].Password != typedSecret+"-slow" || main.Others[0].Most != 6 {
		t.Errorf("the backups are %+v", main.Others)
	}
	if want := []string{"Twofold in Keeper, kind torrent", "Twofold for usenet in Keeper, kind usenet"}; !slices.Equal(clientsOf(work), want) {
		t.Errorf("got %q, want %q", clientsOf(work), want)
	}
	sum, err := s.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Twofold gets your usenet provider Quick News", "Twofold gets your backup usenet provider Slow News"}; !slices.Equal(sum.Accounts, want) {
		t.Errorf("the summary says %q, want %q", sum.Accounts, want)
	}
}

func TestOneAppForOneSource(t *testing.T) {
	typed := map[string]string{"vault.token": "vault-token"}
	_, work, err := planTwofold(t, "keeper, twofold", typed)
	if err != nil {
		t.Fatal(err)
	}
	if got := settingsOf(t, work, typed); len(got.Accounts) != 1 || got.Loads != nil {
		t.Errorf("without a provider, the settings are %+v", got)
	}
	// Its other kind isn't there, so the address is enough to find it.
	if want := []string{"Twofold in Keeper, kind 9999"}; !slices.Equal(clientsOf(work), want) {
		t.Errorf("got %q, want %q", clientsOf(work), want)
	}
}

// What isn't a film or a show goes in the ordinary library, so an app that saves
// can bring that. It must bring no films.
func TestAnotherClientForBooks(t *testing.T) {
	typed := together(login("quick", "5"), map[string]string{"vault.token": "vault-token"})
	_, work, err := planTwofold(t, "keeper, finder, twofold, loader", typed)
	if err != nil {
		t.Fatal(err)
	}
	if got := settingsOf(t, work, typed); got.Accounts[1].Most != 3 {
		t.Errorf("the apps don't share the provider: %+v", got)
	}
	if !strings.Contains(work.Say, "Twofold and Loader share the 5 connections of your usenet provider Quick News.") {
		t.Errorf("Croft says %q", work.Say)
	}
	if got := clientsOf(work); slices.ContainsFunc(got, func(c string) bool { return strings.HasPrefix(c, "Loader in Keeper") }) || len(got) != 2 {
		t.Errorf("the keeper gets %q", got)
	}
	if want := "In Finder, add only Loader as a download client. It can't open what Twofold streams."; !slices.Contains(work.Finish, want) {
		t.Errorf("left to do: %q", work.Finish)
	}
	_, work, err = planTwofold(t, "finder, twofold", typed)
	if want := "Finder can't open what Twofold streams. It gets nothing new before you add an app that saves."; err != nil || !slices.Contains(work.Finish, want) {
		t.Errorf("without another client: %q, %v", work.Finish, err)
	}
	for apps, more := range map[string]string{
		"keeper, twofold, loader":         "",
		"keeper, finder, twofold, loader": "no_new_downloads: [twofold]\n",
	} {
		if _, err := setup.Read([]byte(wanted(apps, more)), twofolds(t)); err == nil {
			t.Errorf("%s %swould leave the keeper without films", apps, more)
		}
	}
}

// Croft writes an app's settings only once.
func TestBothSourcesLater(t *testing.T) {
	known := twofolds(t)
	build := func(more string, typed map[string]string) setup.Stack {
		t.Helper()
		s, err := setup.Read([]byte(wanted("keeper, twofold", more)), known)
		if err != nil {
			t.Fatal(err)
		}
		if typed != nil {
			if err := s.Take(typed, services); err != nil {
				t.Fatal(err)
			}
		}
		return s
	}
	back := func(s setup.Stack) *setup.Stack {
		t.Helper()
		file, err := s.Compose()
		if err != nil {
			t.Fatal(err)
		}
		old, err := setup.Written(file, known)
		if err != nil {
			t.Fatal(err)
		}
		return &old
	}
	there := func(old *setup.Stack) setup.Now {
		now := running(old)
		now.Read = func(string) ([]byte, error) { return []byte("settings"), nil }
		return now
	}
	const no = "Twofold has its settings already, and Croft doesn't change them"
	typed := together(login("quick", "20"), map[string]string{"vault.token": "vault-token"})

	old := back(build("", nil))
	s := build("", login("quick", "20"))
	if _, err := s.Work(old, there(old)); err == nil || !strings.Contains(err.Error(), no) {
		t.Errorf("a first provider later: %v", err)
	}
	old = back(build("", typed))
	s = build("", login("slow", "20"))
	if _, err := s.Work(old, there(old)); err == nil || !strings.Contains(err.Error(), no) {
		t.Errorf("a second provider later: %v", err)
	}
	// The same stack again keeps both clients, and changes nothing.
	s = build("", nil)
	work, err := s.Work(old, there(old))
	if err != nil {
		t.Fatal(err)
	}
	if got := clientsOf(work); len(got) != 2 || len(work.Back) != 0 {
		t.Errorf("the keeper gets %q, and back is %+v", got, work.Back)
	}
	// Without the login, it couldn't be in the settings.
	s = build("accounts: {usenet-provider: [news.quick.example.test]}\n", map[string]string{"vault.token": "vault-token"})
	if _, err := s.Work(nil, empty()); err == nil || err.Error() != "croft needs your usenet provider first" {
		t.Errorf("a provider without a login: %v", err)
	}
}
