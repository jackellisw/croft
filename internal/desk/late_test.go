package desk_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

const token = "a-private-token"

const goOn = "To let Croft do the rest, run: croft setup /srv/media/croft.yaml"

// slowPlan starts an app, waits for it, and makes a folder in its mount.
func slowPlan() change.Plan {
	return change.Build(change.Plan{
		Title: "Build a new stack.", Back: []engine.Return{{Step: engine.Step{Do: engine.ComposeDown}, From: 1}},
		Steps: []engine.Step{start,
			{Do: engine.WaitFor, Container: "fountain", Wait: &engine.Wait{App: "Fountain", Until: "load its library", Call: "/ready"}},
			{Do: engine.MakeInMount, Container: "keeper", InMount: &engine.MountFolder{App: "Fountain", In: "/srv/media", Path: "fountain/films"}},
		},
	})
}

// slowRoom sets up a stack that waits until its context ends, or until loaded is closed.
func slowRoom(t *testing.T) (r *room, typed map[string]string, loaded chan struct{}) {
	t.Helper()
	r, typed, loaded = newRoom(t), map[string]string{"account.token": token}, make(chan struct{})
	usual := r.Make
	r.Make = func(ctx context.Context, ask api.Ask) (desk.Work, error) {
		if ask.Kind != api.KindSetup {
			return usual(ctx, ask)
		}
		handed := map[string]string{"account.token": token}
		return desk.Work{Plan: slowPlan(), Typed: handed, Forget: func() { clear(typed) }, Finish: []string{"Make an account."}, GoOn: "croft setup /srv/media/croft.yaml"}, nil
	}
	r.goes = func(ctx context.Context, reach func(change.Point)) (change.Outcome, error) {
		plan := slowPlan()
		reach(change.Point{Stage: change.Doing, Step: 0})
		reach(change.Point{Stage: change.Checking, Soon: true})
		reach(change.Point{Stage: change.Waiting, Step: 1})
		select {
		case <-ctx.Done():
			return change.Outcome{Result: history.Unfinished, Say: "Your apps are running. " + context.Cause(ctx).Error(), Rest: plan.Steps[1:]}, nil
		case <-loaded:
		}
		reach(change.Point{Stage: change.Doing, Step: 2})
		reach(change.Point{Stage: change.Checking})
		return change.Outcome{Result: history.Worked, Say: "Your apps are running."}, nil
	}
	return r, typed, loaded
}

func (r *room) setUp(t *testing.T) {
	t.Helper()
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindSetup})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTheJobWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _, loaded := slowRoom(t)
		r.setUp(t)
		synctest.Wait()
		job := r.Job()
		want := []string{
			"done: Start container films", "done: Check that the apps run", "now: Wait for Fountain to load its library. This can take over an hour",
			"todo: Make the folder /srv/media/fountain/films in the mount of Fountain. This uses a throwaway container that can see only /srv/media", "todo: Check that everything works",
		}
		if !job.Running || !job.Waiting || job.Worked || job.Unfinished || !slices.Equal(states(job), want) {
			t.Errorf("while Croft waits, the job is %+v", job)
		}
		if !job.Steps[2].Waits || job.Steps[3].Waits || !slices.Equal(job.Finish, []string{"Make an account."}) {
			t.Errorf("got %+v, and %q to do", job.Steps, job.Finish)
		}
		close(loaded)
		r.Wait()
		job = r.Job()
		if job.Running || job.Waiting || !job.Worked || job.Unfinished || !job.CanUndo || slices.ContainsFunc(job.Steps, func(s api.Step) bool { return s.State != api.Done }) {
			t.Errorf("at the end, the job is %+v", job)
		}
		if !slices.Equal(job.Finish, []string{"Make an account."}) {
			t.Errorf("left to do: %q", job.Finish)
		}
	})
}

