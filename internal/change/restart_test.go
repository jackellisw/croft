package change_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// restartable is a stack where shows uses the network of films.
func restartable(results ...engine.Result) engine.Report {
	r := report(results...)
	r.Apps = []engine.App{
		{Container: "films", Name: "Films", About: engine.About{Restart: []engine.Step{restart, {Do: engine.Restart, Container: "shows", ID: "2e"}}}},
		{Container: "shows", Name: "Shows", About: engine.About{NoRestart: "Shows isn't running"}},
	}
	return r
}

func TestRestartPlan(t *testing.T) {
	p, err := change.Restart(restartable(), "films")
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == "" || p.Title != "Restart Films." || p.Say != "shows uses the network of Films, so it has to restart too." || !slices.Equal(p.Affects, []string{"films", "shows"}) || len(p.Back) > 0 {
		t.Errorf("got %+v", p)
	}
	for container, want := range map[string]string{"shows": "Shows isn't running", "nothing": "doesn't know"} {
		if p, err := change.Restart(restartable(), container); err == nil || !strings.Contains(err.Error(), want) || p.ID != "" {
			t.Errorf("%s: got %+v, %v", container, p, err)
		}
	}
}

func TestRestart(t *testing.T) {
	works := restartable(ok("films/running"), ok("shows/running"))
	for name, tt := range map[string]struct {
		after  engine.Report
		result history.Result
		say    string
		worse  int
	}{
		"it works":               {works, history.Worked, "Restarted.", 0},
		"it doesn't start again": {restartable(broken("films/running"), ok("shows/running")), history.NotFixed, "Croft restarted it, but something that worked before doesn't now.", 1},
		"the other one broke":    {restartable(ok("films/running"), broken("shows/running")), history.NotFixed, "Croft restarted it, but something that worked before doesn't now.", 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := &stack{looks: []engine.Report{works, tt.after}}
			s.again = func(context.Context) (change.Plan, error) { return change.Restart(works, "films") }
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || out.Say != tt.say || len(out.Worse) != tt.worse || entry.Result != tt.result {
				t.Errorf("got %+v", out)
			}
			if want := []string{"restart films", "restart shows"}; !slices.Equal(s.ran, want) {
				t.Errorf("ran %q, want %q", s.ran, want)
			}
		})
	}
}

// A restart has no way back, so an undo goes to the change before it.
func TestRestartIsNotUndone(t *testing.T) {
	p, err := change.Restart(restartable(), "films")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := change.TakeBack([]history.Entry{written(t, 1, 0, p, history.Worked)}, written(t, 1, 0, p, history.Worked).Started); err == nil || !strings.Contains(err.Error(), "nothing that Croft can undo") {
		t.Errorf("got %v", err)
	}
}
