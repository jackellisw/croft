package packs_test

import (
	"slices"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

// An app can refuse another one that isn't ready for it. So the order of a whole
// setup matters, also between apps that have their own tests.
func TestWhatOneAppNeedsFromAnother(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, apps, in, first, then, what string }{
		{"Lidarr's call to Plex needs a library of music there", "plex, prowlarr, sabnzbd, lidarr", "croft-plex", "your library of music", "croft-lidarr", "Plex"},
		{"Cleanuparr gets the key that Chaptarr has after its login", "jellyfin, prowlarr, sabnzbd, chaptarr, cleanuparr", "croft-chaptarr", "your login", "croft-cleanuparr", "Chaptarr"},
		{"Prowlarr gets that key too", "jellyfin, prowlarr, sabnzbd, chaptarr", "croft-chaptarr", "your login", "croft-prowlarr", "Chaptarr"},
		{"Cleanuparr gets Whisparr", "jellyfin, prowlarr, sabnzbd, whisparr, cleanuparr", "croft-cleanuparr", "your login", "croft-cleanuparr", "Whisparr"},
	} {
		s := emptyFresh()
		s.look = s.world.config(t)
		_, work := s.work(t, tt.apps, firstTyped(), nil)
		at := func(container, what string) int {
			return slices.IndexFunc(work.Steps, func(step engine.Step) bool {
				return step.Entry != nil && step.Container == container && step.Entry.What == what
			})
		}
		if first, then := at(tt.in, tt.first), at(tt.then, tt.what); first < 0 || then <= first {
			t.Errorf("%s: that is step %d, and the other one step %d", tt.name, first, then)
			for i, step := range work.Steps {
				if step.Entry != nil {
					t.Logf("%d %s %q %s", i, step.Container, step.Entry.What, step.Say())
				}
			}
		}
	}
}
