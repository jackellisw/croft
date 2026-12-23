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

const homeApps = "asker, keeper, player, loader"

// lockable has a player, an asker and a keeper that Croft can give a login. The
// loader can't have one.
func lockable(t *testing.T) []pack.Pack {
	t.Helper()
	known := claimable(t)
	for i := range known {
		p := &known[i]
		switch p.ID {
		case "player", "asker":
			p.Run.Accounts[0].Refuses = &pack.Refuses{Call: "info"}
		case "keeper":
			p.Calls["front"], p.Calls["host"] = pack.Call{Get: "/"}, pack.Call{Get: "/host"}
			p.Calls["set-login"] = pack.Call{Put: "/host", Body: map[string]any{"name": "{login.name}", "password": "{login.password}"}}
			p.Run.Accounts = []pack.Account{{
				Ask: pack.Login, Call: "set-login", List: "host", Each: ".", Same: []pack.Test{{At: "method", NotIn: []any{"none"}}}, Now: []pack.Test{{At: "name", Is: "{login.name}"}},
				Refuses: &pack.Refuses{Call: "front", To: "/login"}, Finish: "Choose a login in Keeper.",
			}}
		}
	}
	return known
}

// choose makes the stack that a person chose on the page.
func choose(t *testing.T, apps, more string, typed map[string]string) setup.Stack {
	t.Helper()
	s, err := setup.Read([]byte(wanted(apps, more)), lockable(t))
	if err != nil {
		t.Fatal(err)
	}
	if typed != nil {
		if err := s.Take(typed, nil); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func work(t *testing.T, s setup.Stack, old *setup.Stack, now setup.Now) setup.Work {
	t.Helper()
	w, err := s.Work(old, now)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := json.Marshal(w); err != nil || strings.Contains(string(text), typedSecret) {
		t.Errorf("the plan holds the password, or %v", err)
	}
	return w
}

// order lists the steps that matter for who can open what.
func order(w setup.Work) string {
	var list []string
	for _, step := range w.Steps {
		switch {
		case step.Do == engine.WriteFile && step.File.Path == "/srv/media/compose.yaml":
			list = append(list, "write")
		case step.Do == engine.ComposeAll:
			list = append(list, "up")
		case step.Do == engine.OpenUp:
			var apps []string
			for _, g := range step.Opening.Gates {
				apps = append(apps, g.App)
			}
			list = append(list, "open "+strings.Join(apps, "+"))
		case step.Entry != nil && step.Entry.Login != nil:
			list = append(list, "login "+step.Entry.App)
		}
	}
	return strings.Join(list, ", ")
}

func compose(t *testing.T, w setup.Work) string {
	t.Helper()
	i := slices.IndexFunc(w.Steps, func(s engine.Step) bool { return s.File != nil && s.File.Path == "/srv/media/compose.yaml" })
	if i < 0 {
		t.Fatal("the plan writes no Compose file")
	}
	return w.Steps[i].File.Text
}

// ports lists the apps' ports that other devices can reach.
func ports(file string) string {
	var open []string
	for _, line := range strings.Split(file, "\n") {
		if port, is := strings.CutPrefix(strings.TrimSpace(line), "- "); is {
			port = strings.Trim(port, `"'`)
			if port == "7000:7000" || port == "8096:8096" || port == "5000:5000" || port == "8080:8080" {
				open = append(open, port)
			}
		}
	}
	slices.Sort(open)
	return strings.Join(open, " ")
}

func gates(w setup.Work) []string {
	for _, step := range w.Steps {
		if step.Do == engine.OpenUp {
			return step.Opening.Ports()
		}
	}
	return nil
}

func TestOpenOnlyAfterALogin(t *testing.T) {
	for name, tt := range map[string]struct {
		more  string
		typed map[string]string
		order string
		first string // The ports that are open at the first start.
		last  string
	}{
		"with a login": {
			"open_with_login: true\n", owner(), "write, up, login Player, login Asker, login Keeper, open Keeper+Player+Asker, up", "", "5000:5000 7000:7000 8096:8096",
		},
		// The home network is off, so only what a home always uses opens, and after its login.
		"a login, and the switch off": {
			"", owner(), "write, up, login Player, login Asker, login Keeper, open Player+Asker, up", "", "5000:5000 8096:8096",
		},
		"no login": {"", nil, "write, up", "5000:5000 8096:8096", "5000:5000 8096:8096"},
	} {
		t.Run(name, func(t *testing.T) {
			w := work(t, choose(t, homeApps, tt.more, tt.typed), nil, empty())
			if got := order(w); !sameWords(got, tt.order) {
				t.Errorf("Croft would %s\nwant %s", got, tt.order)
			}
			file := compose(t, w)
			if got := ports(file); got != tt.first {
				t.Errorf("at first %q is open", got)
			}
			if got := ports(engine.Opened(file, gates(w))); got != tt.last {
				t.Errorf("in the end %q is open", got)
			}
		})
	}
}

// sameWords compares two lists of steps, whatever the order of the apps in one step.
func sameWords(a, b string) bool {
	split := func(text string) []string {
		list := strings.Split(text, ", ")
		for i, step := range list {
			if apps, is := strings.CutPrefix(step, "open "); is {
				names := strings.Split(apps, "+")
				slices.Sort(names)
				list[i] = "open " + strings.Join(names, "+")
			}
		}
		return list
	}
	return slices.Equal(split(a), split(b))
}

// The file with everything open is the one that Croft would write then, so the
// next plan finds nothing to do.
func TestNothingLeftAfterOpening(t *testing.T) {
	known := lockable(t)
	w := work(t, choose(t, homeApps, "open_with_login: true\n", owner()), nil, empty())
	old, err := setup.Written([]byte(engine.Opened(compose(t, w), gates(w))), known)
	if err != nil {
		t.Fatal(err)
	}
	again := work(t, choose(t, homeApps, "open_with_login: true\n", nil), &old, running(&old))
	if got := order(again); got != "write, up" || compose(t, again) != engine.Opened(compose(t, w), gates(w)) {
		t.Errorf("Croft would %s, with\n%s", got, compose(t, again))
	}
}

// Croft was cut off, or an app didn't take the login. The apps are closed, and
// the next plan opens those that have a login by then.
func TestOpenAfterALostPlan(t *testing.T) {
	w := work(t, choose(t, homeApps, "open_with_login: true\n", owner()), nil, empty())
	old, err := setup.Written([]byte(compose(t, w)), lockable(t))
	if err != nil {
		t.Fatal(err)
	}
	again := work(t, choose(t, homeApps, "open_with_login: true\n", nil), &old, running(&old))
	if got := order(again); !sameWords(got, "write, up, open Keeper+Player+Asker, up") || compose(t, again) != compose(t, w) {
		t.Errorf("Croft would %s", got)
	}
	if len(again.Back) == 0 || !strings.Contains(again.Undo, "A login that Croft set stays in its app.") {
		t.Errorf("there is no way back: %+v, %q", again.Back, again.Undo)
	}
	for _, back := range again.Back {
		if back.File != nil && len(back.File.Ports) != 3 {
			t.Errorf("the way back doesn't know which ports are open: %q", back.File.Ports)
		}
	}
}

// A new app joins a stack that is open already. The others stay open.
func TestOpenOneMore(t *testing.T) {
	w := work(t, choose(t, "asker, player, loader", "open_with_login: true\n", owner()), nil, empty())
	old, err := setup.Written([]byte(engine.Opened(compose(t, w), gates(w))), lockable(t))
	if err != nil {
		t.Fatal(err)
	}
	more := work(t, choose(t, homeApps, "open_with_login: true\n", owner()), &old, running(&old))
	if got := ports(compose(t, more)); got != "5000:5000 8096:8096" {
		t.Errorf("%q is open while the new app has no login", got)
	}
	if got := gates(more); !slices.Equal(got, []string{"7000:7000"}) {
		t.Errorf("Croft would open %q", got)
	}
}

func TestOpenAll(t *testing.T) {
	known := lockable(t)
	old := built(t, known, wanted(homeApps, ""))
	s, err := old.OpenAll(known)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(owner(), nil); err != nil {
		t.Fatal(err)
	}
	now := running(&old)
	now.Read = func(string) ([]byte, error) { return nil, nil }
	w := work(t, s, &old, now)
	// The player and the asker are open already, so they have a login or their owner wants none.
	if got := order(w); got != "write, login Keeper, open Keeper, up" {
		t.Errorf("Croft would %s", got)
	}
	if w.Title != "Open your apps on your home network." || len(w.Back) == 0 {
		t.Errorf("got %q, with the way back %+v", w.Title, w.Back)
	}
	for _, step := range w.Steps {
		if step.Do == engine.Pull || step.Do == engine.Remove {
			t.Errorf("Croft would also %s", step.Say())
		}
	}
	if parts := slices.Compact(setup.OpenParts(w.Steps)); !slices.Equal(parts, []string{"Write down that these apps can open", "Set your login in Keeper", "Let your other devices at home open Keeper, if it asks for a login"}) {
		t.Errorf("a person reads %q", parts)
	}
	if len(w.Steps) != 5 { // Both files, the login, the ports and one start.
		t.Errorf("Croft would do %d steps", len(w.Steps))
	}
	now.Containers["croft-keeper"] = false
	if got := order(work(t, s, &old, now)); got != "write, up, login Keeper, open Keeper, up" {
		t.Errorf("with a stopped app, Croft would %s", got)
	}
	for _, p := range old.Apps {
		want := map[string]string{"loader": "Croft can't set a login in Loader, so it stays on the server."}[p.ID]
		if got := old.CanOpen(p); got != want {
			t.Errorf("%s: %q", p.ID, got)
		}
	}
	var closed []string
	for _, p := range old.Closed() {
		closed = append(closed, p.ID)
	}
	if !slices.Equal(closed, []string{"keeper"}) {
		t.Errorf("Croft offers to open %q", closed)
	}
}

func TestSummarySaysWhatOpens(t *testing.T) {
	for name, tt := range map[string]struct {
		more       string
		open, shut []string
	}{
		"with the switch on": {"open_with_login: true\n", []string{"Asker", "Keeper", "Player"}, []string{"Loader"}},
		"without it":         {"", []string{"Asker", "Player"}, nil},
	} {
		s := choose(t, homeApps, tt.more, owner())
		s.Settle(nil, empty())
		sum, err := s.Summary()
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(sum.Open)
		if !slices.Equal(sum.Open, tt.open) || !slices.Equal(sum.Shut, tt.shut) {
			t.Errorf("%s: %q are open, and %q aren't", name, sum.Open, sum.Shut)
		}
	}
}

// Without the login, setup says what a person still does.
func TestFinishOfAnAccount(t *testing.T) {
	for name, typed := range map[string]map[string]string{"with a login": owner(), "without one": nil} {
		w := work(t, choose(t, homeApps, "", typed), nil, empty())
		if got := slices.Contains(w.Finish, "Choose a login in Keeper."); got != (typed == nil) {
			t.Errorf("%s, it says %q", name, w.Finish)
		}
	}
}
