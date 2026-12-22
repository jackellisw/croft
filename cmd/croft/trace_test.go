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
		usage:                         {"trace"},
		"[--kind film|tv|music|book]": {"trace", "--kind", "radio", "A", "Film"},
		"give one title, such as":     {"trace", "..."},
		"can't find Docker":           {"trace", "A", "Film"},
	} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 || out.Len() > 0 || !strings.Contains(errOut.String(), want) {
			t.Errorf("run(%q) = %d, %q, %q; want 2 and %q", args, code, out.String(), errOut.String(), want)
		}
	}
}

func TestDescribeJourney(t *testing.T) {
	got := describeJourney(engine.Journey{
		Title: "A 100%d Film (1999)", Status: engine.Stopped, Say: "The mount died, so Player can't open A 100%d Film (1999).", Cause: &engine.Result{},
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

Croft didn't play anything. To test whether your files play, run: croft check --read-media
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got, want := describeJourney(engine.Journey{Say: "Which one?", Choices: []engine.Choice{{Kind: pack.Film, Title: "A (1999)"}, {Kind: pack.TV, Title: "A (2001)"}}}), "Which one?\n  film   A (1999)\n  tv     A (2001)\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDescribeMissingParts(t *testing.T) {
	got := describeJourney(engine.Journey{
		Title: "A Show (1999)", Status: engine.Stopped, Say: "3 of 9 episodes are missing.", Steps: []engine.Result{{App: "Keeper", Status: engine.Stopped, Say: "Keeper is looking."}},
		Parts: &engine.Tally{Word: "episodes", Wanted: 9, Here: 6, Missing: []engine.Part{{Name: "S2 E1 A 100%d Night", Say: "Downloading, 40%"}, {Name: "S1 E9", Say: "Nothing found yet"}}},
	})
	if want := "\nStill missing:\n  S2 E1 A 100%d Night: Downloading, 40%\n  S1 E9: Nothing found yet\n  and 1 more\n"; !strings.Contains(got, want) {
		t.Errorf("got\n%s\nwant it to have\n%s", got, want)
	}
}
