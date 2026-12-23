package pages

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestJourney(t *testing.T) {
	apps := []engine.App{
		{Container: "asks", Pack: "desk", Name: "Desk", Job: pack.RequestManager},
		{Container: "keeps", Pack: "keeper", Name: "Keeper", Job: pack.FilmManager},
		{Container: "fetches", Pack: "getter", Name: "Getter", Job: pack.DownloadClient},
		{Container: "plays", Pack: "player", Name: "Player", Job: pack.MediaServer},
	}
	step := func(id string, status pack.Status) engine.Result {
		container, _, _ := strings.Cut(id, "/")
		return engine.Result{ID: id, Container: container, Status: status, Say: "Said."}
	}
	asked, kept, saved := step("asks/film", pack.OK), step("keeps/film", pack.OK), step("keeps/film-file", pack.OK)
	tests := []struct {
		name   string
		found  engine.Journey
		health api.Health
		stops  []string
	}{
		{
			"it plays", engine.Journey{Status: pack.OK, Steps: []engine.Result{asked, kept, saved, step("plays/film", pack.OK), step("plays/film-file", pack.OK)}},
			api.OK, []string{"Requested ok Said.", "Found ok Said.", "In the library ok Said.", "In Player ok Said."},
		},
		{
			"nobody asked for it, and it plays", engine.Journey{Status: pack.OK, Steps: []engine.Result{step("asks/film", engine.Stopped), kept, saved, step("plays/film", pack.OK), step("plays/film-file", pack.OK)}},
			api.OK, []string{"Requested unknown Said.", "Found ok Said.", "In the library ok Said.", "In Player ok Said."},
		},
		{
			"it waits for a yes", engine.Journey{Status: engine.Stopped, Stuck: "asks/film", Steps: []engine.Result{step("asks/film", engine.Stopped), step("keeps/film", engine.Stopped), step("plays/film", engine.Stopped)}},
			api.Warning, []string{"Requested warning Said.", "Found unknown Waiting", "In the library unknown Waiting", "In Player unknown Waiting"},
		},
		{
			"a problem stops the download", engine.Journey{Status: engine.Stopped, Stuck: "keeps/film", Cause: &engine.Result{ID: "keeps/indexers"}, Steps: []engine.Result{asked, step("keeps/film", engine.Stopped), step("plays/film", engine.Stopped)}},
			api.Broken, []string{"Requested ok Said.", "Found broken Said.", "In the library unknown Waiting", "In Player unknown Waiting"},
		},
		{
			"its file is gone", engine.Journey{Status: engine.Stopped, Stuck: "keeps/film-file", Steps: []engine.Result{asked, kept, step("keeps/film-file", engine.Stopped), step("plays/film", engine.Stopped)}},
			api.Broken, []string{"Requested ok Said.", "Found ok Said.", "In the library broken Said.", "In Player unknown Waiting"},
		},
		{
			"the mount is dead", engine.Journey{Status: engine.Stopped, Stuck: "plays/film-file", Cause: &engine.Result{ID: "source/mount"}, Steps: []engine.Result{asked, kept, saved, step("plays/film", pack.OK), step("plays/film-file", engine.Blocked)}},
			api.Broken, []string{"Requested ok Said.", "Found ok Said.", "In the library ok Said.", "In Player broken Said."},
		},
		{
			"an app needs a key", engine.Journey{Status: pack.Unknown, Stuck: "plays/film", Steps: []engine.Result{asked, kept, saved, step("plays/film", pack.Unknown)}},
			api.Unknown, []string{"Requested ok Said.", "Found ok Said.", "In the library ok Said.", "In Player unknown Said."},
		},
		{
			"no app has it", engine.Journey{Status: engine.Stopped, Steps: []engine.Result{step("asks/film", engine.Stopped), step("keeps/film", engine.Stopped)}},
			api.Warning, []string{"Requested unknown Said.", "Found unknown Said."},
		},
		{
			"it is on its way", engine.Journey{Status: engine.Stopped, State: pack.Waiting, Stuck: "keeps/film", Download: &engine.Download{Container: "fetches", Say: "Downloading, 40%"}, Steps: []engine.Result{asked, step("keeps/film", engine.Stopped), step("plays/film", engine.Stopped)}},
			api.Unknown, []string{"Requested ok Said.", "Found ok Found a download", "Fetched unknown Downloading, 40%", "In the library unknown Waiting", "In Player unknown Waiting"},
		},
		{
			"its download failed", engine.Journey{Status: engine.Stopped, State: pack.Failed, Stuck: "keeps/film", Search: "keeps/7", Download: &engine.Download{Say: "Download failed"}, Steps: []engine.Result{step("keeps/film", engine.Stopped)}},
			api.Broken, []string{"Found ok Found a download", "Fetched broken Download failed", "In the library unknown Waiting"},
		},
		{
			"some episodes are missing, and the player has the others", engine.Journey{Status: engine.Stopped, Stuck: "keeps/tv", Parts: &engine.Tally{Word: "episodes", Wanted: 6, Here: 4, Missing: []engine.Part{{Name: "S1 E6"}}}, Steps: []engine.Result{step("keeps/tv", engine.Stopped), step("plays/tv", pack.OK)}},
			api.Warning, []string{"Found warning 4 of 6 episodes", "In the library unknown Waiting", "In Player unknown Waiting"},
		},
		{
			"a series is complete", engine.Journey{Status: pack.OK, Parts: &engine.Tally{Word: "episodes", Wanted: 6, Here: 6}, Steps: []engine.Result{step("keeps/tv", pack.OK), step("plays/tv", pack.OK)}},
			api.OK, []string{"Found ok Said.", "In the library ok Said.", "In Player ok Said."},
		},
		{"it can be two films", engine.Journey{Status: pack.Unknown, Choices: []engine.Choice{{Title: "A Film (1999)"}, {Title: "A Film (2009)"}}}, api.Unknown, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.found.Apps = apps
			got := journeyOf(tt.found)
			var stops []string
			for _, s := range got.Stops {
				stops = append(stops, fmt.Sprintf("%s %s %s", s.Name, s.Health, s.Say))
			}
			if got.Health != tt.health || !slices.Equal(stops, tt.stops) {
				t.Errorf("got %s and %q, want %s and %q", got.Health, stops, tt.health, tt.stops)
			}
			if tt.found.Cause != nil && got.Problem != tt.found.Cause.ID || len(got.Choices) != len(tt.found.Choices) {
				t.Errorf("got %+v", got)
			}
			if tt.found.Parts != nil && (got.MissingTotal != tt.found.Parts.Wanted-tt.found.Parts.Here || len(got.Missing) != len(tt.found.Parts.Missing)) {
				t.Errorf("got %d missing, and %+v", got.MissingTotal, got.Missing)
			}
			if got.Search != tt.found.Search {
				t.Errorf("the page can search for %q, want %q", got.Search, tt.found.Search)
			}
			if got.Choices == nil || got.Stops == nil || got.Missing == nil {
				t.Error("the page needs a list, even an empty one")
			}
		})
	}
}

