//go:build rig

package rig

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite" // InfiniDysk keeps its keys in a database.
)

// InfiniDysk streams films straight from usenet. Versions 1 and 2 are different
// programs, and Croft has a pack for each, so both go through the same test.
//
// Sources, read 22 December 2026:
//
//	https://github.com/infinidysk/infinidysk/tree/0dccb0ecdba26d835786f930e7247d319c30ed75/backend/Api/SabControllers (1.7.3)
//	https://github.com/infinidysk/infinidysk/blob/6d2fbf00f583d8ffc7e5ee7066d57d13d6b5a623/crates/infinidysk/src/sab.rs (2.3.0)

// A streamer is one version of InfiniDysk.
type streamer struct {
	name, service, url string
	// database and query find the key that Radarr would use.
	database, query string
	// mounter is the service that mounts its films.
	mounter string
	// adminKey finds the key for its own API. Only 2.x needs somebody to say that the provider is back.
	adminKey string
	// failing is what Croft says when its provider fails, and stopped when it stops itself.
	failing, stopped string
}

var streamers = []streamer{
	{
		name: "1.x", service: "infinidysk", url: "http://127.0.0.1:13000", mounter: "streams",
		database: "db.sqlite", query: "SELECT ConfigValue FROM ConfigItems WHERE ConfigName = 'api.key'",
		failing: "Every usenet provider that InfiniDysk uses has failed, and none has worked since.",
		stopped: "InfiniDysk 1.x stopped.",
	},
	{
		name: "2.x", service: "infinidysk-next", url: "http://127.0.0.1:13001", mounter: "infinidysk-next",
		database: "infinidysk.sqlite", query: "SELECT value ->> 'api_key' FROM config WHERE key = 'sab'",
		adminKey: "SELECT value ->> 'api_key' FROM config WHERE key = 'auth'",
		failing:  "Every usenet provider that InfiniDysk has tried failed the last time.",
		stopped:  "The mount died because InfiniDysk 2.x stopped.",
	},
}

func TestInfiniDysk(t *testing.T) {
	for _, v := range streamers {
		t.Run(v.name, func(t *testing.T) { testStreamer(t, v) })
	}
}

func testStreamer(t *testing.T, v streamer) {
	s := newStack(t, "mnt/streams", "library/films/Rig Film (2020)", "config/infinidysk")
	s.vpn = vpn{"none", "none"} // The Compose file wants a value, but nothing here uses the VPN.
	provider := serveNews(t)
	s.makeFilm(t)
	film, err := os.ReadFile(filepath.Join(s.dir, "media/film.mkv"))
	if err != nil {
		t.Fatal(err)
	}

	// Radarr would send the NZB, wait, and then link to the film.
	s.compose(t, "--profile", "usenet", "up", "--detach", "--no-deps", v.service)
	key := s.keyOf(t, v, v.query)
	const release = "Rig.Film.2020.720p.WEB-DL.x264-RIG"
	v.send(t, key, release, provider.post(release+".mkv", film))
	storage := v.finished(t, key, release)
	fetched := provider.count()
	if v.mounter != v.service {
		s.compose(t, "--profile", "usenet", "up", "--detach", "--no-deps", v.mounter)
	}
	if err := os.Symlink(s.streamed(t, storage), filepath.Join(s.dir, "library/films/Rig Film (2020)/Rig Film (2020).mkv")); err != nil {
		t.Fatal(err)
	}
	s.compose(t, "up", "--detach", "--no-deps", "jellyfin")
	s.setUpPlayback(t)

	app, playback := "rig-"+v.service, "rig-jellyfin/plays-a-file@rig-"+v.mounter
	works := func() error {
		if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
			return errors.New(r.says())
		}
		return nil
	}

	// Nothing is broken. Croft has to find the key itself to know about the provider.
	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for _, id := range []string{app + "/answers", app + "/providers", "rig-" + v.mounter + "/mount", "rig-jellyfin/sees-mount@rig-" + v.mounter, playback, "rig-jellyfin/plays-a-file"} {
		if _, asked := results[id]; !asked {
			t.Errorf("%s was never checked", id)
		}
	}
	if !strings.Contains(results[playback].Say, "Rig Film") {
		t.Errorf("%s tested the wrong film: %s", playback, results[playback].Say)
	}
	if len(r.NotChecked) > 0 {
		t.Errorf("not checked: %q", r.NotChecked)
	}
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if now := provider.count(); now <= fetched {
		t.Errorf("the provider gave away %d articles before anybody played the film, and %d after", fetched, now)
	}
	if t.Failed() {
		return // The next results would mean nothing.
	}

	// onlyCause checks that Croft reports one problem, and that playback, if it
	// doesn't work, waits for it. A film can still play from a copy.
	onlyCause := func(t *testing.T, results map[string]result, r report, cause, say string) {
		t.Helper()
		for _, one := range r.Results {
			if one.Status == "broken" && one.ID != cause {
				t.Errorf("%s is a second problem: %s", one.ID, one.Say)
			}
		}
		if got := results[cause]; got.Status != "broken" || got.Say != say {
			t.Errorf("%s is %s: %q, want broken: %q", cause, got.Status, got.Say, say)
		}
		if got := results[playback]; got.Status != "ok" && (got.Status != "blocked" || got.BlockedBy != cause) {
			t.Errorf("playback is %s by %q, want it to work or wait for %s", got.Status, got.BlockedBy, cause)
		}
		if got := results["rig-jellyfin/plays-a-file"]; got.Status != "ok" {
			t.Errorf("playback from disk is %s (%s), want ok", got.Status, got.Say)
		}
	}

	ok := t.Run("the provider drops every connection", func(t *testing.T) {
		s.patience = time.Minute // A film that can't arrive keeps the test waiting.
		defer func() { s.patience = 0 }()
		provider.drop(true)
		cause := app + "/providers"
		var results map[string]result
		var r report
		eventually(t, "Croft to see that the provider fails", func() error {
			if results, r, _ = s.check(t); results[cause].Status != "broken" {
				return errors.New(results[cause].Say)
			}
			return nil
		})
		onlyCause(t, results, r, cause, v.failing)
		provider.drop(false)
		if v.adminKey != "" {
			v.retry(t, s.keyOf(t, v, v.adminKey))
		}
		eventually(t, "everything to work again", works)
	})
	if !ok {
		return
	}

	t.Run("InfiniDysk is killed", func(t *testing.T) {
		s.patience = time.Minute
		defer func() { s.patience = 0 }()
		s.compose(t, "--profile", "usenet", "kill", "--signal", "SIGKILL", v.service)
		cause := app + "/running"
		results, r, _ := s.check(t)
		onlyCause(t, results, r, cause, v.stopped)
		advice := results[cause].Fix.Command
		if advice == "" {
			t.Fatal("Croft gave no advice")
		}
		s.must(t, "sh", "-c", advice)
		eventually(t, "everything to work after following the advice", works)
	})
}

