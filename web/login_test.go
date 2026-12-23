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

// A new stack for which somebody typed the first login. It works, or another
// person made a login before Croft could.
func TestFirstLogin(t *testing.T) {
	at := time.Date(2026, 12, 23, 21, 31, 0, 0, time.UTC)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Speed: pack.Fastest, Apps: []string{
		"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(map[string]string{"login.name": "sam", "login.password": "a good one"}, nil); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }}
	stack.Settle(nil, now)
	work, err := stack.Work(nil, now)
	if err != nil {
		t.Fatal(err)
	}
	review, err := desk.Review(stack)
	if err != nil {
		t.Fatal(err)
	}
	for name, faster := range map[string]bool{"login": false, "login-missed": true} {
		password := filepath.Join(t.TempDir(), "password.json")
		approvaltest.Save(t, password, "a good one")
		d := &desk.Desk{
			Password: password, Life: t.Context(), Now: func() time.Time { return at },
			Make: func(context.Context, api.Ask) (desk.Work, error) {
				p := changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done})
				return desk.Work{Plan: p, Title: p.Title, Why: p.Say, Review: review, Finish: work.Finish}, nil
			},
			Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
				out := changes.Outcome{Result: history.Worked, Say: w.Plan.Done}
				for i, step := range w.Plan.Steps {
					reach(changes.Point{Stage: changes.Doing, Step: i})
					if !faster || step.Do != engine.Add || len(step.Entry.Needs) == 0 && step.Entry.Login == nil {
						continue
					}
					missed := changes.Point{Stage: changes.Doing, Step: i, Missed: true}
					if step.Entry.Login != nil {
						missed.Say = step.Entry.Login.Else
					}
					reach(missed)
				}
				if faster {
					out.Left = []string{"Jellyfin has another login already, so Croft left it as it is. If you didn't make it, somebody else was faster."}
				}
				reach(changes.Point{Stage: changes.Checking})
				return out, nil
			},
		}
		plan, err := d.Plan(t.Context(), api.Ask{Kind: api.KindSetup, Setup: &api.Wanted{}})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Approve(t.Context(), plan.ID, "a good one"); err != nil {
			t.Fatal(err)
		}
		d.Wait()
		if !faster {
			compare(t, "setup-login-plan", plan)
		}
		compare(t, "setup-"+name, d.Job())
	}
}
