package web_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	changes "github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A new stack whose apps run, while the last steps wait for one that loads its
// library, and then one that fills its list.
func TestSlowStack(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Speed: pack.Fastest, Apps: []string{
		"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "stremthru", "zurg",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	typed := map[string]string{"debrid.service": "torbox", "debrid.token": "made-up", "sign-in-zurg.name": "sam", "sign-in-zurg.token": "made-up"}
	if err := stack.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	work, err := stack.Work(nil, setup.Now{
		Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false },
		SignIns: engine.SignIns{Typed: typed},
	})
	if err != nil {
		t.Fatal(err)
	}
	review, err := desk.Review(stack)
	if err != nil {
		t.Fatal(err)
	}
	plan := changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done})
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	waits, over := make(chan struct{}), make(chan struct{})
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(context.Context, api.Ask) (desk.Work, error) {
			return desk.Work{Plan: plan, Title: plan.Title, Why: plan.Say, Review: review, Finish: work.Finish, GoOn: "croft setup " + stack.List()}, nil
		},
		Apply: func(_ context.Context, _ string, _ desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			late := plan.Late()
			for i := range late {
				reach(changes.Point{Stage: changes.Doing, Step: i})
			}
			reach(changes.Point{Stage: changes.Checking, Soon: true})
			reach(changes.Point{Stage: changes.Waiting, Step: late})
			close(waits)
			<-over
			return changes.Outcome{Result: history.Unfinished, Say: plan.Done + " Zurg wasn't ready after 6 hours.", Rest: plan.Steps[late:]}, nil
		},
	}
	made, err := d.Plan(t.Context(), api.Ask{Kind: api.KindSetup, Setup: &api.Wanted{}})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Approve(t.Context(), made.ID, "a good one"); err != nil {
		t.Fatal(err)
	}
	<-waits
	compare(t, "setup-slow-plan", made)
	compare(t, "setup-waiting", d.Job())
	close(over)
	d.Wait()
	compare(t, "setup-unfinished", d.Job())
}
