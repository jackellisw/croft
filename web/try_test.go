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
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// What the page shows before, during and after somebody tries another media server.
func TestTry(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Speed: pack.Fastest, Apps: []string{
		"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd",
	}}, all)
	if err != nil {
		t.Fatal(err)
	}
	file, err := old.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if old, err = setup.Written(file, all); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{
		Containers: map[string]bool{}, Used: func(string) bool { return false }, Has: func(string) bool { return false },
		Read: func(string) ([]byte, error) { return nil, nil },
	}
	for _, name := range old.Containers() {
		now.Containers[name] = true
	}
	next, err := old.Try("plex", all)
	if err != nil {
		t.Fatal(err)
	}
	next.Settle(&old, now)
	plan := func(w setup.Work) changes.Plan {
		return changes.Build(changes.Plan{Title: w.Title, Say: w.Say, Whole: w.Whole, Steps: w.Steps, Back: w.Back, Undo: w.Undo, Done: w.Done, Undone: w.Undone})
	}
	works := map[string]desk.Work{}
	starts, err := next.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	works[api.KindTry] = desk.Work{Plan: plan(starts), Parts: next.TryParts(starts.Steps), Wants: desk.Wants(next, false), Answers: next.Answers, Finish: starts.Finish, GoOn: "croft setup " + next.List()}
	if file, err = next.Compose(); err != nil {
		t.Fatal(err)
	}
	trial, err := setup.Written(file, all)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range trial.Containers() {
		now.Containers[name] = true
	}
	for kind, main := range map[string]bool{api.KindTryMain: true, api.KindTryBack: false} {
		from := trial
		if !main {
			w, err := trial.Switch(true, now)
			if err != nil {
				t.Fatal(err)
			}
			text := w.Steps[len(w.Steps)-1].File.Text
			if from, err = setup.Written([]byte(text), all); err != nil {
				t.Fatal(err)
			}
		}
		w, err := from.Switch(main, now)
		if err != nil {
			t.Fatal(err)
		}
		works[kind] = desk.Work{Plan: plan(w), Parts: from.SwitchParts(main, w.Steps)}
	}
	ends, err := trial.Stop(all)
	if err != nil {
		t.Fatal(err)
	}
	stops, err := ends.Work(&trial, now)
	if err != nil {
		t.Fatal(err)
	}
	works[api.KindTryStop] = desk.Work{Plan: plan(stops), Parts: trial.StopParts(stops.Steps)}
	stops.Steps, stops.Say, stops.Undo = append(slices.Clone(stops.Steps), trial.Wipe()...), "", "Nothing brings back the settings that Croft deletes."
	wiped := desk.Work{Plan: plan(stops), Parts: trial.StopParts(stops.Steps)}

	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	waits, over := make(chan struct{}), make(chan struct{})
	d := &desk.Desk{
		Password: password, Life: t.Context(), Now: func() time.Time { return at },
		Make: func(_ context.Context, ask api.Ask) (desk.Work, error) {
			w := works[ask.Kind]
			if ask.Wipe {
				w = wiped
			}
			w.Title, w.Why = w.Plan.Title, w.Plan.Say
			return w, nil
		},
		Apply: func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(changes.Point)) (changes.Outcome, error) {
			late := w.Plan.Late()
			for i := range late {
				reach(changes.Point{Stage: changes.Doing, Step: i})
			}
			if late < len(w.Plan.Steps) {
				reach(changes.Point{Stage: changes.Checking, Soon: true})
				reach(changes.Point{Stage: changes.Waiting, Step: late})
				close(waits)
				<-over
				for i := late + 1; i < len(w.Plan.Steps); i++ {
					reach(changes.Point{Stage: changes.Doing, Step: i})
				}
			}
			reach(changes.Point{Stage: changes.Checking})
			return changes.Outcome{Result: history.Worked, Say: w.Plan.Done}, nil
		},
	}
	typed := map[string]string{"login.name": "sam", "login.password": "made-up-password", "code": "claim-made-up-code"}
	for _, kind := range []string{api.KindTry, api.KindTryMain, api.KindTryBack, api.KindTryStop} {
		plan, err := d.Plan(t.Context(), api.Ask{Kind: kind, Of: "plex"})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.Approve(t.Context(), plan.ID, "a good one", typed); err != nil {
			t.Fatal(err)
		}
		if kind == api.KindTry {
			<-waits
			compare(t, "job-try-waiting", d.Job())
			close(over)
		}
		d.Wait()
		compare(t, "plan-"+kind, plan)
		compare(t, "job-"+kind, d.Job())
	}
	wipes, err := d.Plan(t.Context(), api.Ask{Kind: api.KindTryStop, Of: "plex", Wipe: true})
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "plan-try-wipe", wipes)

	compareTrials(t, all, trial, at)
}

// compareTrials writes down what the page hears about a trial.
func compareTrials(t *testing.T, all []pack.Pack, trial setup.Stack, at time.Time) {
	t.Helper()
	count := func(n int) *int { return &n }
	// The container has the same ID as in the picture of a working stack.
	first := api.Server{Pack: "jellyfin", Name: "Jellyfin", Container: "jellyfin", Port: 8096, Told: api.Unknown}
	people := []api.TryPerson{{Name: "sam", Owner: true, Joined: api.Unknown}, {Name: "Alex", Joined: api.Unknown}, {Name: "Robin", Joined: api.Unknown}}
	before := api.Try{Of: &first, Choices: []api.TryChoice{}, Managers: trial.Managers(), Helper: "WatchState", Requests: "Seerr", People: people, Copied: api.Unknown}
	for _, p := range all {
		if p.Triable() && p.ID != "jellyfin" {
			words := p.Run.Choice.Try
			before.Choices = append(before.Choices, api.TryChoice{Pack: p.ID, Name: p.Name, Line: words.Line, Logins: words.Logins, Paid: words.Paid})
		}
	}
	compare(t, "try", before)
	keyless := before
	keyless.Choices, keyless.People, keyless.PeopleUnknown = []api.TryChoice{}, []api.TryPerson{}, true
	keyless.NeedsKey, keyless.Why = true, "Croft has no key for your media server yet."
	compare(t, "try-keyless", keyless)
	compare(t, "try-refused", api.Try{Of: &first, Choices: []api.TryChoice{}, Managers: []string{}, People: []api.TryPerson{}, Copied: api.Unknown, Why: "Croft can do this only in a stack that it built."})

	one, two := first, api.Server{Pack: "plex", Name: "Plex", Container: "croft-plex", Port: 32400, Titles: count(212), Told: api.OK}
	one.Titles, one.Told = count(340), api.OK
	on := before
	on.Choices, on.Of, on.With, on.Unfinished, on.Copied = []api.TryChoice{}, &one, &two, true, api.Warning
	on.People = []api.TryPerson{{Name: "sam", Owner: true, Joined: api.OK}, {Name: "Alex", Joined: api.OK}, {Name: "Robin", Joined: api.Warning}}
	compare(t, "try-on", on)
	ready, found := on, two
	found.Titles = count(340)
	ready.With, ready.Unfinished, ready.Copied = &found, false, api.OK
	compare(t, "try-ready", ready)
	main, tested := ready, found
	tested.Tested = &at
	main.With, main.Main = &tested, true
	compare(t, "try-main", main)
}
