package desk_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

var (
	signIn = engine.Step{Do: engine.ClaimApp, Container: "player", Claim: &engine.Claim{App: "Player", Post: "/claim"}}
	tell   = engine.Step{Do: engine.Add, Container: "finder", Entry: &engine.Entry{App: "Finder", What: "connection Player", KeyOf: "player", Post: "/tell"}}
)

// ownerRoom sets up a stack that ends with a sign-in. part is what Croft would do
// after that.
func ownerRoom(t *testing.T, part *change.Plan) (r *room, typed *map[string]string) {
	t.Helper()
	r, typed = newRoom(t), new(map[string]string)
	r.Make = func(_ context.Context, ask api.Ask) (desk.Work, error) {
		if ask.Kind == api.KindSetup {
			return desk.Work{Plan: change.Build(change.Plan{Title: "Build a new stack.", Steps: []engine.Step{start, signIn, tell}}), Finish: []string{"Open Finder."}, GoOn: "croft setup"}, nil
		}
		return desk.Work{Plan: *part, Title: part.Title, Answers: func(given map[string]string) (map[string]string, error) {
			if given["visit"] == "" {
				return nil, engine.Refusal("sign in first")
			}
			*typed = map[string]string{engine.OwnerCode: "a-code"}
			return *typed, nil
		}}, nil
	}
	r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
		if len(r.ran) == 1 {
			return change.Outcome{Result: history.Unfinished, Say: "Your apps are running.", Rest: []engine.Step{signIn, tell}}, nil
		}
		return change.Outcome{Result: history.Worked, Say: "Done."}, nil
	}
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindSetup})
	if err != nil {
		t.Fatal(err)
	}
	if p.Steps[2].Effect != "Can't be undone" || p.Granted {
		t.Errorf("the plan is %+v", p)
	}
	if err := r.Approve(t.Context(), p.ID, "", nil); err == nil {
		t.Fatal("a setup needs no password")
	}
	if err := r.Approve(t.Context(), p.ID, password, nil); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if job := r.Job(); !job.Unfinished || len(job.Finish) != 2 || !strings.HasPrefix(job.Finish[0], "Sign in to Player on Croft's page") {
		t.Errorf("Croft waits with %+v", job)
	}
	return r, typed
}

func finishing(steps ...engine.Step) *change.Plan {
	p := change.Build(change.Plan{Title: "Finish the setup.", Steps: steps})
	return &p
}

func (r *room) owner(t *testing.T) api.Plan {
	t.Helper()
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindOwner})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

var signed = map[string]string{"visit": "one"}

// The person approved the last steps together with the setup.
func TestSignInNeedsNoPassword(t *testing.T) {
	r, typed := ownerRoom(t, finishing(signIn, tell))
	p := r.owner(t)
	if !p.Granted {
		t.Fatalf("the plan needs a password: %+v", p)
	}
	if err := r.Approve(t.Context(), p.ID, "", nil); err == nil || !strings.Contains(err.Error(), "Sign in first") {
		t.Errorf("without a sign-in: %v", err)
	}
	if err := r.Approve(t.Context(), p.ID, "", signed); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if job := r.Job(); !job.Worked || job.Kind != "owner" || len(*typed) != 0 || !slices.Equal(job.Finish, []string{"Open Finder."}) {
		t.Errorf("got %+v, and Croft still has %v", job, *typed)
	}
	// What didn't work can be done again, but one page can't do it twice.
	if err := r.Approve(t.Context(), p.ID, "", signed); err == nil {
		t.Error("the same plan ran twice")
	}
	if !r.owner(t).Granted {
		t.Error("the second try needs a password")
	}
}

func TestOtherStepsNeedThePassword(t *testing.T) {
	other := tell
	entry := *tell.Entry
	entry.Post = "/tell/somebody/else"
	other.Entry = &entry
	for name, part := range map[string]*change.Plan{"a step more": finishing(signIn, tell, unmount), "a changed step": finishing(signIn, other)} {
		t.Run(name, func(t *testing.T) {
			r, _ := ownerRoom(t, part)
			p := r.owner(t)
			if p.Granted {
				t.Error("Croft would do what nobody approved")
			}
			if err := r.Approve(t.Context(), p.ID, "", signed); !errors.Is(err, api.ErrWrongPassword) || len(r.ran) != 1 {
				t.Errorf("without a password: %v, and Croft ran %q", err, r.ran)
			}
			if err := r.Approve(t.Context(), p.ID, password, signed); err != nil {
				t.Fatal(err)
			}
			r.Wait()
			if len(r.ran) != 2 {
				t.Errorf("Croft ran %q", r.ran)
			}
		})
	}
}

// A yes is only in memory, and only for the plan that finishes the setup.
func TestAYesDoesNotLast(t *testing.T) {
	part := finishing(signIn, tell)
	r, _ := ownerRoom(t, part)
	if p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindFix, Of: "player"}); err != nil || p.Granted {
		t.Errorf("another kind of plan: %+v, %v", p, err)
	} else if err := r.Approve(t.Context(), p.ID, "", signed); err == nil {
		t.Error("it needs no password")
	}
	fresh := newRoom(t)
	fresh.Make = r.Make
	if fresh.owner(t).Granted {
		t.Error("Croft remembers the yes after a restart")
	}
	if err := r.SetPassword(t.Context(), password, "another good one"); err != nil {
		t.Fatal(err)
	}
	if r.owner(t).Granted {
		t.Error("the yes outlives the password")
	}
	if !slices.Equal(r.ran, r.ran[:1]) {
		t.Errorf("Croft ran %q", r.ran)
	}
}
