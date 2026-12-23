//go:build rig

package rig

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// madeByBazarr finds the key that Bazarr made for itself.
var madeByBazarr = regexp.MustCompile(`(?m)^  apikey: ['"]?([0-9a-f]{32})['"]?$`)

// Croft builds a stack with Bazarr in it, and nobody opens Bazarr.
func TestSubtitlesSetup(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"radarr", "sonarr", "prowlarr", "sabnzbd", "bazarr"}, "language": "pt-BR",
	}}))
	s.expect(t, "Bazarr to be connected", []string{
		"croft-bazarr/reaches-film-manager@croft-radarr", "croft-bazarr/reaches-series-manager@croft-sonarr", "croft-bazarr/own-warnings",
	}, nil)

	config, err := os.ReadFile(filepath.Join(folder, "settings/bazarr/config/config/config.yaml")) //nolint:gosec // The test chose the folder.
	if err != nil {
		t.Fatal(err)
	}
	key := madeByBazarr.FindSubmatch(config)
	if key == nil {
		t.Fatal("Bazarr has no key")
	}
	app := withKey("http://127.0.0.1:6767/api", string(key[1]))
	var profiles []struct {
		ProfileID int
		Items     []struct{ Language string }
	}
	app.must(t, "GET", "/system/languages/profiles", nil, &profiles)
	if len(profiles) != 1 || len(profiles[0].Items) != 1 || profiles[0].Items[0].Language != "pb" {
		t.Errorf("Bazarr has the profiles %+v", profiles)
	}
	var settings struct {
		General struct {
			Sources []string `json:"enabled_providers"`
			Films   bool     `json:"movie_default_enabled"`
			Shows   bool     `json:"serie_default_enabled"`
		}
	}
	app.must(t, "GET", "/system/settings", nil, &settings)
	if g := settings.General; !g.Films || !g.Shows || !slices.Equal(g.Sources, []string{"yifysubtitles", "tvsubtitles", "subtitlecat"}) {
		t.Errorf("Bazarr has the settings %+v", g)
	}

	p.does(t, "undo", "")
	s.allGone(t)
}
