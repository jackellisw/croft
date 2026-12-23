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
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A new stack that ends with a sign-in: the setup stops there, and goes on after it.
func TestOwner(t *testing.T) {
	at := time.Date(2026, 12, 23, 21, 31, 0, 0, time.UTC)
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Speed: pack.Fastest, Apps: []string{
		"plex", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd", "bazarr",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }}
	stack.At([]string{"192.168.1.20"})
	stack.Settle(nil, now)
	whole, err := stack.Work(nil, now)
	if err != nil {
		t.Fatal(err)
	}
	file, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	built, err := setup.Written(file, all)
	if err != nil {
		t.Fatal(err)
	}
	next := built
	next.At([]string{"192.168.1.20"})
	next.SignedIn()
	now.Unfinished = true
	for _, name := range built.Containers() {
		now.Containers[name] = true
	}
	rest, err := next.Work(&built, now)
	if err != nil {
		t.Fatal(err)
	}
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	halfway, goOn := make(chan struct{}), make(chan struct{})
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(_ context.Context, ask api.Ask) (desk.Work, error) {
			work := whole
			if ask.Kind == api.KindOwner {
				work = rest
			}
			p := changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done})
			made := desk.Work{Plan: p, Title: p.Title, Why: p.Say, GoOn: "croft setup " + stack.List()}
			if ask.Kind == api.KindOwner {
				made.Parts = next.OwnerParts(p.Steps)
			}
			return made, nil
		},
		Apply: func(_ context.Context, id string, w desk.Work, yes *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			if err := yes.Use(id); err != nil {
				return changes.Outcome{}, err
			}
			first := w.Plan.Steps[0].Claim != nil
			for i, step := range w.Plan.Steps {
				if step.Claim != nil && !first {
					return changes.Outcome{Result: history.Unfinished, Say: w.Plan.Done + " The last steps wait until you sign in to " + step.Claim.App + ".", Rest: w.Plan.Steps[i:]}, nil
				}
				reach(changes.Point{Stage: changes.Doing, Step: i})
				if i == 2 && first {
					close(halfway)
					<-goOn
				}
			}
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
		},
	}
	run := func(kind, password string) api.Plan {
		plan, err := d.Plan(t.Context(), api.Ask{Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Approve(t.Context(), plan.ID, password, nil); err != nil {
			t.Fatal(err)
		}
		return plan
	}
	run(api.KindSetup, "a good one")
	d.Wait()
	compare(t, "setup-owner", d.Job())
	plan := run(api.KindOwner, "")
	compare(t, "plan-owner", plan)
	<-halfway
	compare(t, "job-owner-running", d.Job())
	close(goOn)
	d.Wait()
	compare(t, "job-owner", d.Job())

	p := stack.App("plex")
	how, takes := p.Run.Owner, p.Run.Takes
	compare(t, "owner", api.Owner{
		Container: stack.Container(p), Pack: p.ID, Name: p.Name, Button: how.Button, Say: how.Say, Parts: slices.Compact(next.OwnerParts(rest.Steps)),
		Code: api.OwnerCode{ID: engine.OwnerCode, Name: how.Paste.Name, Note: how.Paste.Say, Link: takes.Link, Pattern: takes.Pattern, Wrong: how.Paste.Wrong, Late: takes.Late},
	})
	// The containers are those of the picture, and Croft asked them.
	shortcut := stack.App("bazarr").Run.Shortcut
	compare(t, "connected", []api.Connected{
		{App: "seerr", To: []string{"plex", "radarr", "sonarr"}, Missing: []string{}, Added: []string{}},
		{App: "plex", To: []string{}, Missing: []string{}, Added: []string{"Films", "Shows"}},
		{App: "radarr", To: []string{"plex", "sabnzbd"}, Missing: []string{}, Added: []string{}},
		{App: "sonarr", To: []string{"plex", "sabnzbd"}, Missing: []string{}, Added: []string{}},
		{App: "bazarr", To: []string{"sonarr", "radarr"}, Missing: []string{}, Added: []string{"English subtitles"}, Shortcut: &api.Shortcut{Say: shortcut.Say, Path: shortcut.Path}},
	})
}
