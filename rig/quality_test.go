//go:build rig

package rig

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// Somebody picks a quality and types one login, and never opens Profilarr. Then
// Radarr and Sonarr have its profiles and wait for nothing, and Seerr uses the one
// that was picked. Profilarr gets its settings from GitHub.
func TestQuality(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	setup := object{"kind": "setup", "setup": object{
		"folder": folder, "quality": "lighter",
		// Profilarr isn't in the list, because the quality brings it.
		"apps":  []string{"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd"},
		"typed": object{"login.name": rigUser, "login.password": rigPassword},
	}}
	p.carriesOut(t, p.planFor(t, setup))
	_, job := p.ask(t, "GET", "/api/job", "", "")
	if strings.Contains(job, "Profilarr yourself") || strings.Contains(job, "Open Profilarr") {
		t.Errorf("Croft leaves something in Profilarr to the person: %s", job)
	}
	// Croft has its own key by now, or it couldn't see how the last sync went.
	s.expect(t, "the profiles to arrive", []string{
		"croft-profilarr/databases", "croft-profilarr/quality-profiles", "croft-profilarr/media-settings",
		"croft-profilarr/reaches-film-manager@croft-radarr", "croft-profilarr/reaches-series-manager@croft-sonarr",
	}, nil)
	s.keepsNoPassword(t, folder, job)
	hasQuality(t, folder)

	// The same again, with the login, adds nothing and breaks nothing.
	p.carriesOut(t, p.planFor(t, setup))
	hasQuality(t, folder)

	p.does(t, "undo", "")
	s.allGone(t)
}

func hasQuality(t *testing.T, folder string) {
	t.Helper()
	asker := inSeerr(t, folder)
	for app, port := range map[string]string{"radarr": "7878", "sonarr": "8989"} {
		manager := withKey("http://127.0.0.1:"+port+"/api/v3", madeKey(t, folder+"/settings/"+app+"/config/config.xml"))
		var profiles []struct{ Name string }
		manager.must(t, "GET", "/qualityprofile", nil, &profiles)
		for _, want := range []string{"2160p Remux", "2160p Balanced", "1080p Balanced"} {
			if !slices.ContainsFunc(profiles, func(p struct{ Name string }) bool { return p.Name == want }) {
				t.Errorf("%s has the profiles %v, and not %s", app, profiles, want)
			}
		}
		var delays []struct{ ID, UsenetDelay, TorrentDelay int }
		manager.must(t, "GET", "/delayprofile", nil, &delays)
		if len(delays) != 1 || delays[0].UsenetDelay+delays[0].TorrentDelay != 0 {
			t.Errorf("%s waits: %+v", app, delays)
		}
		var servers []struct{ ActiveProfileName string }
		asker.must(t, "GET", "/settings/"+app, nil, &servers)
		if len(servers) != 1 || servers[0].ActiveProfileName != "2160p Balanced" {
			t.Errorf("Seerr's connection to %s: %+v", app, servers)
		}
	}
	list, err := os.ReadFile(folder + "/croft.yaml") //nolint:gosec // The test chose the folder.
	if err != nil || !strings.Contains(string(list), "quality: lighter\n") {
		t.Errorf("croft.yaml doesn't have the quality: %v\n%s", err, list)
	}
}
