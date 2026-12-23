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
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// What the page gets about a stack whose apps open only on the server, and the
// plan that opens them with one login.
func TestOpenAtHome(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: []string{
		"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd", "bazarr", "maintainerr",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	file, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(file, all)
	if err != nil {
		t.Fatal(err)
	}
	found := api.Opening{Apps: []api.OpenApp{}, Stay: []api.OpenApp{}}
	for _, p := range old.Closed() {
		found.Apps = append(found.Apps, api.OpenApp{Container: old.Container(p), Pack: p.ID, Name: p.Name})
	}
	for _, p := range old.Apps {
		if why := old.CanOpen(p); why != "" {
			found.Stay = append(found.Stay, api.OpenApp{Container: old.Container(p), Pack: p.ID, Name: p.Name, Why: why})
		}
	}
	compare(t, "open", found)

	next, err := old.OpenAll(all)
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Take(map[string]string{"login.name": "sam", "login.password": "a good one"}, nil); err != nil {
		t.Fatal(err)
	}
	there := map[string]bool{}
	for _, name := range old.Containers() {
		there[name] = true
	}
	work, err := next.Work(&old, setup.Now{Containers: there, Used: func(string) bool { return true }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	stops, err := next.Restarts(old)
	if err != nil {
		t.Fatal(err)
	}
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(context.Context, api.Ask) (desk.Work, error) {
			p := changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done})
			return desk.Work{Plan: p, Title: p.Title, Why: p.Say, Parts: setup.OpenParts(p.Steps), Stops: stops, Finish: work.Finish}, nil
		},
		Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			for i := range w.Plan.Steps {
				reach(changes.Point{Stage: changes.Doing, Step: i})
			}
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
		},
	}
	plan, err := d.Plan(t.Context(), api.Ask{Kind: api.KindOpen})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Approve(t.Context(), plan.ID, "a good one", nil); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	compare(t, "plan-open", plan)
	compare(t, "job-open", d.Job())
}
