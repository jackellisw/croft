package desk_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

const password = "a good one"

// room is a desk whose clock and work the test controls.
type room struct {
	*desk.Desk
	now time.Time
	// goes is what Croft does when a plan is approved.
	goes func(ctx context.Context, reach func(change.Point)) (change.Outcome, error)
	ran  []string
}

func plan(steps ...engine.Step) change.Plan {
	p, _ := change.For(engine.Result{ID: "films/running", Say: "Films stopped.", Status: pack.Broken, Fix: &engine.Fix{Say: "Start it.", Steps: steps}})
	return p
}

var (
	unmount = engine.Step{Do: engine.Unmount, Container: "films", Path: "/mnt/films"}
	start   = engine.Step{Do: engine.Start, Container: "films"}
)

func newRoom(t *testing.T) *room {
	t.Helper()
	r := &room{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	file := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, file, password)
	r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
		return change.Outcome{Result: history.Worked, Say: "Fixed."}, nil
	}
	r.Desk = &desk.Desk{
		Password: file, Life: t.Context(), Now: func() time.Time { return r.now },
		Make: func(_ context.Context, ask api.Ask) (desk.Work, error) {
			if ask.Of == "gone" {
				return desk.Work{}, nil
			}
			if ask.Of == "fixed" {
				return desk.Work{}, engine.Refusal("films is fixed to one exact image")
			}
			p := plan(unmount, start)
			return desk.Work{Plan: p, Title: p.Say, Why: p.Title, Again: func(context.Context) (change.Plan, error) { return p, nil }}, nil
		},
		Apply: func(ctx context.Context, id string, _ desk.Work, yes *approval.Approval, reach func(change.Point)) (change.Outcome, error) {
			if err := yes.Use(id); err != nil {
				return change.Outcome{}, err
			}
			r.ran = append(r.ran, id)
			return r.goes(ctx, reach)
		},
	}
	return r
}

func (r *room) ask(t *testing.T) api.Plan {
	t.Helper()
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindFix, Of: "films/running"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPlanSaysWhatCannotBeUndone(t *testing.T) {
	p := newRoom(t).ask(t)
	var got []string
	for _, s := range p.Steps {
		got = append(got, s.Effect)
	}
	if want := []string{"Can't be undone", "", "Changes nothing"}; !slices.Equal(got, want) {
		t.Errorf("the steps warn %q, want %q", got, want)
	}
	if !strings.HasPrefix(p.Steps[0].Command, "docker run") || p.Title != "Start it." || p.Why != "Films stopped." {
		t.Errorf("got %+v", p)
	}
}

// Profiles stay in an app that stays. In a new stack, all of it goes away again.
func TestSharedQualityCannotBeUndone(t *testing.T) {
	share := engine.Step{Do: engine.ShareQuality, Container: "helper", Entry: &engine.Entry{App: "Helper", What: "Films", KeyOf: "films"}, Sharing: &engine.Sharing{}}
	for back, want := range map[engine.Action]string{engine.ComposeAll: "Can't be undone", engine.ComposeDown: ""} {
		r := newRoom(t)
		r.Make = func(context.Context, api.Ask) (desk.Work, error) {
			p := change.Build(change.Plan{Title: "Share.", Steps: []engine.Step{share}, Back: []engine.Return{{Step: engine.Step{Do: back, Compose: &docker.Compose{}}, From: 1}}})
			return desk.Work{Plan: p, Title: p.Title}, nil
		}
		if p := r.ask(t); p.Steps[0].Effect != want || p.Steps[0].Say != "Let Helper give Films its quality profiles, once both answer" {
			t.Errorf("%s: got %+v", back, p.Steps[0])
		}
	}
}

func TestRestartSaysWhatStops(t *testing.T) {
	r := newRoom(t)
	r.Make = func(context.Context, api.Ask) (desk.Work, error) {
		p, err := change.Restart(engine.Report{Apps: []engine.App{{Container: "films", Name: "Films", About: engine.About{Restart: []engine.Step{{Do: engine.Restart, Container: "films"}}}}}}, "films")
		return desk.Work{Plan: p, Title: p.Title, Why: p.Say}, err
	}
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindRestart, Of: "films"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "restart" || p.Of != "films" || !slices.Equal(p.Stops, []string{"films"}) || p.Steps[0].Effect != "Stops for a while" || len(p.Back) != 0 {
		t.Errorf("got %+v", p)
	}
}

// seek is a step that has an app search for one film again.
var seek = engine.Step{Do: engine.Seek, Container: "finder", Search: &engine.Search{App: "Finder", Item: "Mr. Film (1999)", Text: "Ask Finder to search again.", Path: "/jobs", Body: map[string]any{"ids": []int{4}}}}

func TestSearchCannotBeUndone(t *testing.T) {
	r := newRoom(t)
	r.Make = func(context.Context, api.Ask) (desk.Work, error) {
		p := change.Search(seek)
		return desk.Work{Plan: p, Title: p.Title, Why: p.Say}, nil
	}
	r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
		return change.Outcome{Result: history.Worked, Say: change.Search(seek).Done}, nil
	}
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindSearch, Of: "finder/4"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != "search" || p.Of != "finder/4" || len(p.Steps) != 2 || p.Steps[0].Effect != "Can't be undone" || !strings.HasPrefix(p.Steps[0].Command, `POST /jobs to container finder, with {"ids":[4]}`) || len(p.Stops)+len(p.Back) != 0 {
		t.Errorf("got %+v", p)
	}
	if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if job := r.Job(); !job.Worked || job.CanUndo {
		t.Errorf("got %+v", job)
	}
	// One yes is for one search.
	if err := r.Approve(t.Context(), p.ID, password, nil); err == nil || len(r.ran) != 1 {
		t.Errorf("the same plan again: %v, ran %d times", err, len(r.ran))
	}
}