// The wait must not stop a person from using Croft.
func TestAnotherPlanEndsTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, _, _ := slowRoom(t)
		r.setUp(t)
		synctest.Wait()
		waited := r.goes
		during := false
		r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
			during = true
			return change.Outcome{Result: history.Worked, Say: "Fixed."}, nil
		}
		p := r.ask(t)
		if err := r.Approve(t.Context(), p.ID, "a guess", nil); err == nil || !r.Job().Waiting {
			t.Error("a wrong password ends the wait")
		}
		if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
			t.Fatal(err)
		}
		r.Wait()
		job := r.Job()
		if !during || job.Plan != p.ID || !job.Worked || !slices.Equal(job.More, []string{"The setup isn't finished. " + goOn}) {
			t.Errorf("after the other plan, the job is %+v", job)
		}

		// An undo takes the whole stack away, so nothing is left of the setup.
		r.goes = waited
		r.setUp(t)
		synctest.Wait()
		usual := r.Make
		r.Make = func(ctx context.Context, ask api.Ask) (desk.Work, error) {
			if ask.Kind == api.KindUndo {
				return desk.Work{Plan: change.Build(change.Plan{Title: "Take it back.", Undoes: 1, Steps: []engine.Step{start}})}, nil
			}
			return usual(ctx, ask)
		}
		undo, err := r.Plan(t.Context(), api.Ask{Kind: api.KindUndo})
		if err != nil {
			t.Fatal(err)
		}
		r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
			return change.Outcome{Result: history.Worked}, nil
		}
		if err := r.Approve(t.Context(), undo.ID, password, nil); err != nil {
			t.Fatal(err)
		}
		r.Wait()
		if job := r.Job(); job.Kind != api.KindUndo || !job.Worked || len(job.More) != 0 {
			t.Errorf("after the undo, the job is %+v", job)
		}
	})
}

// Nothing in an unfinished setup may look done, or be lost.
func TestUnfinished(t *testing.T) {
	for name, broke := range map[string]bool{"it stopped waiting": false, "a step failed": true} {
		t.Run(name, func(t *testing.T) {
			r, _, _ := slowRoom(t)
			r.goes = func(_ context.Context, reach func(change.Point)) (change.Outcome, error) {
				reach(change.Point{Stage: change.Doing, Step: 0})
				reach(change.Point{Stage: change.Checking, Soon: true})
				reach(change.Point{Stage: change.Waiting, Step: 1})
				rest := slowPlan().Steps[1:]
				if broke {
					reach(change.Point{Stage: change.Doing, Step: 2})
					rest = rest[1:]
				}
				return change.Outcome{Result: history.Unfinished, Say: "Your apps are running. The rest isn't done.", Rest: rest, Broke: broke}, nil
			}
			r.setUp(t)
			r.Wait()
			job := r.Job()
			got := ""
			for _, s := range job.Steps {
				got += string(s.State) + " "
			}
			want, left := "done done todo todo todo ", "Wait for Fountain to load its library. Then make this folder on this machine: /srv/media/fountain/films."
			if broke {
				want, left = "done done done failed todo ", "Make this folder on this machine: /srv/media/fountain/films."
			}
			if got != want || job.Worked || !job.Unfinished || job.Running || job.Waiting || !job.CanUndo {
				t.Errorf("the steps are %q, and the job is %+v", got, job)
			}
			if !slices.Equal(job.Finish, []string{goOn, left, "Make an account."}) {
				t.Errorf("left to do: %q", job.Finish)
			}
		})
	}
}

// The wait can take hours. Nothing needs a password for that long.
func TestTheWaitForgets(t *testing.T) {
	r, typed, _ := slowRoom(t)
	var work desk.Work
	r.Apply = func(_ context.Context, _ string, w desk.Work, _ *approval.Approval, reach func(change.Point)) (change.Outcome, error) {
		if work = w; w.Typed["account.token"] != token {
			t.Error("the steps before the wait don't get the token")
		}
		w.Drop()
		reach(change.Point{Stage: change.Waiting, Step: 1})
		return change.Outcome{Result: history.Unfinished}, nil
	}
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindSetup})
	if err != nil {
		t.Fatal(err)
	}
	// Somebody made this one, and didn't approve it.
	others := map[string]change.Plan{}
	usual := r.Make
	for _, kind := range []string{api.KindSetup, api.KindOpen} {
		others[kind] = change.Build(change.Plan{Title: "Another one to " + kind + ".", Steps: []engine.Step{start}})
		r.Make = func(context.Context, api.Ask) (desk.Work, error) { return desk.Work{Plan: others[kind]}, nil }
		if _, err := r.Plan(t.Context(), api.Ask{Kind: kind}); err != nil {
			t.Fatal(err)
		}
	}
	r.Make = usual
	if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if len(work.Typed) != 0 || len(typed) != 0 {
		t.Errorf("Croft still has %v and %v", work.Typed, typed)
	}
	for kind, other := range others {
		if err := r.Approve(t.Context(), other.ID, password, nil); err == nil || !strings.Contains(err.Error(), "too old") {
			t.Errorf("Croft still has another plan to %s, with what was typed for it: %v", kind, err)
		}
	}
}
