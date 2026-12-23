//go:build rig

package rig

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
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
		for _, password := range []string{cometToken, "rig-only-database", "rig-only-server"} {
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

// feedStremThru gives StremThru one release that nobody has. It takes them from
// other StremThrus that have a token, and there is no call that makes a token. A
// real one works out later which film each release is. Here the rig says that this
// one is the film that Croft asks about.
//
// Sources, read 22 December 2026:
//
//	https://github.com/MunifTanjim/stremthru/blob/c40a8e79e6adff095fcc7ea403179edd6a1501d8/internal/endpoint/torrent.go
//	https://github.com/MunifTanjim/stremthru/blob/c40a8e79e6adff095fcc7ea403179edd6a1501d8/migrations/sqlite/20250101000000_init.sql
//	https://github.com/MunifTanjim/stremthru/blob/c40a8e79e6adff095fcc7ea403179edd6a1501d8/migrations/sqlite/20250427112339_create_table_imdb_torrent.sql
func (s *stack) feedStremThru(t *testing.T, container, page, database string) (peer service) {
	t.Helper()
	const token = "rig-only-peer" //nolint:gosec // It opens nothing outside the rig.
	hash := strings.Repeat("0123456789", 4)
	s.must(t, "docker", "stop", container)
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	for query, values := range map[string][]any{
		"INSERT INTO peer_token (id, name) VALUES (?, 'rig')": {token},
		"INSERT INTO imdb_torrent (tid, hash) VALUES (?, ?)":  {"tt0063350", hash},
	} {
		if _, err := db.ExecContext(t.Context(), query, values...); err != nil {
			t.Fatal(errors.Join(err, db.Close()))
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s.must(t, "docker", "start", container)
	peer = service{url: page, header: "X-StremThru-Peer-Token", login: token}
	eventually(t, "StremThru to take a release", func() error {
		return peer.call(t, "POST", "/v0/torrents", object{"items": []object{{
			"hash": hash, "name": "Rig.Film.2020.1080p.WEB-DL.x264-RIG", "size": 1000000000, "src": "dmm", "category": "movie",
		}}}, nil)
	})
	return peer
}

// fillStremThru does that for the rig's own StremThru, and lets it count again. It
// counts once after it starts.
func (s *stack) fillStremThru(t *testing.T) {
	t.Helper()
	peer := s.feedStremThru(t, "rig-stremthru", stremthruPage, filepath.Join(s.dir, "config/stremthru/stremthru.db"))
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

// Croft adds StremThru to a stack that it built and links it to Prowlarr. It
// switches it on there only once StremThru can find something, because Prowlarr
// refuses it before that. Then Croft updates it, and takes all of that back.
func TestScrapersSetup(t *testing.T) {
	s, home := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-overlay", s.quietStremThru(t), "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	s.setUp(t, home, "prowlarr", "")
	app := withKey("http://127.0.0.1:9696/api/v1", madeKey(t, home+"/settings/prowlarr/config/config.xml"))
	added := func() []object { return indexersIn(t, app) }
	type end struct {
		out string
		err error
	}
	done := make(chan end, 1)
	s.want(t, home, "prowlarr, stremthru", "")
	go func() {
		out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
		done <- end{out, err}
	}()
	eventually(t, "Croft to wait for StremThru", func() error {
		out, _ := s.command(s.croft, "history")
		if !strings.Contains(out, "The last steps wait for StremThru.") {
			return errors.New(out)
		}
		return nil
	})
	first := added()
	if len(first) != 1 || first[0]["enable"] != false {
		t.Fatalf("while Croft waits, Prowlarr has %v, want StremThru, switched off", first)
	}
	s.feedStremThru(t, "croft-stremthru", "http://127.0.0.1:8080", home+"/settings/stremthru/data/stremthru.db")
	select {
	case went := <-done:
		if went.err != nil || strings.Contains(went.out, "left for you to do:\r\n  To let Croft") {
			t.Fatalf("croft setup: %v\n%s", went.err, went.out)
		}
	case <-time.After(5 * time.Minute): // Croft asks once a minute.
		t.Fatal("Croft still waits for StremThru")
	}
	if first = added(); len(first) != 1 || first[0]["enable"] != true {
		t.Fatalf("after the wait, Prowlarr has %v, want StremThru, switched on", first)
	}
	values := valuesOf(first[0])
	if values["baseUrl"] != "http://stremthru:8080" || values["apiPath"] != "/v0/torznab/api" || values["torrentBaseSettings.appMinimumSeeders"] != 0.0 {
		t.Errorf("Prowlarr has StremThru as %v", values)
	}

	const link = "croft-prowlarr/reaches-scraper@croft-stremthru"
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

func indexersIn(t *testing.T, app service) []object {
	t.Helper()
	var all []object
	app.must(t, "GET", "/indexer", nil, &all)
	return all
}

// valuesOf returns the settings of an indexer by their names.
func valuesOf(indexer object) map[string]any {
	values := map[string]any{}
	for _, f := range indexer["fields"].([]any) {
		field := f.(object)
		values[fmt.Sprint(field["name"])] = field["value"]
	}
	return values
}

// Croft builds a Comet with SQLite and passwords of its own, links it to Prowlarr,
// and takes it back. This Comet has only a scraper that leads nowhere, so it asks
// nobody for anything. It hasn't run yet.
//
// Sources, read 22 December 2026:
//
//	https://github.com/g0ldyy/comet/blob/a3b75ecbefc494747c30ab484ff86c07c61585f0/comet/api/app.py
//	https://github.com/g0ldyy/comet/blob/a3b75ecbefc494747c30ab484ff86c07c61585f0/comet/api/endpoints/config.py
//	https://github.com/Prowlarr/Prowlarr/blob/b0b5774bf3bd594d0fb2dcd151495b5d034920ef/frontend/src/Store/Actions/Creators/createSaveProviderHandler.js
func TestScrapersSetupComet(t *testing.T) {
	const page = "http://127.0.0.1:8000"
	s, home := building(t)
	s.vpn = noVPN
	quiet := s.changedPack(t, "comet", [2]string{`(?m)(?:^    SCRAPE_\w+: "true"\n)+`, `    SCRAPE_ZILEAN: "true"
    ZILEAN_URL: http://nowhere.rig
    ANIME_MAPPING_ENABLED: "false"
    DOWNLOAD_GENERIC_TRACKERS: "false"
`})
	s.must(t, "go", "build", "-overlay", quiet, "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	s.setUp(t, home, "prowlarr", "")
	// Croft lets Comet look for something, but this one finds nothing. So Prowlarr
	// refuses it, and Croft leaves that step for later.
	s.want(t, home, "prowlarr, comet", "")
	out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
	if err == nil || !strings.Contains(strings.Join(strings.Fields(out), " "), "In Prowlarr, switch Comet on.") {
		t.Errorf("Croft doesn't say that Comet is still off: %v\n%s", err, out)
	}

	file := home + "/settings/comet/data/croft.env"
	if about, err := os.Stat(file); err != nil || about.Mode().Perm() != 0o600 {
		t.Errorf("Comet's passwords: %v, %v", about, err)
	}
	text, err := os.ReadFile(file) //nolint:gosec // Croft wrote it.
	if err != nil {
		t.Fatal(err)
	}
	made := map[string]string{}
	for line := range strings.Lines(string(text)) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		made[name] = value
	}
	password, token := made["CONFIGURE_PAGE_PASSWORD"], made["PUBLIC_API_TOKEN"]
	if len(password) != 32 || len(token) != 32 || password == token {
		t.Fatal("Croft didn't make two passwords")
	}
	for _, secret := range []string{password, token} {
		if strings.Contains(out, secret) {
			t.Error("Croft shows a password")
		}
		if found, _ := s.command("sudo", "-n", "grep", "--recursive", "--files-with-matches", "--fixed-strings", secret, s.dir+"/home", home+"/compose.yaml", s.dir+"/croft.yaml"); found != "" {
			t.Errorf("a password is also in %s", found)
		}
	}

	eventually(t, "Comet to start", func() error { return service{url: page}.call(t, "GET", "/health", nil, nil) })
	for path, want := range map[string]int{"/torznab/api?t=caps": http.StatusNotFound, "/s/" + token + "/torznab/api?t=caps": http.StatusOK} {
		if got := status(t, page+path, nil); got != want {
			t.Errorf("without a search, Comet answers with %d, want %d", got, want)
		}
	}
	for typed, want := range map[string]int{password: http.StatusSeeOther, "wrong": http.StatusOK} { // It shows the form again.
		if got := status(t, page+"/configure/login", url.Values{"password": {typed}}); got != want {
			t.Errorf("Comet's page answers a password with %d, want %d", got, want)
		}
	}

	app := withKey("http://127.0.0.1:9696/api/v1", madeKey(t, home+"/settings/prowlarr/config/config.xml"))
	first := indexersIn(t, app)
	if len(first) != 1 || first[0]["enable"] != false {
		t.Fatalf("Prowlarr has %d indexers, want only Comet, switched off", len(first))
	}
	if values := valuesOf(first[0]); values["baseUrl"] != "http://comet:8000" || values["apiPath"] != "/s/"+token+"/torznab/api" {
		t.Error("Prowlarr has another address for Comet")
	}
	// A person has to press Save twice. The second one has forceSave, as switchOn does.
	first[0]["enable"] = true
	if err := app.call(t, "PUT", fmt.Sprintf("/indexer/%v", first[0]["id"]), first[0], nil); err == nil {
		t.Error("Prowlarr takes a Comet that finds nothing, so Croft doesn't have to let it look first")
	}
	switchOn(t, app, first[0])
	const link = "croft-prowlarr/reaches-scraper@croft-comet"
	works := []string{"croft-comet/answers", "croft-comet/has-scrapers", link}
	s.expect(t, "Prowlarr to reach Comet", works, nil)
	s.setUp(t, home, "prowlarr, comet", "")
	if again := indexersIn(t, app); len(again) != 1 || again[0]["enable"] != true {
		t.Errorf("a second time, Prowlarr has %d indexers", len(again))
	}

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of Comet: %v\n%s", err, out)
	}
	if left := indexersIn(t, app); len(left) != 0 {
		t.Errorf("Prowlarr still has %d indexers", len(left))
	}
	s.expect(t, "Comet to be gone", []string{"croft-prowlarr/answers"}, []string{"croft-comet/answers", link})
}

// status is what an address answers with, without going where it leads. With a
// form, it sends that.
func status(t *testing.T, address string, form url.Values) int {
	t.Helper()
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(t.Context(), method, address, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	return res.StatusCode
}
