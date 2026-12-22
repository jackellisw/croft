//go:build rig

package rig

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const (
	stremthruPage = "http://127.0.0.1:18085"
	// cometToken is the password in Comet's address. The Compose file has it too.
	cometToken = "rig-only-token"
)

// The scrapers run behind Prowlarr. Each fault has one cause, and Croft finds it
// without a search.
func TestScrapers(t *testing.T) {
	s := newStack(t, "config/stremthru")
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	t.Cleanup(func() { s.stop(t) })
	s.setPassword(t)
	s.scrapers(t, "prowlarr", "stremthru", "comet")
	eventually(t, "Prowlarr to start", func() error { return prowlarr.call(t, "GET", "/system/status", nil, nil) })
	eventually(t, "StremThru to start", func() error { return service{url: stremthruPage}.call(t, "GET", "/v0/health", nil, nil) })
	eventually(t, "Comet to start", func() error { return service{url: "http://127.0.0.1:18001"}.call(t, "GET", "/health", nil, nil) })
	addTorznab(t, prowlarr, "StremThru", "http://stremthru:8080", "/v0/torznab/api")
	addTorznab(t, prowlarr, "Comet", "http://comet:8000/s/"+cometToken+"/torznab", "/api")

	// A new StremThru has nothing to find. That is neither a fault nor fine.
	const empty = "rig-stremthru/has-releases"
	results, _, _ := s.check(t)
	for id, one := range results {
		if want := map[bool]string{true: "unknown", false: "ok"}[id == empty]; one.Status != want {
			t.Errorf("%s is %s (%s), want %s", id, one.Status, one.Say, want)
		}
	}
	s.fillStremThru(t)
	s.onlyProblem(t, "", "")
	results, _, _ = s.check(t)
	for id, say := range map[string]string{
		empty:                    "StremThru has releases to search.",
		"rig-comet/answers":      "Comet answers. Croft doesn't test whether it can use its database.",
		"rig-comet/has-scrapers": "Comet has a scraper that is switched on.",
		"rig-prowlarr/reaches-scraper@rig-stremthru": "Prowlarr can reach StremThru.",
		"rig-prowlarr/reaches-scraper@rig-comet":     "Prowlarr can reach Comet.",
	} {
		if results[id].Say != say {
			t.Errorf("%s says %q, want %q", id, results[id].Say, say)
		}
	}
	if t.Failed() {
		return
	}

	for _, app := range []string{"StremThru", "Comet"} {
		container := "rig-" + strings.ToLower(app)
		t.Run(app+" stops", func(t *testing.T) {
			s.must(t, "docker", "stop", container)
			s.onlyProblem(t, container+"/running", app+" stopped.", container+"/answers", "rig-prowlarr/reaches-scraper@"+container, "rig-prowlarr/indexers")
			s.fix(t, container+"/running")
			s.onlyProblem(t, "", "")
		})
	}
	t.Run("StremThru moves to another port", func(t *testing.T) {
		t.Setenv("RIG_STREMTHRU_PORT", "8081")
		s.scrapers(t, "stremthru")
		s.onlyProblem(t, "rig-prowlarr/reaches-scraper@rig-stremthru", "Prowlarr looks for StremThru on the wrong port.", "rig-prowlarr/indexers")
	})
	t.Run("Comet has nothing to find with", func(t *testing.T) {
		s.scrapers(t, "stremthru") // It gets its usual port back.
		t.Setenv("RIG_COMET_SCRAPER", "False")
		s.scrapers(t, "comet")
		s.onlyProblem(t, "rig-comet/has-scrapers", "None of Comet's scrapers is switched on, so it can find nothing.")
	})
	s.scrapers(t, "comet")
	s.onlyProblem(t, "", "")
}

// scrapers starts apps, or makes them again if their settings changed.
func (s *stack) scrapers(t *testing.T, apps ...string) {
	t.Helper()
	s.compose(t, append([]string{"--profile", "scrapers", "up", "--detach"}, apps...)...)
}