// What Croft doesn't know must never look like OK.
func TestRequestsOf(t *testing.T) {
	got := requestsOf(engine.List{Kinds: []pack.Kind{pack.TV}, Why: []string{"One is down.", "So is another."}, Items: []engine.Listed{
		{Title: "Here", State: engine.Arrived, Say: "In Player", Stops: []engine.Point{{At: engine.Found, State: engine.Arrived}, {At: engine.Shown, State: engine.Arrived, App: "Player"}}},
		{Title: "Not sure", State: engine.Unsure}, {Title: "Loading", State: pack.Waiting, Waiting: true}, {Title: "Stuck", State: pack.Stuck, Waiting: true},
		{Title: "Asked", State: pack.Approval, Waiting: true, Stops: []engine.Point{{At: engine.Asked, State: pack.Approval}, {At: engine.Found}, {At: engine.Saved}}}, {Title: "Failed", State: pack.Failed, Waiting: true},
	}, Unnamed: []engine.Unnamed{{Kind: pack.Film, Count: 2, State: pack.Approval, Say: "Waits for your yes", App: engine.App{Container: "asks"}}}})
	var lines []string
	for _, one := range got.Items {
		lines = append(lines, fmt.Sprintf("%s %s %v", one.Title, one.Health, one.Waiting))
		for _, mark := range one.Stops {
			lines = append(lines, fmt.Sprintf("- %s %s", mark.Name, mark.Health))
		}
	}
	want := []string{
		"Here ok false", "- Found ok", "- In Player ok", "Not sure unknown false", "Loading unknown true", "Stuck warning true",
		"Asked warning true", "- Requested warning", "- Found unknown", "- In the library unknown", "Failed broken true",
	}
	if !slices.Equal(lines, want) || got.Why != "One is down. So is another." || len(got.Unnamed) != 1 || got.Unnamed[0].App != "asks" || got.Unnamed[0].Health != api.Warning {
		t.Errorf("got %q and %+v, want %q", lines, got, want)
	}
	if empty := requestsOf(engine.List{}); empty.Kinds == nil || empty.Items == nil || empty.Unnamed == nil {
		t.Error("the page needs a list, even an empty one")
	}
}
