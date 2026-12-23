package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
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
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

var update = flag.Bool("update", false, "write the answers that the page's tests use")

// The page's tests use these answers. They come from the real code, so the page
// can't be tested against something that Croft never says.
func TestAnswers(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	stopped := at.Add(-16 * time.Minute)

	broken := stack()
	change(&broken, "rclone/running", func(r *engine.Result) {
		r.Status, r.Down, r.Say, r.Stopped = pack.Broken, true, "The mount died because rclone stopped.", &stopped
		r.Evidence = []string{"Container rclone stopped. Its last exit code was 137.", "It left a dead mount at /mnt/usenet."}
		r.Fix = &engine.Fix{Say: "Clear the dead mount, then start rclone again.", Command: "sudo umount -l /mnt/usenet && docker restart rclone"}
	})
	change(&broken, "jellyfin/plays@rclone", func(r *engine.Result) { r.Status, r.BlockedBy, r.Played = engine.Blocked, "rclone/running", false })

	fixable := stack()
	fixable.Results = slices.Clone(broken.Results)
	change(&fixable, "rclone/running", func(r *engine.Result) { r.Fix = &engine.Fix{Say: r.Fix.Say, Command: r.Fix.Command, Steps: steps} })

	untested := stack()
	change(&untested, "jellyfin/plays@rclone", func(r *engine.Result) { r.Status, r.NeedsYes, r.Played = pack.Unknown, true, false })

	fetch := stack()
	change(&fetch, "infinidysk/running", func(r *engine.Result) {
		r.Status, r.Down, r.Say = pack.Broken, true, "InfiniDysk isn't answering."
	})

	keyless := stack()
	for _, check := range []string{"folders", "warnings"} {
		keyless.Results = append(keyless.Results, engine.Result{
			ID: "sonarr/" + check, Container: "sonarr", App: "Sonarr", Status: pack.Unknown, Say: "Croft needs a key for Sonarr.",
			Evidence: []string{"It answered with HTTP status 401."}, Fix: &engine.Fix{Say: "Copy the API key from Sonarr's settings."},
		})
	}

	many := stack()
	many.Results = slices.Clone(broken.Results)
	change(&many, "sonarr/running", func(r *engine.Result) { r.Notes = []string{"An update is available"} })
	many.NotChecked = []string{"backup", "dns", "homepage", "photos", "watchtower"}

	for name, report := range map[string]engine.Report{
		"working": stack(), "broken": broken, "fixable": fixable, "untested": untested, "many": many,
		"fetch": fetch, "keyless": keyless,
		"nothing": {NotChecked: []string{"homepage"}},
	} {
		compare(t, name, overview.Build(report, at))
	}
}

func compare(t *testing.T, name string, answer any) {
	t.Helper()
	got, err := json.MarshalIndent(answer, "", "\t")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	file := "tests/" + name + ".json"
	if *update {
		if err := os.WriteFile(file, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file) //nolint:gosec // The names are in this file.
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s is out of date. Run go test ./web -update, then the page's tests.", file)
	}
}

// steps clear the dead mount and start rclone again.
var steps = []engine.Step{
	{Do: engine.Unmount, Container: "rclone", Image: "sha256:1f2e", Path: "/mnt/usenet"},
	{Do: engine.Start, Container: "rclone"},
}

