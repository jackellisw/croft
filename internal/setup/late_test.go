package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// slowStack has a keeper whose library is in twofold's mount, and that refuses the
// scout until the scout has a list.
func slowStack(t *testing.T) []pack.Pack {
	t.Helper()
	known := twofolds(t)
	scout, err := pack.Parse([]byte(made("scout", "scraper", "offers: [scouting]\n"+run("scout", "  any_user: true\n  ports: {web: 8070}\n  folders: {data: /data}\n  ready: {call: info, must: {at: total, not_in: [0]}, until: fill its list}\n")+api)))
	if err != nil {
		t.Fatal(err)
	}
	for i := range known {
		if known[i].ID == "keeper" {
			known[i].Calls["add-folder"] = pack.Call{Post: "/folders", Body: map[string]any{"path": "{films}"}}
			known[i].First[0].Same = []pack.Test{{At: "path", Is: "{films}"}}
			known[i].Calls["add-scout"] = pack.Call{Post: "/clients", Body: map[string]any{"host": "{peer.host}", "on": false}}
			known[i].Calls["save-scout"] = pack.Call{Put: "/clients/{id}"}
			known[i].Connect["scouting"] = pack.Connect{Call: "add-scout", Undo: "remove-client", On: &pack.SwitchOn{Call: "save-scout", At: "on"}}
			known[i].Links = append(known[i].Links, pack.Link{Job: pack.Scraper, Call: "clients", Each: ".", Name: "name", Host: "host", Port: "port"})
		}
	}
	return append(known, scout)
}

// from finds the first step that waits, and lists what is there from then on.
func from(work setup.Work) (at int, list []string) {
	at = slices.IndexFunc(work.Steps, func(s engine.Step) bool { return s.Do == engine.WaitFor })
	if at < 0 {
		return len(work.Steps), nil
	}
	for _, s := range work.Steps[at:] {
		list = append(list, string(s.Do)+" "+s.Container)
	}
	return at, list
}

const vaultApps = "keeper, twofold, scout"

func builtSlow(t *testing.T, apps string) (known []pack.Pack, old *setup.Stack, now setup.Now) {
	t.Helper()
	known = slowStack(t)
	was := built(t, known, wanted(apps, ""))
	now = running(&was)
	now.Read = func(string) ([]byte, error) { return []byte("there: true\n"), nil }
	return known, &was, now
}

func TestLateSteps(t *testing.T) {
	s, err := setup.Read([]byte(wanted(vaultApps, "")), slowStack(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(map[string]string{"vault.token": "a-token"}, nil); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, empty())
	if err != nil {
		t.Fatal(err)
	}
	at, got := from(work)
	if want := []string{"wait croft-twofold", "make folder in mount croft-keeper", "add croft-keeper", "wait croft-scout", "switch on croft-keeper"}; !slices.Equal(got, want) {
		t.Fatalf("Croft would %q, want %q", got, want)
	}
	// Nothing before that may need the mount.
	for _, step := range work.Steps[:at] {
		if step.Do == engine.Add && step.Entry.List == "/folders" {
			t.Errorf("Croft adds the folder too early: %s", step.Command())
		}
	}
	made := work.Steps[at+1]
	if f := *made.InMount; f != (engine.MountFolder{App: "Twofold", In: "/srv/media/data/streams", Path: "twofold/films", UID: 1000, GID: 1001}) || !strings.HasPrefix(made.Image, "example.org/keeper:1@sha256:") {
		t.Errorf("the folder is %+v, with %s", f, made.Image)
	}
	if e := work.Steps[at+2].Entry; string(e.Body) != `{"path":"/data/streams/twofold/films"}` {
		t.Errorf("the keeper gets %s", e.Body)
	}
	if w := work.Steps[at+3].Wait; *w != (engine.Wait{App: "Scout", Until: "fill its list", Call: "/info"}) {
		t.Errorf("Croft waits for %+v", w)
	}
	if e := work.Steps[at+4].Entry; e.On != "on" || e.Put != "/clients/{id}" || e.What != "Scout" || e.Same[0].Is != "scout" {
		t.Errorf("Croft switches on %+v", e)
	}
	if left := strings.Join(work.Finish, "\n"); strings.Contains(left, "/data/streams") || strings.Contains(left, "Scout") {
		t.Errorf("Croft leaves its own work to the person: %s", left)
	}
}

func TestLateStepsAgain(t *testing.T) {
	known, old, now := builtSlow(t, vaultApps)
	late := []string{"wait croft-twofold", "make folder in mount croft-keeper", "add croft-keeper", "wait croft-scout", "switch on croft-keeper"}

	now.Unfinished = true
	work := planOn(t, known, old, wanted(vaultApps, ""), now)
	if at, got := from(work); at != 0 || !slices.Equal(got, late) || len(work.Back) != 0 || work.Title != "Finish the setup of the stack in /srv/media." {
		t.Errorf("after an unfinished setup, Croft would first do %d steps, and then %q: %+v", at, got, work)
	}

	// The rest may not be there any more, so Croft makes sure of that first.
	now.Containers["croft-keeper"] = false
	if at, got := from(planOn(t, known, old, wanted(vaultApps, ""), now)); at == 0 || !slices.Equal(got, late) {
		t.Errorf("with an app that stopped, Croft would do %d steps, and then %q", at, got)
	}

	now.Containers["croft-keeper"], now.Unfinished = true, false
	if at, got := from(planOn(t, known, old, wanted(vaultApps, ""), now)); at == 0 || !slices.Equal(got, late) {
		t.Errorf("after a whole setup, Croft would do %d steps, and then %q", at, got)
	}
}

// Someone can have switched it off since, or deleted the folder. A change that is
// about something else leaves that alone.
func TestLateStepsOfAChange(t *testing.T) {
	known, old, now := builtSlow(t, "keeper, twofold")
	if _, got := from(planOn(t, known, old, wanted(vaultApps, ""), now)); !slices.Equal(got, []string{"wait croft-scout", "switch on croft-keeper"}) {
		t.Errorf("a new scout: %q", got)
	}
	if _, got := from(planOn(t, known, old, wanted("keeper, twofold, player", ""), now)); len(got) != 0 {
		t.Errorf("only a player is new: %q", got)
	}
	now.Unfinished = true
	if _, got := from(planOn(t, known, old, wanted("keeper, twofold, player", ""), now)); len(got) != 3 {
		t.Errorf("a new player, and the setup isn't done: %q", got)
	}
}

// Removing an app from an unfinished stack still does the rest. A person has to
// see that Croft waits, so those steps don't hide under the removal.
func TestLateStepsOfARemoval(t *testing.T) {
	known, old, now := builtSlow(t, vaultApps+", player")
	settings := now.Read
	now.Read = func(path string) ([]byte, error) {
		if path == "/srv/media/croft.yaml" { // Croft writes the new choices there.
			return nil, nil
		}
		return settings(path)
	}
	for unfinished, want := range map[bool]int{true: 5, false: 0} {
		now.Unfinished = unfinished
		next, leaving, err := old.Without("croft-player", true, known)
		if err != nil {
			t.Fatal(err)
		}
		work, err := next.Work(old, now)
		if err != nil {
			t.Fatal(err)
		}
		at, late := from(work)
		if len(late) != want {
			t.Errorf("unfinished is %v, and the rest is %q", unfinished, late)
		}
		for i, part := range leaving.Parts(work.Steps) {
			if (part == "") != (i >= at) {
				t.Errorf("a person reads %q for %s", part, work.Steps[i].Say())
			}
		}
	}
}
