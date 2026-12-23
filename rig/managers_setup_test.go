//go:build rig

package rig

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// lazyKeeps finds what LazyLibrarian wrote in its settings after SABnzbd answered.
var lazyKeeps = regexp.MustCompile(`(?im)^sab_host\s*=\s*sabnzbd\s*$`)

// Croft builds a stack with every manager for music, books and adult videos. Nobody
// opens one of them, and each has its folders, its download clients and Prowlarr.
func TestManagersSetup(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"lidarr", "whisparr", "chaptarr", "bindery", "lazylibrarian", "prowlarr", "sabnzbd", "qbittorrent"},
		"typed": object{"login.name": rigUser, "login.password": rigPassword},
	}}))

	var works []string
	for _, app := range []string{"lidarr", "whisparr", "chaptarr", "bindery"} {
		works = append(works, "croft-"+app+"/answers", "croft-"+app+"/root-folders")
		for _, client := range []string{"sabnzbd", "qbittorrent"} {
			works = append(works, "croft-"+app+"/reaches-download-client@croft-"+client)
		}
	}
	s.expect(t, "the managers to be connected", append(
		works, "croft-bindery/reaches-indexer-manager@croft-prowlarr", "croft-lazylibrarian/answers",
		"croft-prowlarr/reaches-music-manager@croft-lidarr", "croft-prowlarr/reaches-adult-manager@croft-whisparr",
		"croft-prowlarr/reaches-book-manager@croft-chaptarr", "croft-prowlarr/reaches-book-manager@croft-lazylibrarian",
		// These two say that the apps can use their clients, and not only find them.
		"croft-chaptarr/download-clients", "croft-whisparr/download-clients",
	), nil)

	// Croft can't see the clients of LazyLibrarian, but its settings file has them.
	config, err := os.ReadFile(filepath.Join(folder, "settings/lazylibrarian/config/config.ini")) //nolint:gosec // The test chose the folder.
	if err != nil {
		t.Fatal(err)
	}
	if !lazyKeeps.Match(config) {
		t.Error("LazyLibrarian doesn't keep SABnzbd in its settings")
	}
	_, job := p.ask(t, "GET", "/api/job", "", "")
	s.keepsNoPassword(t, folder, job)

	p.does(t, "undo", "")
	s.allGone(t)
}