func TestApprove(t *testing.T) {
	r := newRoom(t)
	p := r.ask(t)
	if r.Job() != nil {
		t.Error("there is a job before anyone approved one")
	}
	if err := r.Approve(t.Context(), p.ID, "a guess", nil); !errors.Is(err, api.ErrWrongPassword) || r.Job() != nil || len(r.ran) > 0 {
		t.Fatalf("a wrong password: %v, job %+v, ran %q", err, r.Job(), r.ran)
	}
	if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if job := r.Job(); job.Running || !job.Worked || job.Say != "Fixed." {
		t.Errorf("got %+v", job)
	}
	// One approval, one run.
	var no api.Refusal
	if err := r.Approve(t.Context(), p.ID, password, nil); !errors.As(err, &no) || len(r.ran) != 1 {
		t.Errorf("the same plan again: %v, ran %d times", err, len(r.ran))
	}
}

func TestNewStack(t *testing.T) {
	const key = "a-private-key"
	for result, finish := range map[history.Result]int{history.Worked: 1, history.Failed: 0} {
		r := newRoom(t)
		r.Make = func(_ context.Context, ask api.Ask) (desk.Work, error) {
			return desk.Work{Plan: plan(start), Typed: ask.Setup.Typed, Review: &api.Review{Compose: "services:"}, Finish: []string{"Make an account."}}, nil
		}
		got := ""
		r.Apply = func(_ context.Context, _ string, work desk.Work, _ *approval.Approval, _ func(change.Point)) (change.Outcome, error) {
			got = work.Typed["tunnel"]
			return change.Outcome{Result: result}, nil
		}
		p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindSetup, Setup: &api.Wanted{Typed: map[string]string{"tunnel": key}}})
		if err != nil || p.Review == nil || p.Review.Compose != "services:" {
			t.Fatalf("%+v, %v", p, err)
		}
		if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
			t.Fatal(err)
		}
		r.Wait()
		if got != key {
			t.Errorf("Croft got %q", got)
		}
		if said, err := json.Marshal([]any{p, r.Job()}); err != nil || strings.Contains(string(said), key) {
			t.Errorf("the page hears the key: %s, %v", said, err)
		}
		if len(r.Job().Finish) != finish {
			t.Errorf("%s: it is left to do %q", result, r.Job().Finish)
		}
	}
}

