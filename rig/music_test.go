//go:build rig

package rig

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var lidarr = withKey("http://127.0.0.1:18686/api/v1", rigKey)

// Lidarr and Navidrome run beside the usual stack. A fault in one of them must
// not make Croft say that a film won't arrive or play.
func TestMusicFaults(t *testing.T) {
	s := healthy(t)
	s.startMusic(t)

	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for id, say := range map[string]string{
		"rig-lidarr/answers":                              "Lidarr answers. Croft doesn't test whether it can look up artists.",
		"rig-lidarr/root-folders":                         "Lidarr can open its library folders.",
		"rig-lidarr/reaches-download-client@rig-sabnzbd":  "Lidarr can reach SABnzbd.",
		"rig-lidarr/reaches-indexer-manager@rig-prowlarr": "Lidarr can reach Prowlarr.",
		"rig-lidarr/own-warnings":                         "Lidarr reports no problems.",
		"rig-prowlarr/reaches-music-manager@rig-lidarr":   "Prowlarr can reach Lidarr.",
		"rig-navidrome/answers":                           "Navidrome answers. Croft doesn't test whether it finds your music.",
	} {
		if results[id].Say != say {
			t.Errorf("%s says %q, want %q", id, results[id].Say, say)
		}
	}
	if got := r.says(); code != 0 || got != "Everything Croft checked is working. That includes reading part of a real film from each source." {
		t.Errorf("Croft says %q, with exit code %d", got, code)
	}
	if t.Failed() {
		return
	}

	s.followAlbum(t)

	const still = " Downloaded films and streamed films still play."
	for _, f := range []struct {
		name             string
		sabotage, repair func(*testing.T)
		// problem is the only one, by ID.
		problem, say string
		waiting      []string
	}{
		{
			name:     "Lidarr has a wrong key for the download client",
			sabotage: func(t *testing.T) { setLidarrsKey(t, "0000000000000000000000000000dead", true) },
			repair:   func(t *testing.T) { setLidarrsKey(t, sabnzbdKey, false) },
			problem:  "rig-lidarr/rested-clients", say: "Lidarr stopped using its download clients for now, because they failed.",
		},
		{
			name:     "the music folder is gone",
			sabotage: func(t *testing.T) { s.must(t, "mv", s.dir+"/library/music", s.dir+"/library/gone") },
			repair:   func(t *testing.T) { s.must(t, "mv", s.dir+"/library/gone", s.dir+"/library/music") },
			problem:  "rig-lidarr/root-folders", say: "Lidarr can't open its library folder /library/music.",
			waiting: []string{"rig-lidarr/used-folders"},
		},
		{
			name:     "Lidarr stops",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-lidarr") },
			repair:   func(t *testing.T) { s.fix(t, "rig-lidarr/running") },
			problem:  "rig-lidarr/running", say: "Lidarr stopped.",
			waiting: []string{"rig-prowlarr/reaches-music-manager@rig-lidarr", "rig-lidarr/answers"},
		},
		{
			name:     "Navidrome stops",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-navidrome") },
			repair:   func(t *testing.T) { s.fix(t, "rig-navidrome/running") },
			problem:  "rig-navidrome/running", say: "Navidrome stopped.",
			waiting: []string{"rig-navidrome/answers"},
		},
	} {
		ok := t.Run(f.name, func(t *testing.T) {
			f.sabotage(t)
			results, r, code := s.check(t)
			got := map[string]bool{}
			for _, one := range r.Results {
				if one.Status == "broken" {
					got[one.ID] = true
				}
			}
			if !maps.Equal(got, map[string]bool{f.problem: true}) {
				t.Errorf("Croft reports %v, want only %s", got, f.problem)
			}
			say := results[f.problem].Say
			if say != f.say || r.says() != say+still || code != 1 {
				t.Errorf("Croft says %q, with exit code %d, want %q", r.says(), code, f.say+still)
			}
			for _, id := range f.waiting {
				if results[id].Status != "blocked" || results[id].BlockedBy != f.problem {
					t.Errorf("%s is %s by %q, want it blocked by the problem", id, results[id].Status, results[id].BlockedBy)
				}
			}
			f.repair(t)
			s.works(t, "again")
		})
		if !ok {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}
}

// startMusic starts Lidarr and Navidrome, and links Lidarr to the rest the way a
// person does.
//
// Source, read 22 December 2026:
// https://github.com/Lidarr/Lidarr/tree/da7b4dfb1a9e7e1d6625c2dbc3fff96971ab26bd/src/Lidarr.Api.V1
func (s *stack) startMusic(t *testing.T) {
	t.Helper()
	for _, folder := range []string{"config/lidarr", "config/navidrome", "library/music"} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	// Lidarr refuses a category that SABnzbd doesn't have.
	s.must(t, "docker", "exec", "rig-sabnzbd", "curl", "--fail", "--silent", "http://localhost:8080/api?mode=set_config&section=categories&keyword=audio&apikey="+sabnzbdKey)
	s.compose(t, "--profile", "music", "up", "--detach", "--no-deps", "lidarr", "navidrome")

	eventually(t, "Lidarr to take its library folder", func() error {
		return lidarr.call(t, "POST", "/rootfolder", object{
			"name": "Music", "path": "/library/music", "defaultMetadataProfileId": 1, "defaultQualityProfileId": 3,
			"defaultMonitorOption": "all", "defaultNewItemMonitorOption": "all",
		}, nil)
	})
	eventually(t, "Lidarr to accept SABnzbd", func() error {
		return lidarr.call(t, "POST", "/downloadclient", sabnzbdClient("musicCategory", "audio"), nil)
	})
	form := newznab(t)
	form["name"] = "Rig Music"
	for _, f := range form["fields"].([]any) {
		if field := f.(object); field["name"] == "baseUrl" {
			field["value"] = "http://indexer.rig" + serveAlbum(t)
		}
	}
	prowlarr.must(t, "POST", "/indexer", form, nil)
	eventually(t, "Prowlarr to accept Lidarr", func() error {
		return prowlarr.call(t, "POST", "/applications", application("Lidarr", "http://lidarr:8686", rigKey), nil)
	})
	eventually(t, "Lidarr to report no errors", func() error {
		var indexers []object
		if err := lidarr.call(t, "GET", "/indexer", nil, &indexers); err != nil || len(indexers) == 0 {
			return errors.Join(err, errors.New("it has no indexer yet"))
		}
		return healthOf(t, lidarr)
	})
	eventually(t, "Navidrome to start", func() error {
		return service{url: "http://127.0.0.1:14533"}.call(t, "GET", "/rest/getOpenSubsonicExtensions?f=json", nil, nil)
	})
}

// healthOf returns the errors that Lidarr, or an app like it, reports.
func healthOf(t *testing.T, app service) error {
	t.Helper()
	var health []struct{ Source, Type, Message string }
	err := app.call(t, "GET", "/health", nil, &health)
	for _, h := range health {
		if h.Type == "error" {
			err = errors.Join(err, fmt.Errorf("%s: %s", h.Source, h.Message))
		}
	}
	return err
}

// setLidarrsKey changes the key that Lidarr has for SABnzbd, and waits until
// Lidarr has noticed. With forceSave, Lidarr doesn't test the key first. A test
// that passes makes it use the client again at once.
//
// Lidarr looks for downloads every minute, and gives up on a client that has
// failed for five. Its other check of the clients misses this fault.
func setLidarrsKey(t *testing.T, key string, wrong bool) {
	t.Helper()
	var clients []object
	lidarr.must(t, "GET", "/downloadclient", nil, &clients)
	if len(clients) != 1 {
		t.Fatalf("Lidarr has %d download clients, want 1", len(clients))
	}
	for _, f := range clients[0]["fields"].([]any) {
		if field := f.(object); field["name"] == "apiKey" {
			field["value"] = key
		}
	}
	lidarr.must(t, "PUT", fmt.Sprintf("/downloadclient/%v?forceSave=%t", clients[0]["id"], wrong), clients[0], nil)
	within(t, 8*time.Minute, "Lidarr to try the new key", func() error {
		err := healthOf(t, lidarr)
		if wrong && err == nil {
			return errors.New("it reports no error yet")
		}
		if wrong && strings.Contains(err.Error(), "DownloadClientStatusCheck") {
			return nil
		}
		return err
	})
}

// serveAlbum answers like a usenet indexer that knows one album, and returns its
// port. The films have an indexer of their own, so what they get stays the same.
func serveAlbum(t *testing.T) string {
	t.Helper()
	const port = ":18994"
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		answer := `<?xml version="1.0" encoding="UTF-8"?>
<caps><limits max="100" default="50"/>
<searching><search available="yes" supportedParams="q"/></searching>
<categories><category id="3000" name="Audio"><subcat id="3010" name="MP3"/></category></categories></caps>`
		if r.URL.Query().Get("t") != "caps" {
			answer = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>
<item><title>Rig Band - Rig Album (2020) [MP3 320]</title><guid>http://indexer.rig/album</guid><link>http://indexer.rig/album.nzb</link><pubDate>%s</pubDate>
<enclosure url="http://indexer.rig/album.nzb" length="100000000" type="application/x-nzb"/>
<newznab:attr name="category" value="3000"/><newznab:attr name="category" value="3010"/><newznab:attr name="size" value="100000000"/></item>
</channel></rss>`, time.Now().UTC().Format(time.RFC1123Z))
		}
		_, _ = io.WriteString(w, answer)
	})}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return port
}

// olderNavidrome is a real release, read from ghcr.io on 22 December 2026.
var olderNavidrome = [2]string{"0.64.2", "sha256:38dc2727bfcfd5ede290f8ada114fc90368146f265ae4701ddddbcbe2a44ee52"}

// Somebody adds music to a stack that Croft built. Later they build a new stack
// that has nothing but music.
func TestMusicSetup(t *testing.T) {
	s, home := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.must(t, "go", "build", "-overlay", s.olderPack(t, "navidrome", olderNavidrome), "-o", s.croft, "../cmd/croft")
	s.setPassword(t)

	const films = "radarr, prowlarr, sabnzbd, jellyfin"
	// The name of this test is in the folder's.
	if out := strings.ReplaceAll(s.setUp(t, home, films, ""), s.dir, ""); strings.Contains(strings.ToLower(out), "music") {
		t.Error("nobody asked for music, and the plan mentions it")
	}
	filmsWork := []string{"croft-radarr/reaches-download-client@croft-sabnzbd", "croft-prowlarr/reaches-film-manager@croft-radarr"}
	s.expect(t, "the stack to work without music", filmsWork, nil)
	if _, err := os.Stat(home + "/data/library/music"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("there is a folder for music that nobody asked for: %v", err)
	}

	musicWorks := []string{
		"croft-lidarr/answers", "croft-lidarr/root-folders", "croft-lidarr/reaches-download-client@croft-sabnzbd", "croft-lidarr/download-clients",
		"croft-prowlarr/reaches-music-manager@croft-lidarr", "croft-navidrome/answers",
	}
	out := s.setUp(t, home, films+", lidarr, navidrome", "")
	for _, want := range []string{"Open Lidarr at http://localhost:8686", "Open Navidrome at http://localhost:4533"} {
		if !strings.Contains(out, want) {
			t.Errorf("Croft doesn't say %q", want)
		}
	}
	s.expect(t, "the music to work", append(musicWorks, filmsWork...), nil)
	s.playsMusic(t, home)

	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	image := func() string {
		out, err := s.command("docker", "inspect", "--format", "{{.Config.Image}}", "croft-navidrome")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return strings.TrimSpace(out)
	}
	before := image()
	if out, err := s.terminal(rigCroftPassword+"\n", "update", "croft-navidrome"); err != nil || image() == before {
		t.Errorf("croft update croft-navidrome: %v, and it runs %s\n%s", err, image(), out)
	}
	findsSong(t)
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || image() != before {
		t.Errorf("croft undo of the update: %v, and it runs %s\n%s", err, image(), out)
	}
	findsSong(t) // The newer version changed the database, so the old one has to come back with the app.

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of the music: %v\n%s", err, out)
	}
	s.expect(t, "the music to be gone, and the films to work", filmsWork, musicWorks)
	if _, err := os.Stat(home + "/data/library/music/silence.wav"); err != nil {
		t.Errorf("undo touched the music: %v", err)
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)

	alone := s.dir + "/media/music"
	s.takesDown(t, alone)
	s.setUp(t, alone, "lidarr, prowlarr, sabnzbd, navidrome", "")
	s.expect(t, "a stack with nothing but music to work", musicWorks, nil)
	if _, r, _ := s.check(t); strings.Contains(r.says(), "won't") {
		t.Errorf("Croft says %q", r.says())
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
}

const navidrome = "http://127.0.0.1:4533"

// playsMusic does what Croft leaves to a person: it makes the first account.
// Then it puts a second of silence in the folder for music, and Navidrome has to
// find it there.
//
// Source, read 22 December 2026:
// https://github.com/navidrome/navidrome/blob/b2debbb31c4c75cfede0c9f757c1abd03de476d4/server/auth.go
func (s *stack) playsMusic(t *testing.T, home string) {
	t.Helper()
	service{url: navidrome}.must(t, "POST", "/auth/createAdmin", object{"username": rigUser, "password": rigPassword}, nil)
	// A header of 44 bytes, and then a second of sound in 8000 samples of 2 bytes.
	const rate, size = 8000, 16000
	number := binary.LittleEndian
	silence := number.AppendUint32([]byte("RIFF"), 36+size)
	silence = number.AppendUint32(append(silence, "WAVEfmt "...), 16)
	silence = number.AppendUint16(number.AppendUint16(silence, 1), 1) // Plain sound, on one channel.
	silence = number.AppendUint32(number.AppendUint32(silence, rate), size)
	silence = number.AppendUint16(number.AppendUint16(silence, 2), 16)
	silence = number.AppendUint32(append(silence, "data"...), size)
	silence = append(silence, make([]byte, size)...)
	s.write(t, strings.TrimPrefix(home, s.dir)+"/data/library/music/silence.wav", string(silence))
	if err := askNavidrome(t, "startScan", &struct{}{}); err != nil {
		t.Fatal(err)
	}
	findsSong(t)
}

// findsSong waits until Navidrome has the one song.
func findsSong(t *testing.T) {
	t.Helper()
	eventually(t, "Navidrome to find the song", func() error {
		var found struct {
			Songs struct {
				Song []struct{ Title string }
			} `json:"randomSongs"`
		}
		err := askNavidrome(t, "getRandomSongs", &found)
		if err == nil && len(found.Songs.Song) != 1 {
			err = fmt.Errorf("it has %d songs", len(found.Songs.Song))
		}
		return err
	})
}

func askNavidrome(t *testing.T, call string, into any) error {
	t.Helper()
	var answer struct {
		Response json.RawMessage `json:"subsonic-response"`
	}
	query := url.Values{"u": {rigUser}, "p": {rigPassword}, "v": {"1.16.1"}, "c": {"rig"}, "f": {"json"}}
	if err := (service{url: navidrome}).call(t, "GET", "/rest/"+call+"?"+query.Encode(), nil, &answer); err != nil {
		return err
	}
	// It also answers a call that failed with status 200.
	var how struct {
		Status string
		Error  struct{ Message string }
	}
	if err := json.Unmarshal(answer.Response, &how); err != nil {
		return err
	}
	if how.Status != "ok" {
		return fmt.Errorf("Navidrome's %s: %s", call, how.Error.Message)
	}
	return json.Unmarshal(answer.Response, into)
}
