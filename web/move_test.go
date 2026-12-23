package web_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	changes "github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// What the page shows while the apps move out of a container that holds several, and back.
func TestMove(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	moving := engine.Moving{
		Several: engine.Several{Container: docker.Container{Name: "media", ID: "abc"}}, UID: 1000, GID: 1000,
		Shares: []docker.Mount{{Source: "/srv/media", Destination: "/media", RW: true, Propagation: "rprivate"}},
	}
	// The containers have the same IDs as in the picture of a working stack.
	page := api.Move{Container: "media", Apps: []api.MoveApp{}, Stay: []api.MoveApp{}, Unseen: []string{}, Folder: "/srv/croft", Room: "812 GB free"}
	for _, id := range []string{"prowlarr", "radarr", "sabnzbd", "sonarr"} {
		p := all[slices.IndexFunc(all, func(p pack.Pack) bool { return p.ID == id })]
		port := p.Run.Ports[p.API.Port]
		mover := engine.Mover{Held: engine.Held{Pack: p, Folder: "/srv/old/" + id}, Port: docker.Port{Inside: port, Outside: port}}
		if id == "sonarr" {
			mover.Entries = []engine.Entry{{
				App: p.Name, What: "SABnzbd", List: "/api/v3/downloadclient", Each: ".", Put: "/api/v3/downloadclient/{id}",
				Same: []pack.Test{{At: "host", Is: "localhost"}, {At: "port", Is: 8080}}, To: []pack.Test{{At: "host", Is: "sabnzbd"}, {At: "port", Is: 8080}},
			}}
		}
		moving.Apps = append(moving.Apps, mover)
		page.Apps = append(page.Apps, api.MoveApp{Pack: id, Name: p.Name, What: p.What})
	}
	player := all[slices.IndexFunc(all, func(p pack.Pack) bool { return p.ID == "jellyfin" })]
	page.Stay = append(page.Stay, api.MoveApp{Pack: player.ID, Name: player.Name, What: player.What, Why: "Croft can't move it yet"})
	page.Unseen = []string{"/srv/other"}
	compare(t, "move", page)
	refused := page
	refused.Why, refused.Command, refused.Folder, refused.Room = "Docker would start it again by itself.", "docker update --restart unless-stopped media", "", ""
	compare(t, "move-refused", refused)
	compare(t, "move-none", api.Move{Apps: []api.MoveApp{}, Stay: []api.MoveApp{}, Unseen: []string{}})

	stack, err := setup.From(moving, "/srv/croft", "Europe/London", all)
	if err != nil {
		t.Fatal(err)
	}
	done := api.Move{Container: "media", Moved: true, Apps: slices.Clone(page.Apps), Stay: []api.MoveApp{}, Unseen: []string{}, Folder: "/srv/croft", Room: page.Room}
	for i := range done.Apps {
		done.Apps[i].Container = done.Apps[i].Pack
	}
	compare(t, "move-done", done)

	work, parts, err := stack.Move(moving, setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Ports: map[int]bool{}})
	if err != nil {
		t.Fatal(err)
	}
	move := changes.MoveOver(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done, Undone: work.Undone, Costs: work.Costs}, "media")
	back, err := changes.GoBack(1, move, stack.Down(stack.Text()), stack.Up())
	if err != nil {
		t.Fatal(err)
	}
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(_ context.Context, ask api.Ask) (desk.Work, error) {
			if ask.Kind == api.KindMove {
				return desk.Work{Plan: move, Title: move.Title, Why: move.Say, Parts: parts}, nil
			}
			return desk.Work{Plan: back, Title: back.Title, Why: back.Say, Parts: []string{"Stop the separate apps", "Start the old one"}}, nil
		},
		Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			for i := range w.Plan.Steps {
				reach(changes.Point{Stage: changes.Doing, Step: i})
			}
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
		},
	}
	for _, name := range []string{api.KindMove, api.KindMoveBack} {
		plan, err := d.Plan(t.Context(), api.Ask{Kind: name})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Approve(t.Context(), plan.ID, "a good one"); err != nil {
			t.Fatal(err)
		}
		d.Wait()
		compare(t, "plan-"+name, plan)
		compare(t, "job-"+name, d.Job())
	}
}
