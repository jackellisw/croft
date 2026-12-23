package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const madeUp = "a-made-up-password"

func ownLogin() map[string]string {
	return map[string]string{"login.name": "sam", "login.password": madeUp}
}

func opensIn(work []engine.Step) []string {
	var apps []string
	for _, step := range work {
		if step.Do == engine.OpenUp {
			for _, g := range step.Opening.Gates {
				apps = append(apps, g.Container)
			}
		}
	}
	slices.Sort(apps)
	return apps
}

// lockable are apps that stay on the server until they have a login.
func lockable(t *testing.T) []string {
	t.Helper()
	return []string{startableWith(t, pack.FilmManager, ""), startableWith(t, pack.IndexerManager, ""), startableWith(t, pack.DownloadClient, pack.Torrents)}
}

func containersOf(apps []string) []string {
	var list []string
	for _, app := range apps {
		list = append(list, "croft-"+app)
	}
	slices.Sort(list)
	return list
}

func TestPlanOpen(t *testing.T) {
	folder := t.TempDir()
	locked, player := lockable(t), startableWith(t, pack.MediaServer, "")
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, builtStack(t, folder, "", append(locked, player)...)...))
	want := containersOf(locked)

	found, err := opener{}.Open(t.Context())
	if err != nil || found.Why != "" || found.Stay == nil {
		t.Fatalf("got %+v, %v", found, err)
	}
	var can []string
	for _, a := range found.Apps {
		can = append(can, a.Container)
	}
	slices.Sort(can)
	if !slices.Equal(can, want) {
		t.Errorf("Croft offers to open %q, want %q", can, want)
	}

	ask := api.Ask{Kind: api.KindOpen, Typed: ownLogin()}
	work, err := makeWork(t.Context(), "", ask)
	if err != nil {
		t.Fatal(err)
	}
	if got := opensIn(work.Plan.Steps); !slices.Equal(got, want) || len(work.Parts) != len(work.Plan.Steps) || work.Title != "Open your apps on your home network." {
		t.Errorf("Croft would open %q, with the parts %q and the title %q", got, work.Parts, work.Title)
	}
	if len(work.Plan.Back) == 0 || !strings.Contains(work.Plan.Undo, "A login that Croft set stays in its app.") {
		t.Errorf("there is no way back: %q", work.Plan.Undo)
	}
	for _, step := range work.Plan.Steps {
		if step.Do == engine.Pull || strings.Contains(step.Say()+step.Command(), madeUp) {
			t.Errorf("the plan has %s", step.Command())
		}
	}
	if again, err := work.Again(t.Context()); err != nil || again.ID != work.Plan.ID {
		t.Errorf("the plan isn't the same a second time: %v", err)
	}
	if work.Drop(); len(ask.Typed) != 0 {
		t.Error("Croft still has the password")
	}
}

func TestPlanOpenRefuses(t *testing.T) {
	refused := func(want string, typed map[string]string) {
		t.Helper()
		_, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindOpen, Typed: typed})
		if no, ok := errors.AsType[api.Refusal](err); !ok || !strings.Contains(string(no), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, there{name: "films", project: "other", folder: "/srv/other", running: true}.String()))
	refused(notOurs, ownLogin())
	if found, err := (opener{}).Open(t.Context()); err != nil || found.Why != notOurs || found.Apps == nil {
		t.Errorf("in somebody else's stack: %+v, %v", found, err)
	}

	folder := t.TempDir()
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, builtStack(t, folder, "", lockable(t)...)...))
	refused("password", map[string]string{"login.name": "sam", "login.password": "short"})
	if err := os.WriteFile(folder+"/compose.yaml", []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("someone has changed it since", ownLogin())
	if found, err := (opener{}).Open(t.Context()); err != nil || !strings.Contains(found.Why, "someone has changed it since") {
		t.Errorf("with an edited file: %+v, %v", found, err)
	}
}

func TestPlanNewWithOneLogin(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t))
	locked, player := lockable(t), startableWith(t, pack.MediaServer, "")
	folder := t.TempDir() + "/media"
	no, yes := false, true
	for name, tt := range map[string]struct {
		typed map[string]string
		open  *bool
		want  []string
		reach int // How many apps the review says other devices can open.
	}{
		"a login":                    {ownLogin(), nil, containersOf(locked), len(locked)},
		"a login, and the switch on": {ownLogin(), &yes, containersOf(locked), len(locked)},
		"the switch off":             {ownLogin(), &no, nil, 0},
		"no login":                   {nil, &yes, nil, 0},
	} {
		t.Run(name, func(t *testing.T) {
			work, err := planNew(t.Context(), "", api.Wanted{Folder: folder, Apps: append(slices.Clone(locked), player), Typed: tt.typed, Open: tt.open})
			if err != nil {
				t.Fatal(err)
			}
			got := slices.DeleteFunc(opensIn(work.Plan.Steps), func(c string) bool { return c == "croft-"+player })
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("Croft would open %q", got)
			}
			if len(work.Review.Open) != 1+tt.reach {
				t.Errorf("the review names %q", work.Review.Open)
			}
			if strings.Contains(work.Review.Compose, "open_with_login") != (tt.reach > 0) || strings.Contains(work.Review.Compose, madeUp) {
				t.Errorf("the Compose file is\n%s", work.Review.Compose)
			}
		})
	}
}
