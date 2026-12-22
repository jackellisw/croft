package change_test

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

const password = "a good one"

// A stack answers Croft's looks one after the other, and repeats the last.
type stack struct {
	looks []engine.Report
	ran   []string
	fail  error
	// during is called while a step runs.
	during func()
}

func (s *stack) look(context.Context) (engine.Report, error) {
	r := s.looks[0]
	if len(s.looks) > 1 {
		s.looks = s.looks[1:]
	}
	return r, nil
}

func (s *stack) docker(ctx context.Context, args ...string) error {
	if s.during != nil {
		s.during()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.ran = append(s.ran, strings.Join(args, " "))
	return s.fail
}

func report(results ...engine.Result) engine.Report { return engine.Report{Results: results} }

func ok(id string) engine.Result { return engine.Result{ID: id, Status: pack.OK} }

func starting(id string) engine.Result { return engine.Result{ID: id, Status: pack.Unknown} }

func broken(id string, steps ...engine.Step) engine.Result {
	return engine.Result{ID: id, Status: pack.Broken, Say: id + " is broken.", Fix: &engine.Fix{Say: "Fix " + id + ".", Steps: steps}}
}

var (
	restart = engine.Step{Do: engine.Restart, Container: "films", ID: "1f"}
	start   = engine.Step{Do: engine.Start, Container: "shows", ID: "2e"}
)

// apply approves the plan for the first problem, and carries it out.
func (s *stack) apply(t *testing.T, ctx context.Context) (change.Outcome, history.Entry, error) { //nolint:revive // The test comes first.
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "password.json")
	if err := approval.Set(file, "", password); err != nil {
		t.Fatal(err)
	}
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	plan := change.Plans(s.looks[0])[0]
	yes, err := approval.Give(file, password, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := change.Changer{Look: s.look, Docker: s.docker, Log: log, Tell: func(string) {}, Settle: 50 * time.Millisecond, Pause: time.Millisecond}
	out, failed := c.Apply(ctx, plan, yes)
	entries, err := log.Entries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		return out, history.Entry{}, failed
	}
	return out, entries[0], failed
}

func TestApply(t *testing.T) {
	problem := report(broken("films/answers", restart, start), ok("shows/answers"))
	ids := func(results []engine.Result) string {
		var list []string
		for _, r := range results {
			list = append(list, r.ID)
		}
		return strings.Join(list, " ")
	}
	tests := []struct {
		name        string
		after       []engine.Report
		fail        error
		ran         []string
		result      history.Result
		worse, next string
		step        int
	}{
		{name: "it works", after: []engine.Report{report(ok("films/answers"), ok("shows/answers"))},
			ran: []string{"restart films", "start shows"}, result: history.Worked, step: 2},
		{name: "the app needs a moment", after: []engine.Report{problem, report(broken("films/plays")), report(starting("films/answers")), report(ok("films/answers"))},
			ran: []string{"restart films", "start shows"}, result: history.Worked, step: 2},
		{name: "it didn't help", after: []engine.Report{problem},
			ran: []string{"restart films", "start shows"}, result: history.NotFixed, step: 2},
		{name: "it broke something else", after: []engine.Report{report(ok("films/answers"), broken("shows/answers"), broken("films/plays"))},
			ran: []string{"restart films", "start shows"}, result: history.Worked, worse: "shows/answers", next: "films/plays", step: 2},
		{name: "a step fails", fail: errors.New("no such container"),
			ran: []string{"restart films"}, result: history.Failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &stack{looks: slices.Concat([]engine.Report{problem}, tt.after), fail: tt.fail}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || ids(out.Worse) != tt.worse || ids(out.Next) != tt.next {
				t.Errorf("got %+v, want %s, worse %q, next %q", out, tt.result, tt.worse, tt.next)
			}
			if !slices.Equal(s.ran, tt.ran) {
				t.Errorf("ran %q, want %q", s.ran, tt.ran)
			}
			if entry.Result != tt.result || entry.Step != tt.step || entry.Say != out.Say || entry.Finished.IsZero() {
				t.Errorf("wrote down %+v", entry)
			}
		})
	}
}

// Between the plan and the yes, somebody else can change the stack.
func TestApplyRefusesAnOldPlan(t *testing.T) {
	recreated := restart
	recreated.ID = "another"
	for name, now := range map[string]engine.Report{
		"the problem has gone":         report(ok("films/answers")),
		"the container is another one": report(broken("films/answers", recreated)),
		"there is more to do":          report(broken("films/answers", start, restart)),
	} {
		t.Run(name, func(t *testing.T) {
			s := &stack{}
			s.looks = []engine.Report{report(broken("films/answers", restart))}
			plan := change.Plans(s.looks[0])[0]
			file := filepath.Join(t.TempDir(), "password.json")
			if err := approval.Set(file, "", password); err != nil {
				t.Fatal(err)
			}
			yes, err := approval.Give(file, password, plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			s.looks = []engine.Report{now}
			_, err = change.Changer{Look: s.look, Docker: s.docker}.Apply(t.Context(), plan, yes)
			if !errors.Is(err, change.ErrChanged) || s.ran != nil {
				t.Errorf("got %v and ran %q. Want ErrChanged and nothing run", err, s.ran)
			}
		})
	}
}

func TestApplyNeedsAYes(t *testing.T) {
	s := &stack{looks: []engine.Report{report(broken("films/answers", restart))}}
	plan := change.Plans(s.looks[0])[0]
	for _, forged := range []*approval.Approval{nil, {}} {
		if _, err := (change.Changer{Look: s.look, Docker: s.docker}).Apply(t.Context(), plan, forged); err == nil || s.ran != nil {
			t.Errorf("got %v and ran %q without a yes", err, s.ran)
		}
	}
}

// Ctrl+C during a step lets the step finish, and writes down where Croft stopped.
func TestApplyStoppedHalfway(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	s := &stack{looks: []engine.Report{report(broken("films/answers", restart, start))}, during: stop}
	out, entry, err := s.apply(t, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"restart films"}; !slices.Equal(s.ran, want) {
		t.Errorf("ran %q, want %q", s.ran, want)
	}
	if out.Result != history.Failed || entry.Result != history.Failed || entry.Step != 1 {
		t.Errorf("got %+v and wrote down %+v", out, entry)
	}
}

// Looking must stay unable to change anything, so only the command itself may
// use this package. See docs/decisions/0007-one-place-for-changes.md.
func TestLookingCannotChange(t *testing.T) {
	const module = "github.com/jackellisw/croft/"
	for _, looks := range []string{"internal/engine", "internal/docker", "internal/overview", "internal/api", "internal/agent", "internal/mounts", "internal/appkey"} {
		out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", module+looks).Output() //nolint:gosec // The list is above.
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(strings.Fields(string(out)), module+"internal/change") {
			t.Errorf("%s can reach the package that makes changes", looks)
		}
	}
}

// An app that is still starting hasn't been checked, so Croft must not say that it's fixed yet.
func TestApplyWaitsForAnAppToStart(t *testing.T) {
	s := &stack{looks: []engine.Report{report(broken("films/running", start)),
		report(ok("films/running"), starting("films/answers")), report(ok("films/running"), ok("films/answers"), ok("films/plays"))}}
	out, _, err := s.apply(t, t.Context())
	if err != nil || out.Result != history.Worked {
		t.Fatalf("got %+v, %v", out, err)
	}
	if len(s.looks[0].Results) != 3 {
		t.Error("Croft stopped looking while the app was still starting")
	}
}
