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

// claimable has a player that belongs to whoever opens it first, and an asker
// that knows its people from the player.
func claimable(t *testing.T) []pack.Pack {
	t.Helper()
	known := twofolds(t)
	asker, err := pack.Parse([]byte(made("asker", "request-manager", run("asker", "  any_user: true\n  ports: {web: 5000}\n  folders: {config: /config}\n  finish: Open Asker.\n")+api)))
	if err != nil {
		t.Fatal(err)
	}
	known = append(known, asker)
	enter := pack.Call{Post: "/enter", Body: map[string]any{"password": "{login.password}"}}
	for i := range known {
		p := &known[i]
		switch p.ID {
		case "player":
			p.Offers, p.API.Key, p.API.Header = []string{"player"}, nil, "X-Key"
			p.Run.Finish = "Open Player at {page} and add {films}."
			p.Calls["libraries"] = pack.Call{Get: "/libraries"}
			p.Calls["add-library"] = pack.Call{Post: "/libraries", Query: map[string]string{"at": "{films}"}, Body: map[string]any{"watch": "{library.on_disk}"}}
			p.Calls["claim"] = pack.Call{Post: "/first", Body: map[string]any{"name": "{login.name}", "password": "{login.password}"}}
			p.Calls["close"], p.Calls["keys"], p.Calls["new-key"], p.Calls["enter"] = pack.Call{Post: "/close"}, pack.Call{Get: "/keys"}, pack.Call{Post: "/keys"}, enter
			p.First = []pack.First{{Call: "add-library", What: "your films", List: "libraries", Each: ".", Same: []pack.Test{{At: "at", Is: "{films}"}}}}
			p.Run.Accounts = []pack.Account{{
				Ask: pack.Login, Call: "claim", Then: []string{"close"}, List: "info", Each: ".", Same: []pack.Test{{At: "ready", Is: true}},
				Session: &pack.Session{Call: "enter", Token: "token", Taken: 403}, Key: &pack.NewKey{Call: "new-key", List: "keys", Each: ".", Same: []pack.Test{{At: "name", Is: "Croft"}}, At: "key"},
			}}
		case "asker":
			p.Calls["claim"] = pack.Call{Post: "/enter", Body: map[string]any{"password": "{login.password}", "at": "{peer.host}"}}
			p.Calls["enter"], p.Calls["sync"], p.Calls["save"], p.Calls["found"] = enter, pack.Call{Post: "/sync"}, pack.Call{Put: "/libraries/{id}"}, pack.Call{Get: "/libraries"}
			p.Run.Accounts = []pack.Account{{Ask: pack.Login, Through: "player", Call: "claim", List: "info", Each: ".", Same: []pack.Test{{At: "ready", Is: true}}, Session: &pack.Session{Call: "enter", Taken: 500}}}
			p.First = []pack.First{{Call: "sync", What: "your films", List: "found", Each: ".", Same: []pack.Test{{At: "type", Is: "film"}}, With: "player", On: &pack.SwitchOn{Call: "save", At: "on"}}}
		case "keeper":
			p.Calls["tells"], p.Calls["tell"] = pack.Call{Get: "/tells"}, pack.Call{Post: "/tells", Body: map[string]any{"host": "{peer.host}", "key": "{peer.key}"}}
			p.Calls["add-folder"] = pack.Call{Post: "/folders", Body: map[string]any{"path": "{films}"}}
			p.First[0].Same = []pack.Test{{At: "path", Is: "{films}"}}
			p.First = append(p.First, pack.First{Call: "tell", What: "Player", List: "tells", Each: ".", Same: []pack.Test{{At: "host", Is: "{peer.host}"}}, With: "player", InMount: true})
		}
	}
	return known
}

func owner() map[string]string {
	return map[string]string{"login.name": "sam", "login.password": typedSecret}
}

