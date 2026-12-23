package desk_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// What a person types to approve a plan is right before Croft looks at the
// password, and it is nowhere once the plan has ended.
func TestTypedWithTheYes(t *testing.T) {
	const code = "a-private-code"
	r := newRoom(t)
	film := engine.Step{Do: engine.TryFilm, Container: "films", Film: &engine.FilmTest{App: "Films"}}
	wipe := engine.Step{Do: engine.Wipe, Container: "films", Image: "films:1", To: engine.Folder{Path: "/srv/films", Exact: true}}
	r.Make = func(context.Context, api.Ask) (desk.Work, error) {
		return desk.Work{
			Plan: change.Build(change.Plan{Title: "Try it.", Steps: []engine.Step{film, start, wipe}, Back: []engine.Return{{Step: start, From: 1}}}), Wants: []api.Want{{ID: "code", Name: "Code", Secret: true}},
			Answers: func(typed map[string]string) (map[string]string, error) {
				if typed["code"] != code {
					return nil, errors.New("that isn't a code")
				}
				return map[string]string{"films": typed["code"]}, nil
			},
		}, nil
	}
	var handed map[string]string
	r.Apply = func(_ context.Context, _ string, work desk.Work, _ *approval.Approval, _ func(change.Point)) (change.Outcome, error) {
		handed = work.Typed
		if handed["films"] != code {
			t.Errorf("Croft got %q", handed)
		}
		return change.Outcome{Result: history.Worked}, nil
	}
	p, err := r.Plan(t.Context(), api.Ask{Kind: api.KindTry, Of: "films"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Wants) != 1 || p.Steps[0].Effect != "Changes nothing" || p.Steps[2].Effect != "Can't be undone" {
		t.Errorf("the plan is %+v", p)
	}
	for _, typed := range []map[string]string{nil, {"code": "wrong"}} {
		if err := r.Approve(t.Context(), p.ID, password, typed); err == nil || !strings.Contains(err.Error(), "isn't a code") || r.Job() != nil {
			t.Errorf("with %q: %v", typed, err)
		}
	}
	if err := r.Approve(t.Context(), p.ID, "a guess", map[string]string{"code": code}); !errors.Is(err, api.ErrWrongPassword) || r.Job() != nil {
		t.Errorf("with a wrong password: %v", err)
	}
	if err := r.Approve(t.Context(), p.ID, password, map[string]string{"code": code}); err != nil {
		t.Fatal(err)
	}
	r.Wait()
	if job := r.Job(); !job.Worked || job.CanUndo || len(handed) != 0 {
		t.Errorf("Croft still has %q, and the job is %+v", handed, job)
	}
}

// A code that works for minutes is no question for a setup with many pages.
func TestOffersNoCode(t *testing.T) {
	image := &pack.Run{Image: "example.org/films", Takes: &pack.Takes{Name: "A code", Format: pack.Code}}
	apps, _ := desk.Offers([]pack.Pack{{ID: "films", Name: "Films", Run: image}}, nil, nil)
	if len(apps) != 1 || apps[0].Takes != nil {
		t.Errorf("got %+v", apps)
	}
}
