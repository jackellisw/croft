package packs_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// plexWithQuality is a new stack with Plex, whose person picked a quality too.
func plexWithQuality(t *testing.T, n int, quality string) (*plexStack, *sharer) {
	t.Helper()
	s := newPlexStack(t, n)
	profilarr := sharerIn(t, n, s.freshStack)
	s.apps, s.quality, s.login = plexApps+", profilarr", quality, firstTyped
	return s, profilarr
}

func (s *plexStack) seerrPicks(t *testing.T, profile string) {
	t.Helper()
	for _, id := range []string{"radarr", "sonarr"} {
		if len(s.managers[id]) != 1 || s.managers[id][0]["activeProfileName"] != profile {
			t.Errorf("Seerr has %v, and should use %s", s.managers[id], profile)
		}
	}
}

// The login that the person types is for Profilarr. Nothing there waits for Plex.
func TestPlexWithAQuality(t *testing.T) {
	t.Parallel()
	for i, tt := range []struct{ quality, profile string }{{"best", "2160p Remux"}, {"small", "1080p Balanced"}} {
		t.Run(tt.quality, func(t *testing.T) {
			t.Parallel()
			s, profilarr := plexWithQuality(t, 231+i, tt.quality)
			s.build(t)
			claim := slices.IndexFunc(s.whole.Steps, func(step engine.Step) bool { return step.Claim != nil })
			for at, step := range s.whole.Steps {
				if at > claim && (step.Container == "croft-profilarr" || step.Do == engine.ShareQuality) {
					t.Errorf("this waits for the sign-in: %s", step.Say())
				}
			}
			if profilarr.owner != ownerName || profilarr.delays || len(profilarr.apps) != 2 || len(profilarr.sessions) != 0 {
				t.Fatalf("before the sign-in, Profilarr belongs to %q, has %d apps, and %d sessions are open", profilarr.owner, len(profilarr.apps), len(profilarr.sessions))
			}
			for _, id := range []string{"radarr", "sonarr"} {
				if !slices.Contains(s.profiles[id], tt.profile) || s.delay[id] != 0 || len(s.managers[id]) != 0 {
					t.Errorf("before the sign-in, %s has the profiles %v and waits %d minutes, and Seerr has %v", id, s.profiles[id], s.delay[id], s.managers[id])
				}
			}

			if out := s.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked || len(out.Left) != 0 {
				t.Fatalf("got %+v", out)
			}
			s.ready(t)
			s.seerrPicks(t, tt.profile)
			for _, call := range s.calls {
				if strings.HasPrefix(call, "profilarr ") {
					t.Errorf("after the sign-in, Croft still did %s", call)
				}
			}
			if out := s.signIn(t, map[string]string{}); out.Result != history.Worked || len(out.Left) != 0 {
				t.Fatalf("the second time: %+v", out)
			}
		})
	}
}

// Without the profile, Seerr takes the one that Radarr and Sonarr have from the start.
func TestPlexWithoutTheQuality(t *testing.T) {
	t.Parallel()
	t.Run("nobody picked one", func(t *testing.T) {
		t.Parallel()
		s := newPlexStack(t, 233)
		s.build(t)
		if out := s.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked {
			t.Fatalf("got %+v", out)
		}
		s.seerrPicks(t, "HD-1080p")
	})
	t.Run("somebody was faster in Profilarr", func(t *testing.T) {
		t.Parallel()
		s, profilarr := plexWithQuality(t, 234, "best")
		profilarr.owner, profilarr.password = "alex", "somebody-else"
		s.build(t)
		if out := s.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked {
			t.Fatalf("got %+v", out)
		}
		s.ready(t)
		s.seerrPicks(t, "HD-1080p")
		if profilarr.owner != "alex" || len(profilarr.apps) != 0 {
			t.Errorf("Croft changed somebody else's Profilarr: %v", profilarr.apps)
		}
	})
}