// retry presses the button in InfiniDysk 2.x that tries its providers again.
// Otherwise it waits until a film needs one.
//
//	https://github.com/infinidysk/infinidysk/blob/6d2fbf00f583d8ffc7e5ee7066d57d13d6b5a623/crates/infinidysk/src/provider_status.rs
func (v streamer) retry(t *testing.T, key string) {
	t.Helper()
	api := service{url: v.url + "/api/v1", header: "X-Api-Key", login: key}
	var providers []struct{ ID string }
	api.must(t, "GET", "/providers/status", nil, &providers)
	for _, one := range providers {
		api.must(t, "POST", "/providers/"+one.ID+"/retry", nil, nil)
	}
}

// keyOf waits until InfiniDysk has made a key, and reads it. Croft has to find a key without this.
func (s *stack) keyOf(t *testing.T, v streamer, query string) string {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(s.dir, "config/infinidysk", v.database)+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	key := ""
	eventually(t, "InfiniDysk to make a key", func() error {
		err := db.QueryRowContext(t.Context(), query).Scan(&key)
		if err == nil && key == "" {
			err = errors.New("the key is empty")
		}
		return err
	})
	return key
}

// ask calls the part of InfiniDysk's API that copies SABnzbd's.
func (v streamer) ask(ctx context.Context, key, mode string, form io.Reader, kind string, into any) error {
	method, query := http.MethodGet, url.Values{"mode": {mode}, "output": {"json"}, "apikey": {key}}
	if form != nil {
		method = http.MethodPost
		query.Set("cat", "movies")
	}
	req, err := http.NewRequestWithContext(ctx, method, v.url+"/api?"+query.Encode(), form)
	if err != nil {
		return err
	}
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s %.600s", mode, res.Status, answer)
	}
	return json.Unmarshal(answer, into)
}

// send gives InfiniDysk an NZB, the way Radarr does.
func (v streamer) send(t *testing.T, key, name string, nzb []byte) {
	t.Helper()
	eventually(t, "InfiniDysk to take an NZB", func() error {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		file, err := form.CreateFormFile("name", name+".nzb")
		if err != nil {
			return err
		}
		if _, err := file.Write(nzb); err != nil {
			return err
		}
		if err := form.Close(); err != nil {
			return err
		}
		var answer struct {
			Status bool   `json:"status"`
			Error  string `json:"error"`
		}
		if err := v.ask(t.Context(), key, "addfile", &body, form.FormDataContentType(), &answer); err != nil {
			return err
		}
		if !answer.Status {
			return errors.New(answer.Error)
		}
		return nil
	})
}

// finished waits until InfiniDysk has a film, and returns the folder that it tells Radarr.
func (v streamer) finished(t *testing.T, key, name string) string {
	t.Helper()
	storage := ""
	eventually(t, "InfiniDysk to finish "+name, func() error {
		var answer struct {
			History struct {
				Slots []struct {
					Name    string `json:"name"`
					Status  string `json:"status"`
					Storage string `json:"storage"`
					Message string `json:"fail_message"`
				} `json:"slots"`
			} `json:"history"`
		}
		if err := v.ask(t.Context(), key, "history", nil, "", &answer); err != nil {
			return err
		}
		for _, slot := range answer.History.Slots {
			if slot.Name == name && slot.Status == "Failed" {
				t.Fatalf("InfiniDysk couldn't add the film: %s", slot.Message)
			}
			if slot.Name == name && slot.Status == "Completed" {
				storage = slot.Storage
				return nil
			}
		}
		return errors.New("it isn't in the history")
	})
	return storage
}

// streamed returns where the film in a finished folder really is. InfiniDysk
// shows a link there, and Radarr copies the link into the library.
func (s *stack) streamed(t *testing.T, storage string) string {
	t.Helper()
	inside, ok := strings.CutPrefix(storage, "/data/")
	if !ok {
		t.Fatalf("InfiniDysk puts the film in %q, want a folder in /data", storage)
	}
	target := ""
	eventually(t, "the film to appear in the mount", func() error {
		links, err := filepath.Glob(filepath.Join(s.dir, "mnt", inside, "*.mkv"))
		if err != nil {
			return err
		}
		if len(links) != 1 {
			return fmt.Errorf("found %d films in %s", len(links), storage)
		}
		target, err = os.Readlink(links[0])
		return err
	})
	return target
}
