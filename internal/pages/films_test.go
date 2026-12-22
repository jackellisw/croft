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
			api.Warning, []string{"Requested warning Said.", "Found unknown Waiting", "In Player unknown Waiting"},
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
		{"it can be two films", engine.Journey{Status: pack.Unknown, Choices: []string{"A Film (1999)", "A Film (2009)"}}, api.Unknown, nil},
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
			if tt.found.Cause != nil && got.Problem != tt.found.Cause.ID || !slices.Equal(got.Choices, tt.found.Choices) {
				t.Errorf("got %+v", got)
			}
			if got.Choices == nil || got.Stops == nil {
				t.Error("the page needs a list, even an empty one")
			}
		})
	}
}
