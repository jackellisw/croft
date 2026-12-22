package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

func TestChoose(t *testing.T) {
	fixable := func(id string) engine.Result {
		return engine.Result{ID: id, Status: pack.Broken, Say: "About " + id + ".", Fix: &engine.Fix{Steps: []engine.Step{{Do: engine.Start, Container: "films"}}}}
	}
	byHand := engine.Result{ID: "shows/key", Status: pack.Broken, Say: "The key is wrong.", Fix: &engine.Fix{Say: "Copy the key."}}
	tests := []struct {
		name     string
		problems []engine.Result
		ask      string
		// want is the problem that gets a plan. Without one, say is part of what Croft says.
		want, say string
	}{
		{name: "nothing is wrong", say: "nothing to fix"},
		{name: "one problem", problems: []engine.Result{fixable("a"), byHand}, want: "a"},
		{name: "two problems", problems: []engine.Result{fixable("a"), fixable("b")}, say: "croft fix b"},
		{name: "one of two", problems: []engine.Result{fixable("a"), fixable("b")}, ask: "b", want: "b"},
		{name: "one that a person must fix", problems: []engine.Result{fixable("a"), byHand}, ask: "shows/key", say: "Copy the key."},
		{name: "only one that a person must fix", problems: []engine.Result{byHand}, say: "Croft can't fix this by itself."},
		{name: "a name that isn't there", problems: []engine.Result{fixable("a")}, ask: "c", say: `no problem called "c"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan, say, ok := choose(engine.Report{Results: tt.problems}, tt.ask)
			if ok != (tt.want != "") || plan.Problem != tt.want || !strings.Contains(say, tt.say) {
				t.Errorf("got plan %q and said %q. Want plan %q, or %q", plan.Problem, say, tt.want, tt.say)
			}
		})
	}
}

func TestDescribePlan(t *testing.T) {
	plan, ok := change.For(engine.Result{ID: "films/running", Say: "Films stopped.", Fix: &engine.Fix{Steps: []engine.Step{{Do: engine.Start, Container: "films"}}}})
	if !ok {
		t.Fatal("no plan")
	}
	const want = `Films stopped.

Croft will do this:

1. Start container films.
   docker start films

There is nothing to undo. This changes no files and no settings.

`
	if got := describePlan(plan); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestDescribeHistory(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	at := time.Date(2026, 12, 22, 3, 4, 0, 0, time.UTC)
	got := describeHistory([]history.Entry{
		{Title: "Shows stopped.", Started: at, Result: history.Running, Step: 1},
		{Title: "Films stopped.", Started: at, Result: history.Worked, Say: "Fixed."},
	})
	const want = `22 December 2026, 03:04  Shows stopped.
  Croft was cut off after step 1. To see how things are now, run: croft check. If it was an update, croft undo puts it back.
22 December 2026, 03:04  Films stopped.
  Fixed.
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// An agent runs commands without a terminal, so it can't get past the question.
func TestOnlyATerminalCanApprove(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	typed := filepath.Join(t.TempDir(), "typed")
	if err := os.WriteFile(typed, []byte("a good one\na good one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(typed) //nolint:gosec // The test made it.
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	var out, errOut bytes.Buffer
	if code := setPassword(nil, in, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "in a terminal") {
		t.Errorf("set a password without a terminal: %d %s", code, errOut.String())
	}
	if _, err := askYes(in, &out, "plan"); err == nil || !strings.Contains(err.Error(), "in a terminal") {
		t.Errorf("approved without a terminal: %v", err)
	}
}
