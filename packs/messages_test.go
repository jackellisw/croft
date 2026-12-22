package packs_test

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// Radarr calls it an error when a film disappears from the site it gets its
// facts from. Nobody waits longer for a film because of that.
func TestMessagesThatStopNothing(t *testing.T) {
	const removed, proxy = "Movie Sintel (tmdbid 45745) was removed from TMDb", "Failed to test proxy"
	tests := []struct {
		name       string
		health     []m
		own, other pack.Status
		note       string
	}{
		{"a removed film", []m{{"source": "RemovedMovieCheck", "type": "error", "message": removed}}, pack.OK, pack.OK, removed},
		{"something that matters too", []m{{"source": "RemovedMovieCheck", "type": "error", "message": removed}, {"source": "ProxyCheck", "type": "error", "message": proxy}}, pack.Broken, pack.OK, removed},
		{"something that Croft doesn't know", []m{{"source": "BrandNewCheck", "type": "error", "message": proxy}}, pack.Broken, pack.OK, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			health, _ := json.Marshal(tt.health)
			for _, r := range check(t, "radarr", arr("Radarr", map[string]string{"/api/v3/health": string(health)})) {
				switch r.ID {
				case "radarr/own-warnings":
					expect(t, r, tt.own, "")
				case "radarr/other-warnings":
					expect(t, r, tt.other, "")
					if tt.note != "" && !slices.Contains(r.Notes, tt.note) {
						t.Errorf("the notes are %q, want %q", r.Notes, tt.note)
					}
				}
			}
		})
	}
}