// onlyProblem waits until Croft names this problem and no other. Without a
// problem, everything has to be ok. No password can be in what Croft says.
func (s *stack) onlyProblem(t *testing.T, problem, say string, waiting ...string) {
	t.Helper()
	eventually(t, "Croft to say "+problem+" "+say, func() error {
		out, _ := s.command(s.croft, "check", "--json", "--keys", s.keys)
		for _, password := range []string{cometToken, "rig-only-database"} {
			if strings.Contains(out, password) {
				t.Fatalf("Croft shows the password %s", password)
			}
		}
		var r report
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			return fmt.Errorf("can't read Croft's report: %w\n%s", err, out)
		}
		var wrong []error
		found := false
		for _, one := range r.Results {
			blocked := one.Status == "blocked" && one.BlockedBy == problem
			switch {
			case one.ID == problem && one.Status == "broken" && one.Say == say:
				found = true
			case slices.Contains(waiting, one.ID) && !blocked, one.Status != "ok" && !blocked:
				wrong = append(wrong, fmt.Errorf("%s is %s (%s) by %q", one.ID, one.Status, one.Say, one.BlockedBy))
			}
		}
		if problem != "" && !found {
			wrong = append(wrong, errors.New("Croft doesn't name the problem"))
		}
		return errors.Join(wrong...)
	})
}

// addTorznab gives Prowlarr an indexer and switches it on. Prowlarr would search
// it first, and forceSave skips that.
//
// Source, read 22 December 2026:
// https://github.com/Prowlarr/Prowlarr/blob/b0b5774bf3bd594d0fb2dcd151495b5d034920ef/src/Prowlarr.Api.V1/ProviderControllerBase.cs
func addTorznab(t *testing.T, app service, name, address, path string) {
	t.Helper()
	var made object
	app.must(t, "POST", "/indexer", object{
		"name": name, "enable": false, "priority": 25, "appProfileId": 1,
		"implementation": "Torznab", "configContract": "TorznabSettings",
		"fields": fields(object{"baseUrl": address, "apiPath": path, "torrentBaseSettings.appMinimumSeeders": 0}),
	}, &made)
	switchOn(t, app, made)
}

func switchOn(t *testing.T, app service, indexer object) {
	t.Helper()
	indexer["enable"] = true
	app.must(t, "PUT", fmt.Sprintf("/indexer/%v?forceSave=true", indexer["id"]), indexer, nil)
}