// While access is off, any program on this machine can ask for a plan. Its file
// must not take the place of the one that the owner approves.
func TestNobodySwapsWhatWasTyped(t *testing.T) {
	r := newRoom(t)
	r.Make = func(_ context.Context, ask api.Ask) (desk.Work, error) {
		return desk.Work{Plan: plan(start), Typed: ask.Setup.Typed}, nil
	}
	got := ""
	r.Apply = func(_ context.Context, id string, work desk.Work, yes *approval.Approval, _ func(change.Point)) (change.Outcome, error) {
		got = work.Typed["tunnel"]
		return change.Outcome{Result: history.Worked}, errors.Join(yes.Use(work.Plan.ID), yes.Use(id))
	}
	ask := func(text string) api.Plan {
		p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindSetup, Setup: &api.Wanted{Typed: map[string]string{"tunnel": text}}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	owner, other := ask("the owner's"), ask("somebody else's")
	if owner.ID == other.ID {
		t.Error("two plans with different files look the same")
	}
	if err := r.Approve(t.Context(), owner.ID, password, nil); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if got != "the owner's" {
		t.Errorf("Croft used %q", got)
	}
	if r.Job().Plan != owner.ID {
		t.Errorf("the page waits for %s and sees %s", owner.ID, r.Job().Plan)
	}
}

// "croft undo" takes back the last change that it can. After a change that has
// no way back, that would be an older one, which nobody asked about.
func TestOnlyAChangeWithAWayBackCanBePutBack(t *testing.T) {
	setting := plan(start)
	setting.Back = []engine.Return{{Step: start, From: 1}}
	for name, tt := range map[string]struct {
		kind   string
		plan   change.Plan
		result history.Result
		want   bool
	}{
		"no way back":     {api.KindFix, plan(unmount, start), history.Worked, false},
		"a way back":      {api.KindFix, change.Build(setting), history.Worked, true},
		"it didn't work":  {api.KindFix, change.Build(setting), history.Undone, false},
		"an undo already": {api.KindUndo, change.Build(setting), history.Worked, false},
	} {
		r := newRoom(t)
		r.Make = func(context.Context, api.Ask) (desk.Work, error) { return desk.Work{Plan: tt.plan}, nil }
		r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
			return change.Outcome{Result: tt.result}, nil
		}
		p, err := r.Plan(t.Context(), api.Ask{Kind: tt.kind})
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
			t.Fatal(err)
		}
		r.Wait()
		if got := r.Job().CanUndo; got != tt.want {
			t.Errorf("%s: the page offers to put it back: %v, want %v", name, got, tt.want)
		}
	}
}

func TestApproveRefuses(t *testing.T) {
	tests := map[string]struct {
		spoil func(r *room, id string)
		want  string
	}{
		"a plan nobody made": {func(r *room, id string) {}, "too old"},
		"an old plan":        {func(r *room, _ string) { r.now = r.now.Add(11 * time.Minute) }, "too old"},
		"no password yet":    {func(r *room, _ string) { r.Password += ".none" }, "no Croft password yet"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := newRoom(t)
			id := r.ask(t).ID
			tt.spoil(r, id)
			if strings.Contains(name, "nobody") {
				id = "0123456789ab"
			}
			var no api.Refusal
			if err := r.Approve(t.Context(), id, password, nil); !errors.As(err, &no) || !strings.Contains(string(no), tt.want) || len(r.ran) > 0 {
				t.Errorf("got %v and ran %q, want %q", err, r.ran, tt.want)
			}
		})
	}
}