// claim plans a stack with what the person typed, and lists what Croft does in
// the apps once they run. A bar stands for the wait.
func claim(t *testing.T, apps string, typed map[string]string, old *setup.Stack, now setup.Now) (setup.Work, []string) {
	t.Helper()
	s, err := setup.Read([]byte(wanted(apps, "")), claimable(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(old, now)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := json.Marshal(work); err != nil || strings.Contains(string(text), typedSecret) {
		t.Errorf("the plan holds the password, or %v", err)
	}
	var list []string
	for _, step := range work.Steps {
		switch {
		case step.Do == engine.WaitFor:
			list = append(list, "|")
		case step.Entry == nil:
		case step.Entry.Login != nil:
			list = append(list, "login "+step.Container)
		default:
			list = append(list, step.Entry.What+" to "+step.Container)
		}
	}
	return work, list
}

func TestFirstLogins(t *testing.T) {
	vault := func(typed map[string]string) map[string]string {
		typed["vault.token"] = "a-token"
		return typed
	}
	for name, tt := range map[string]struct {
		apps   string
		typed  map[string]string
		want   []string
		finish []string
	}{
		"on a disk": {"asker, keeper, player, loader", owner(), []string{
			"login croft-player", "login croft-asker", "its library folder to croft-keeper", "your films to croft-player", "Loader to croft-keeper", "your films to croft-asker",
		}, nil},
		"skipped": {"asker, keeper, player, loader", nil, []string{"its library folder to croft-keeper", "Loader to croft-keeper"}, []string{"Open Asker.", "Open Player at http://localhost:8096 and add /data/library/films."}},
		// The library is in a mount, so only the logins come before the wait.
		"in a mount": {"asker, keeper, player, twofold", vault(owner()), []string{
			"login croft-player", "login croft-asker", "Twofold to croft-keeper", "|", "its library folder to croft-keeper", "your films to croft-player", "your films to croft-asker", "Player to croft-keeper",
		}, nil},
		// The asker gets its login from the player, so it can't have one alone.
		"nothing to sign in with": {"asker, keeper, loader", nil, []string{"its library folder to croft-keeper", "Loader to croft-keeper"}, []string{"Open Asker."}},
	} {
		t.Run(name, func(t *testing.T) {
			work, got := claim(t, tt.apps, tt.typed, nil, empty())
			if !slices.Equal(got, tt.want) {
				t.Errorf("Croft would do %q, want %q", got, tt.want)
			}
			for _, step := range work.Steps {
				if step.Entry != nil && step.Entry.App == "Player" && step.Entry.Login == nil && !slices.Equal(step.Entry.Needs, []string{"croft-player"}) {
					t.Errorf("%s needs %q", step.Say(), step.Entry.Needs)
				}
			}
			if left := slices.DeleteFunc(slices.Clone(work.Finish), func(say string) bool {
				return !strings.HasPrefix(say, "Open Asker") && !strings.HasPrefix(say, "Open Player")
			}); !slices.Equal(left, tt.finish) {
				t.Errorf("left to do: %q", left)
			}
		})
	}

	s, err := setup.Read([]byte(wanted("asker, keeper, loader", "")), claimable(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(owner(), nil); err == nil || !strings.Contains(err.Error(), "none of these apps needs your login") {
		t.Errorf("without the player: %v", err)
	}
}

// Nothing that Croft writes has the login in it. The Compose file only says that
// Croft has one, so a later plan has the same steps.
func TestLaterAfterTheFirstLogin(t *testing.T) {
	known := claimable(t)
	for name, typed := range map[string]map[string]string{"with a login": owner(), "without one": nil} {
		t.Run(name, func(t *testing.T) {
			work, _ := claim(t, "asker, keeper, player, loader", typed, nil, empty())
			text := ""
			for _, step := range work.Steps {
				if step.File != nil && strings.HasSuffix(step.File.Path, "/compose.yaml") {
					text = step.File.Text
				}
			}
			if strings.Contains(text, "logins:") != (typed != nil) || strings.Contains(text, "sam") {
				t.Errorf("the Compose file is\n%s", text)
			}
			old, err := setup.Written([]byte(text), known)
			if err != nil {
				t.Fatal(err)
			}
			work, got := claim(t, "asker, keeper, player, loader, sharer", nil, &old, running(&old))
			// The person has done their part by now, or Croft has.
			if slices.ContainsFunc(got, func(did string) bool { return strings.HasPrefix(did, "login ") }) || strings.Contains(strings.Join(work.Finish, " "), "Player") {
				t.Errorf("Croft would do %q, and leaves %q", got, work.Finish)
			}
			if slices.Contains(got, "your films to croft-player") != (typed != nil) {
				t.Errorf("Croft would do %q", got)
			}
			for _, step := range work.Steps {
				if step.Do == engine.Remove {
					t.Errorf("Croft would %s", step.Say())
				}
			}
		})
	}
}

func TestLoginNames(t *testing.T) {
	for name, good := range map[string]bool{"sam": true, "Zoë d'Arc": true, "sam.b+c@example_1": true, "sam/b": false, "sam:b": false, "sam\"b": false, "sam*": false} {
		s, err := setup.Read([]byte(wanted("player", "")), claimable(t))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Take(map[string]string{"login.name": name, "login.password": typedSecret}, nil); (err == nil) != good {
			t.Errorf("%q: %v", name, err)
		}
	}
}

func TestSummaryOfAFirstLogin(t *testing.T) {
	s, err := setup.Read([]byte(wanted("asker, player", "")), claimable(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(owner(), nil); err != nil {
		t.Fatal(err)
	}
	s.Settle(nil, empty())
	if sum, err := s.Summary(); err != nil || !slices.Equal(sum.Accounts, []string{"Player gets your login", "Asker gets your login"}) {
		t.Errorf("got %q, %v", sum.Accounts, err)
	}
}