// The same for plans, and for how they went.
func TestPlans(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	fix, _ := changes.For(engine.Result{ID: "rclone/running", Say: "The mount died because rclone stopped.", Fix: &engine.Fix{Say: "Clear the dead mount, then start rclone again.", Steps: steps}})
	fix = fix.Reading()
	doing := func(i int) changes.Point { return changes.Point{Stage: changes.Doing, Step: i} }
	checking := changes.Point{Stage: changes.Checking}
	for name, went := range map[string]struct {
		points []changes.Point
		out    changes.Outcome
	}{
		"job-running": {points: []changes.Point{doing(0), doing(1)}},
		"job-worked":  {[]changes.Point{doing(0), doing(1), checking}, changes.Outcome{Result: history.Worked, Say: "Fixed."}},
		"job-back": {[]changes.Point{doing(0), doing(1), {Stage: changes.GoingBack, Say: "Stop container rclone."}, checking}, changes.Outcome{
			Result: history.Undone, Say: "Step 2 of 2 didn't work. docker said \"no such image\". Croft put back how it was.",
		}},
	} {
		reached, over := make(chan struct{}), make(chan struct{})
		d := &desk.Desk{
			Password: password, Life: t.Context(), Now: func() time.Time { return at },
			Make: func(context.Context, api.Ask) (desk.Work, error) {
				return desk.Work{Plan: fix, Title: fix.Say, Why: fix.Title, CanRead: true}, nil
			},
			Apply: func(_ context.Context, _ string, _ desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
				for _, p := range went.points {
					reach(p)
				}
				close(reached)
				<-over
				return went.out, nil
			},
		}
		plan, err := d.Plan(t.Context(), api.Ask{Kind: api.KindFix, Of: "rclone/running", Reads: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Approve(t.Context(), plan.ID, "a good one"); err != nil {
			t.Fatal(err)
		}
		<-reached
		if went.out.Result == "" {
			compare(t, "plan", plan)
			compare(t, name, d.Job())
		}
		close(over)
		d.Wait()
		if went.out.Result != "" {
			compare(t, name, d.Job())
		}
	}
	compare(t, "updates", []api.Update{
		{Container: "radarr", App: "Radarr", Newer: true, From: "7.0.2.10733-ls330", To: "7.0.3.10918-ls331"}, {Container: "jellyfin", App: "Jellyfin", Newer: true, From: "12.3ubu2604-ls62"},
		{Container: "seerr", App: "Seerr", From: "v3.5.2"}, {Container: "sonarr", App: "Sonarr", From: "4.0.20.3014-ls10"},
		{Container: "rclone", App: "rclone", From: "v1.72.0", Why: "Croft can't update rclone. rclone is fixed to one exact image in your Compose file. Change it there to update."},
	})
}

// stack is a working stack with one source on disk and one behind a mount.
func stack() engine.Report {
	r := engine.Report{
		Apps: []engine.App{
			{Container: "seerr", Name: "Seerr", Job: pack.RequestManager},
			{Container: "sonarr", Name: "Sonarr", Job: pack.SeriesManager},
			{Container: "radarr", Name: "Radarr", Job: pack.FilmManager},
			{Container: "prowlarr", Name: "Prowlarr", Job: pack.IndexerManager},
			{Container: "infinidysk", Name: "InfiniDysk", Job: pack.DownloadClient, Source: pack.UsenetStreamed},
			{Container: "sabnzbd", Name: "SABnzbd", Job: pack.DownloadClient, Source: pack.UsenetDownloaded},
			{Container: "rclone", Name: "rclone", Job: pack.StreamMount},
			{Container: "jellyfin", Name: "Jellyfin", Job: pack.MediaServer},
		},
		NotChecked: []string{"homepage", "watchtower"},
	}
	for _, a := range r.Apps {
		r.Results = append(r.Results, engine.Result{ID: a.Container + "/running", Container: a.Container, App: a.Name, Status: pack.OK, Say: a.Name + " is running."})
	}
	for id, place := range map[string]string{"jellyfin/plays": engine.Disk, "jellyfin/plays@rclone": "rclone"} {
		r.Results = append(r.Results, engine.Result{ID: id, Container: "jellyfin", App: "Jellyfin", Status: pack.OK, Say: "Jellyfin can read Example Film (2020).", Place: place, Played: true})
	}
	slices.SortFunc(r.Results[len(r.Apps):], func(a, b engine.Result) int { return len(a.ID) - len(b.ID) })
	return r
}

func change(r *engine.Report, id string, f func(*engine.Result)) {
	f(&r.Results[slices.IndexFunc(r.Results, func(res engine.Result) bool { return res.ID == id })])
}

// The same for a new stack. The apps and their words come from the packs.
func TestNewStack(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	known, err := pack.LoadKnown(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	choices := api.Choices{Folder: "/srv/media", Room: "3.6 TB free", Machine: "This server has 6 cores, 12 GB of memory and a fast disk.", Fits: string(pack.Fastest)}
	choices.Apps, choices.Accounts = desk.Offers(all, known, func(pack.Pack) bool { return false })
	compare(t, "choices", choices)

	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Speed: pack.Fastest, Apps: []string{
		"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "infinidysk-v2", "qbittorrent", "gluetun",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(map[string]string{
		"gluetun":    "[Interface]\nPrivateKey = a\nAddress = 10.0.0.2/32\n[Peer]\nPublicKey = b\nEndpoint = 203.0.113.7:51820\n",
		"login.name": "sam", "login.password": "a good one",
		"usenet-provider.address": "news.example.com", "usenet-provider.name": "sam", "usenet-provider.password": "a good one", "usenet-provider.connections": "10",
		"usenet-indexer.address": "https://indexer.example.com", "usenet-indexer.key": "a good one",
	}, known); err != nil {
		t.Fatal(err)
	}
	work, err := stack.Work(nil, setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	review, err := desk.Review(stack)
	if err != nil {
		t.Fatal(err)
	}
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(context.Context, api.Ask) (desk.Work, error) {
			p := changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done})
			return desk.Work{Plan: p, Title: p.Title, Why: p.Say, Review: review, Finish: work.Finish}, nil
		},
		Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			for i := range w.Plan.Steps {
				reach(changes.Point{Stage: changes.Doing, Step: i})
			}
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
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
	compare(t, "setup-plan", plan)
	compare(t, "setup-ready", d.Job())
}

// The same for an app that leaves the stack.
func TestLeavingStack(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	first, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: []string{
		"jellyfin", "radarr", "sonarr", "prowlarr", "sabnzbd", "qbittorrent", "gluetun",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	file, err := first.Compose()
	if err != nil {
		t.Fatal(err)
	}
	there, err := setup.Written(file, all)
	if err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return true }, Read: func(string) ([]byte, error) { return nil, nil }}
	for _, name := range there.Containers() {
		now.Containers[name] = true
	}
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(_ context.Context, ask api.Ask) (desk.Work, error) {
			next, leaving, err := there.Without("croft-"+ask.Of, ask.Now, all)
			if err != nil {
				return desk.Work{}, err
			}
			work, err := next.Work(&there, now)
			if err != nil {
				return desk.Work{}, err
			}
			p := changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done})
			return desk.Work{Plan: p, Title: leaving.Title, Why: leaving.Why, Parts: leaving.Parts(p.Steps), CanFinish: leaving.CanFinish, Finishes: leaving.Finishes}, nil
		},
		Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			for i := range w.Plan.Steps {
				reach(changes.Point{Stage: changes.Doing, Step: i})
			}
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
		},
	}
	for _, how := range []struct {
		plan, job string
		now       bool
	}{{"plan-finish", "job-finishes", false}, {"plan-remove", "job-removed", true}} {
		plan, err := d.Plan(t.Context(), api.Ask{Kind: api.KindRemove, Of: "sabnzbd", Now: how.now})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Approve(t.Context(), plan.ID, "a good one"); err != nil {
			t.Fatal(err)
		}
		d.Wait()
		compare(t, how.plan, plan)
		compare(t, how.job, d.Job())
	}
}

// The same for a new search. Croft says only that the app took it.
func TestSearchAgain(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	how := all[slices.IndexFunc(all, func(p pack.Pack) bool { return p.ID == "radarr" })]
	search := how.Follow[0].Search
	p := changes.Search(engine.Step{Do: engine.Seek, Container: "radarr", Search: &engine.Search{
		App: how.Name, Item: "Big Buck Bunny (2008)", Text: search.Say, Path: how.Calls[search.Call].Post, Body: map[string]any{"name": "MoviesSearch", "movieIds": []int{2}},
	}})
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(context.Context, api.Ask) (desk.Work, error) {
			return desk.Work{Plan: p, Title: p.Title, Why: p.Say}, nil
		},
		Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			reach(changes.Point{Stage: changes.Doing})
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
		},
	}
	plan, err := d.Plan(t.Context(), api.Ask{Kind: api.KindSearch, Of: "radarr/2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Approve(t.Context(), plan.ID, "a good one"); err != nil {
		t.Fatal(err)
	}
	d.Wait()
	compare(t, "plan-search", plan)
	compare(t, "job-searched", d.Job())
}