// Guessing must be slow, even for a program on this machine.
func TestGuessing(t *testing.T) {
	r := newRoom(t)
	id := r.ask(t).ID
	for range 5 {
		if err := r.Approve(t.Context(), id, "a guess", nil); !errors.Is(err, api.ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	var no api.Refusal
	if err := r.Approve(t.Context(), id, password, nil); !errors.As(err, &no) {
		t.Errorf("after five guesses, the right one gives %v", err)
	}
	r.now = r.now.Add(31 * time.Second)
	if err := r.Approve(t.Context(), id, password, nil); err != nil {
		t.Errorf("after a wait: %v", err)
	}
	r.Wait()
}

func TestSetPassword(t *testing.T) {
	r := newRoom(t)
	var no api.Refusal
	if err := r.SetPassword(t.Context(), password, "short"); !errors.As(err, &no) || !strings.Contains(string(no), "at least 8") {
		t.Errorf("a short one: %v", err)
	}
	if err := r.SetPassword(t.Context(), "", "the next one"); !errors.Is(err, api.ErrWrongPassword) {
		t.Errorf("without the current one: %v", err)
	}
	if err := r.SetPassword(t.Context(), password, "the next one"); err != nil {
		t.Fatal(err)
	}
	id := r.ask(t).ID
	if err := r.Approve(t.Context(), id, password, nil); !errors.Is(err, api.ErrWrongPassword) {
		t.Errorf("the old one still works: %v", err)
	}
	if err := r.Approve(t.Context(), id, "the next one", nil); err != nil {
		t.Errorf("the new one doesn't work: %v", err)
	}
	r.Wait()
}

func TestFirstPassword(t *testing.T) {
	r := newRoom(t)
	r.Password += ".none"
	id := r.ask(t).ID
	if err := r.SetPassword(t.Context(), "", "the first one"); err != nil {
		t.Fatal(err)
	}
	if err := r.Approve(t.Context(), id, "the first one", nil); err != nil {
		t.Error(err)
	}
	r.Wait()
}

// Changing the password must not be the easy way to guess it. Tries here and
// at a plan count together.
func TestGuessingAtTheSettings(t *testing.T) {
	r := newRoom(t)
	id := r.ask(t).ID
	for range 3 {
		if err := r.SetPassword(t.Context(), "a guess", "the next one"); !errors.Is(err, api.ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := r.Approve(t.Context(), id, "a guess", nil); !errors.Is(err, api.ErrWrongPassword) {
			t.Fatal(err)
		}
	}
	var no api.Refusal
	if err := r.SetPassword(t.Context(), password, "the next one"); !errors.As(err, &no) {
		t.Errorf("after five guesses, the right one gives %v", err)
	}
	r.now = r.now.Add(31 * time.Second)
	if err := r.SetPassword(t.Context(), password, "the next one"); err != nil {
		t.Errorf("after a wait: %v", err)
	}
}

func TestSaveKey(t *testing.T) {
	var kept string
	r := newRoom(t)
	r.Keep = func(_ context.Context, container, key string) error {
		if key == "wrong" {
			return engine.Refusal("films doesn't accept that key")
		}
		kept = container + " " + key
		return nil
	}
	for key, want := range map[string]string{
		"": "Paste the key first.", "two words": "That doesn't look like a key. Copy it again.", "a\nb": "That doesn't look like a key. Copy it again.",
		strings.Repeat("a", 2000): "That doesn't look like a key. Copy it again.", "wrong": "Films doesn't accept that key.",
	} {
		var no api.Refusal
		if err := r.SaveKey(t.Context(), "films", key); !errors.As(err, &no) || string(no) != want || kept != "" {
			t.Errorf("%.20q: got %v and kept %q, want %q", key, err, kept, want)
		}
	}
	if err := r.SaveKey(t.Context(), "films", " 1f2e\n"); err != nil || kept != "films 1f2e" {
		t.Errorf("kept %q, %v", kept, err)
	}
}

func TestOnePlanAtATime(t *testing.T) {
	r := newRoom(t)
	let := make(chan struct{})
	r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
		<-let
		return change.Outcome{Result: history.Worked}, nil
	}
	if err := r.Approve(t.Context(), r.ask(t).ID, password, nil); err != nil {
		t.Fatal(err)
	}
	var no api.Refusal
	if err := r.Approve(t.Context(), r.ask(t).ID, password, nil); !errors.As(err, &no) || !strings.Contains(string(no), "busy") {
		t.Errorf("a second plan: %v", err)
	}
	close(let)
	r.Wait()
}

// states writes the steps down as a person sees them.
func states(job *api.Job) []string {
	var list []string
	for _, s := range job.Steps {
		list = append(list, string(s.State)+": "+s.Say)
	}
	return list
}

func TestSteps(t *testing.T) {
	const first, second, last = "Clear the mount at /mnt/films. This uses a throwaway container that can see /mnt and may change its mounts", "Start container films", "Check that everything works"
	doing := func(i int) change.Point { return change.Point{Stage: change.Doing, Step: i} }
	checking := change.Point{Stage: change.Checking}
	back := func(say string) change.Point { return change.Point{Stage: change.GoingBack, Say: say} }
	tests := map[string]struct {
		points []change.Point
		result history.Result
		err    error
		want   []string
	}{
		"all goes well":  {[]change.Point{doing(0), doing(1), checking}, history.Worked, nil, []string{"done: " + first, "done: " + second, "done: " + last}},
		"it didn't help": {[]change.Point{doing(0), doing(1), checking}, history.NotFixed, nil, []string{"done: " + first, "done: " + second, "failed: " + last}},
		"a step fails":   {[]change.Point{doing(0)}, history.Failed, nil, []string{"failed: " + first, "todo: " + second, "todo: " + last}},
		"a step fails and Croft goes back": {[]change.Point{doing(0), doing(1), back("Stop it."), back("Put it back."), checking}, history.Undone, nil,
			[]string{"done: " + first, "failed: " + second, "put back: Stop it", "put back: Put it back", "done: Check again"}},
		"the check fails and Croft goes back": {[]change.Point{doing(0), doing(1), checking, back("Stop it."), checking}, history.Undone, nil,
			[]string{"done: " + first, "done: " + second, "failed: " + last, "put back: Stop it", "done: Check again"}},
		"nothing happened": {nil, "", change.ErrChanged, []string{"todo: " + first, "todo: " + second, "todo: " + last}},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := newRoom(t)
			r.goes = func(_ context.Context, reach func(change.Point)) (change.Outcome, error) {
				for _, p := range tt.points {
					reach(p)
				}
				return change.Outcome{Result: tt.result, Worse: []engine.Result{{Say: "Shows stopped."}}}, tt.err
			}
			if err := r.Approve(t.Context(), r.ask(t).ID, password, nil); err != nil {
				t.Fatal(err)
			}
			r.Wait()
			job := r.Job()
			if got := states(job); !slices.Equal(got, tt.want) {
				t.Errorf("got %q\nwant %q", got, tt.want)
			}
			if job.Worked != (tt.result == history.Worked) {
				t.Errorf("worked is %t", job.Worked)
			}
			if tt.err != nil && !strings.HasPrefix(job.Say, "Croft didn't change anything.") {
				t.Errorf("Croft says %q", job.Say)
			}
			if tt.err == nil && !slices.Contains(job.More, "This worked before and doesn't now. Shows stopped.") {
				t.Errorf("Croft leaves out what broke: %q", job.More)
			}
		})
	}
}

func TestNothingToDo(t *testing.T) {
	r := newRoom(t)
	for _, of := range []string{"gone", "fixed"} {
		var no api.Refusal
		if _, err := r.Plan(t.Context(), api.Ask{Of: of}); !errors.As(err, &no) {
			t.Errorf("%s: got %v, want a reason to show", of, err)
		}
	}
}