// fillStremThru gives StremThru one release that nobody has. It takes them from
// other StremThrus that have a token, and there is no call that makes a token. It
// counts them once after it starts.
//
// Sources, read 22 December 2026:
//
//	https://github.com/MunifTanjim/stremthru/blob/c40a8e79e6adff095fcc7ea403179edd6a1501d8/internal/endpoint/torrent.go
//	https://github.com/MunifTanjim/stremthru/blob/c40a8e79e6adff095fcc7ea403179edd6a1501d8/migrations/sqlite/20250101000000_init.sql
func (s *stack) fillStremThru(t *testing.T) {
	t.Helper()
	const token = "rig-only-peer" //nolint:gosec // It opens nothing outside the rig.
	s.must(t, "docker", "stop", "rig-stremthru")
	db, err := sql.Open("sqlite", filepath.Join(s.dir, "config/stremthru/stremthru.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(t.Context(), "INSERT INTO peer_token (id, name) VALUES (?, 'rig')", token); err != nil {
		t.Fatal(errors.Join(err, db.Close()))
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s.must(t, "docker", "start", "rig-stremthru")
	peer := service{url: stremthruPage, header: "X-StremThru-Peer-Token", login: token}
	eventually(t, "StremThru to take a release", func() error {
		return peer.call(t, "POST", "/v0/torrents", object{"items": []object{{
			"hash": strings.Repeat("0123456789", 4), "name": "Rig.Film.2020.1080p.WEB-DL.x264-RIG", "size": 1000000000, "src": "dmm", "category": "movie",
		}}}, nil)
	})
	eventually(t, "StremThru to count it", func() error {
		s.must(t, "docker", "restart", "rig-stremthru")
		eventually(t, "StremThru to start again", func() error { return peer.call(t, "GET", "/v0/health", nil, nil) })
		var stats struct {
			Data struct {
				Total int `json:"total_count"`
			}
		}
		err := peer.call(t, "GET", "/v0/torrents/stats", nil, &stats)
		if err == nil && stats.Data.Total != 1 {
			err = fmt.Errorf("it counts %d", stats.Data.Total)
		}
		return err
	})
}

// olderStremThru is a real release, read from ghcr.io on 22 December 2026.
var olderStremThru = [2]string{"0.105.4", "sha256:947cfcb2601c67f2f21eb11bd1ea1e555889cec9e0b347cefd0c63754b9c641a"}

// quietStremThru makes a pack with an older version that downloads no lists, and
// the file that tells Go to build with it. It returns that file.
func (s *stack) quietStremThru(t *testing.T) string {
	t.Helper()
	overlay := s.olderPack(t, "stremthru", olderStremThru)
	file := filepath.Join(s.dir, "older.yaml")
	text, err := os.ReadFile(file) //nolint:gosec // The test wrote it.
	if err != nil {
		t.Fatal(err)
	}
	quiet := regexp.MustCompile(`(?m)^  any_user: true$`).ReplaceAll(text, []byte("  any_user: true\n  env: {STREMTHRU_FEATURE: \"-dmm_hashlist,-imdb_title\", STREMTHRU_PEER_URI: \"-\"}"))
	if bytes.Equal(quiet, text) {
		t.Fatal("the pack has no place for the variables")
	}
	s.write(t, "older.yaml", string(quiet))
	return overlay
}

// Croft adds StremThru to a stack that it built, links it to Prowlarr, updates it,
// and takes all of that back.
func TestScrapersSetup(t *testing.T) {
	s, home := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-overlay", s.quietStremThru(t), "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	s.setUp(t, home, "prowlarr", "")
	if out := s.setUp(t, home, "prowlarr, stremthru", ""); !strings.Contains(strings.Join(strings.Fields(out), " "), "switch StremThru on") {
		t.Error("Croft doesn't say that a person has to switch StremThru on")
	}
	app := withKey("http://127.0.0.1:9696/api/v1", madeKey(t, home+"/settings/prowlarr/config/config.xml"))
	added := func() []object {
		var all []object
		app.must(t, "GET", "/indexer", nil, &all)
		return all
	}
	first := added()
	if len(first) != 1 || first[0]["enable"] != false {
		t.Fatalf("Prowlarr has %v, want StremThru, switched off", first)
	}
	values := map[string]any{}
	for _, f := range first[0]["fields"].([]any) {
		field := f.(object)
		values[fmt.Sprint(field["name"])] = field["value"]
	}
	if values["baseUrl"] != "http://stremthru:8080" || values["apiPath"] != "/v0/torznab/api" || values["torrentBaseSettings.appMinimumSeeders"] != 0.0 {
		t.Errorf("Prowlarr has StremThru as %v", values)
	}

	const link = "croft-prowlarr/reaches-scraper@croft-stremthru"
	switchOn(t, app, first[0])
	s.expect(t, "Prowlarr to reach StremThru", []string{"croft-stremthru/answers", link}, nil)
	s.setUp(t, home, "prowlarr, stremthru", "")
	if again := added(); len(again) != 1 || again[0]["enable"] != true {
		t.Errorf("a second time, Prowlarr has %v", again)
	}

	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	image := func() string {
		out, err := s.command("docker", "inspect", "--format", "{{.Config.Image}}", "croft-stremthru")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return strings.TrimSpace(out)
	}
	before := image()
	if out, err := s.terminal(rigCroftPassword+"\n", "update", "croft-stremthru"); err != nil || image() == before {
		t.Errorf("croft update croft-stremthru: %v, and it runs %s\n%s", err, image(), out)
	}
	s.expect(t, "the new StremThru to work", []string{"croft-stremthru/answers", link}, nil)
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || image() != before {
		t.Errorf("croft undo of the update: %v, and it runs %s\n%s", err, image(), out)
	}
	s.expect(t, "the old StremThru to work", []string{"croft-stremthru/answers", link}, nil)

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of StremThru: %v\n%s", err, out)
	}
	if left := added(); len(left) != 0 {
		t.Errorf("Prowlarr still has %v", left)
	}
	s.expect(t, "StremThru to be gone", []string{"croft-prowlarr/answers"}, []string{"croft-stremthru/answers", link})
}
