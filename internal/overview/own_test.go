package overview_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

// withOwnChain is a stack with an app that finds films itself and mounts them.
func withOwnChain(r engine.Report) engine.Report {
	r.Apps = append(r.Apps, engine.App{Container: "solo", Name: "Solo", Job: pack.OwnChain})
	r.Results = append(
		r.Results,
		engine.Result{ID: "solo/running", Container: "solo", App: "Solo", Status: pack.OK, Say: "Solo is running."},
		engine.Result{ID: "player/plays@solo", Container: "player", App: "Player", Status: pack.OK, Say: "Player can read A Film.", Place: "solo", Played: true},
	)
	return r
}

// A media server can read films from an app that is a chain of its own. That is
// one more way to watch, and it says nothing about the others.
func TestFilmsFromAnOwnChain(t *testing.T) {
	const (
		streamed = "Usenet, streamed, Working: Find, Fetch, Mount, Play"
		disk     = "Usenet, downloaded, Working: Find, Fetch, Play"
		own      = "From a separate app, Working: Play"
		app      = "Separate streaming apps, Working: Run"
	)
	for _, tt := range []struct {
		name           string
		change         func(*engine.Report)
		headline, note string
		chains         []string
	}{
		{
			"working", func(*engine.Report) {},
			"Everything Croft checked is working.", "That includes reading part of a real film from each source.",
			[]string{streamed, disk, own, app},
		},
		{
			"nobody asked to read from it", func(r *engine.Report) {
				set(r, "player/plays@solo", func(res *engine.Result) { res.Status, res.NeedsYes, res.Played = pack.Unknown, true, false })
			},
			"No problems found, but streamed playback isn't tested.", "Streamed films and downloaded films play.",
			[]string{streamed, disk, "From a separate app, Playback not checked: Play (Not checked)", app},
		},
		{
			"it stopped", func(r *engine.Report) {
				fail(r, "solo/running", "Solo stopped.")
				block(r, "player/plays@solo", "solo/running")
			},
			"Solo stopped.", "Streamed films and downloaded films still play.",
			[]string{streamed, disk, "From a separate app, Playback not checked: Play (Waiting)", "Separate streaming apps, Broken: Run (Broken)"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := withOwnChain(stack())
			tt.change(&r)
			o := overview.Build(r, stopped)
			if got := strings.Join(o.Headline, " "); got != tt.headline || o.Note != tt.note {
				t.Errorf("Croft says %q and %q, want %q and %q", got, o.Note, tt.headline, tt.note)
			}
			if got := chains(o); !slices.Equal(got, tt.chains) {
				t.Errorf("chains\n%q, want\n%q", got, tt.chains)
			}
		})
	}
}

// Without another way to watch, there is no line about films on disk that nobody has.
func TestOnlyAnOwnChain(t *testing.T) {
	r := withOwnChain(engine.Report{
		Apps:    []engine.App{{Container: "player", Name: "Player", Job: pack.MediaServer}},
		Results: []engine.Result{{ID: "player/plays", Container: "player", App: "Player", Status: pack.Skipped, Say: "Player has no films on disk.", Place: engine.Disk}},
	})
	if got := chains(overview.Build(r, stopped)); !slices.Equal(got, []string{"From a separate app, Working: Play", "Separate streaming apps, Working: Run"}) {
		t.Errorf("chains %q", got)
	}
	// An app that finds films for the disk still has to be somewhere.
	r.Apps = append(r.Apps, engine.App{Container: "finder", Name: "Finder", Job: pack.SeriesManager})
	r.Results = append(r.Results, engine.Result{ID: "finder/running", Container: "finder", App: "Finder", Status: pack.Unknown, Say: "Croft can't tell."})
	if got := chains(overview.Build(r, stopped)); len(got) != 3 || !strings.HasPrefix(got[1], "On disk, Not fully checked: Find (Not checked)") {
		t.Errorf("chains %q", got)
	}
}
