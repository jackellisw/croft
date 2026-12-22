package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestTraceArguments(t *testing.T) {
	for want, args := range map[string][]string{
		usage:                        {"trace"},
		"give the title of one film": {"trace", "..."},
		"can't find Docker":          {"trace", "A", "Film"},
	} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 || out.Len() > 0 || !strings.Contains(errOut.String(), want) {
			t.Errorf("run(%q) = %d, %q, %q; want 2 and %q", args, code, out.String(), errOut.String(), want)
		}
	}
}

func TestDescribeJourney(t *testing.T) {
	got := describeJourney(engine.Journey{
		Film: "A 100%d Film (1999)", Status: engine.Stopped, Say: "The mount died, so Player can't open A 100%d Film (1999).", Cause: &engine.Result{},
		Steps: []engine.Result{
			{App: "Keeper", Status: pack.OK, Say: "Keeper saved it."},
			{App: "Player", Status: engine.Blocked, Say: "Croft can't check this yet.", Evidence: []string{"The mount is dead."}},
		},
	})
	want := `The mount died, so Player can't open A 100%d Film (1999).

  Keeper     Keeper saved it.
  Player     Croft can't check this yet. (not checked)
               The mount is dead.

To see more about that problem and how to fix it, run: croft check

Croft didn't play anything. To test whether films play, run: croft check --read-media
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got, want := describeJourney(engine.Journey{Say: "Which one?", Choices: []string{"A (1999)", "B (2001)"}}), "Which one?\n  A (1999)\n  B (2001)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
