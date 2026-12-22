//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// streamed is where InfiniDysk mounts its films, in every container and below
// the folder of a new stack.
const streamed = "/data/streams/infinidysk"

// Somebody builds a stack that streams films from usenet, watches one, and then
// takes that source out again. Radarr gets the film the usual way, except that
// the rig hands it the release instead of an indexer.
//
// Sources, read 22 December 2026:
//
//	https://github.com/infinidysk/infinidysk/blob/6d2fbf00f583d8ffc7e5ee7066d57d13d6b5a623/crates/infinidysk/src/admin/settings.rs
//	https://github.com/infinidysk/infinidysk/blob/6d2fbf00f583d8ffc7e5ee7066d57d13d6b5a623/crates/infinidysk/src/auth.rs
//	https://github.com/Radarr/Radarr/blob/af772b051ac27a0615c7f8b7f78622b6dc183be0/src/Radarr.Api.V3/Indexers/ReleasePushController.cs
//	https://github.com/Radarr/Radarr/blob/af772b051ac27a0615c7f8b7f78622b6dc183be0/src/NzbDrone.Core/MediaFiles/MovieImport/DetectSample.cs
func TestSetupStreamed(t *testing.T) {
	const apps = "radarr, prowlarr, jellyfin"
	s, home := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	s.record(t, 310, 4) // Radarr takes a short copy of a 15 minute film for a sample.
	film, err := os.ReadFile(filepath.Join(s.dir, "media/film.mkv"))
	if err != nil {
		t.Fatal(err)
	}
	provider, gateway := serveNews(t), s.gateway(t)

	out := s.setUp(t, home, apps+", infinidysk-v2", "")
	for _, want := range []string{
		"SYS_ADMIN lets it do much of what root can do on this machine",
		"Your apps are running.",
		"Croft can't tell whether this works yet. InfiniDysk hasn't connected to a usenet provider yet",
		"Open InfiniDysk at http://localhost:3000 to make your account",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("croft setup doesn't say %q", want)
		}
	}

	addProvider(t, gateway)
	films := withKey("http://127.0.0.1:7878/api/v3", madeKey(t, home+"/settings/radarr/config/config.xml"))
	const release = "Sintel.2010.720p.WEB-DL.x264-RIG"
	films.grab(t, release, "usenet", serveNZB(t, gateway, provider.post(release+".mkv", film)))
	links, err := filepath.Glob(home + "/data/library/films/*/*.mkv")
	if err != nil || len(links) != 1 {
		t.Fatalf("the library has %q, %v", links, err)
	}
	// Every container has the mount at this path, so the link works in all of them.
	if target, err := os.Readlink(links[0]); err != nil || !strings.HasPrefix(target, streamed+"/.ids/") {
		t.Errorf("the film in the library is a link to %q, %v", target, err)
	}
	keys, err := json.Marshal(map[string]string{"croft-jellyfin": setUpJellyfin(t, "http://127.0.0.1:8096", "/data/library/films", 1)})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "home/croft/keys.json", string(keys))

	const (
		client = "croft-radarr/reaches-download-client@croft-infinidysk-v2"
		plays  = "croft-jellyfin/plays-a-file@croft-infinidysk-v2"
	)
	works := []string{"croft-infinidysk-v2/mount", "croft-infinidysk-v2/providers", "croft-radarr/sees-mount@croft-infinidysk-v2", "croft-jellyfin/sees-mount@croft-infinidysk-v2", plays}
	s.expect(t, "the film to play", append([]string{client, "croft-radarr/download-clients", "croft-radarr/root-folders"}, works...), nil)
	if t.Failed() {
		return // The rest would mean nothing.
	}

	// It leaves a dead mount behind. The apps that run must get the new one.
	s.must(t, "docker", "kill", "croft-infinidysk-v2")
	s.must(t, "docker", "start", "croft-infinidysk-v2")
	s.expect(t, "the film to play after InfiniDysk was killed", works, nil)

	// First nothing new goes there, and the film still plays.
	out = s.setUp(t, home, apps+", infinidysk-v2, sabnzbd", "no_new_downloads: [infinidysk-v2]")
	if want := "Films that come through InfiniDysk 2.x still play until you take InfiniDysk 2.x out of apps."; !strings.Contains(out, want) {
		t.Errorf("croft setup doesn't say %q", want)
	}
	s.expect(t, "the film to play without new downloads", append([]string{client, "croft-radarr/reaches-download-client@croft-sabnzbd"}, works...), nil)
	if !held(t, home, "radarr", "InfiniDysk 2.x") {
		t.Error("Radarr would still send InfiniDysk new downloads")
	}

	// Then the source goes, and the film with it. Croft says so before it asks.
	out = s.setUp(t, home, apps+", sabnzbd", "")
	before, after, _ := strings.Cut(out, "To go ahead, type your Croft password")
	if want := "Films that come through InfiniDysk 2.x stop playing"; !strings.Contains(before, want) {
		t.Errorf("croft setup doesn't say %q before it asks for the password", want)
	}
	for _, want := range []string{"Your apps are running.", "Jellyfin's library has links to files that it can't see."} {
		if !strings.Contains(after, want) {
			t.Errorf("croft setup doesn't say %q afterwards", want)
		}
	}
	if out, err := s.command("findmnt", home+streamed); err == nil {
		t.Errorf("the mount is still there: %s", out)
	}
	if results, _, _ := s.check(t); results["croft-infinidysk-v2/running"].ID != "" || results["croft-jellyfin/links"].Status != "broken" {
		t.Errorf("without InfiniDysk: %+v and %+v", results["croft-infinidysk-v2/running"], results["croft-jellyfin/links"])
	}
	if _, err := os.Lstat(links[0]); err != nil {
		t.Errorf("Croft touched the library: %v", err)
	}
	// Croft told the user that other apps still list the film. Radarr does this job
	// every day. It can't scan a folder with a dead link, and keeps what it knew.
	films.run(t, "RefreshMovie")
	if !films.hasFilm(t) {
		t.Error("Radarr doesn't list the film any more, and Croft said that it would")
	}

	for _, back := range []struct {
		what        string
		there, gone []string
		held        bool
	}{
		{"the film to play again", append([]string{client}, works...), nil, true},
		{"new downloads to go to InfiniDysk again", append([]string{client}, works...), []string{"croft-sabnzbd/running"}, false},
	} {
		if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
			t.Fatalf("croft undo: %v\n%s", err, out)
		}
		s.expect(t, back.what, back.there, back.gone)
		if got := held(t, home, "radarr", "InfiniDysk 2.x"); got != back.held {
			t.Errorf("%s: Radarr keeps new downloads away from it: %v", back.what, got)
		}
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
	if _, err := os.Lstat(links[0]); err != nil {
		t.Errorf("undo touched the library: %v", err)
	}
}

// addProvider does what a person does on InfiniDysk's own page: make an
// account, and add a usenet provider. Here that is the rig.
func addProvider(t *testing.T, host string) {
	t.Helper()
	const page = "http://127.0.0.1:3000/api/v1"
	account, err := json.Marshal(object{"username": rigUser, "password": rigPassword})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, page+"/auth/setup", bytes.NewReader(account))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent || len(res.Cookies()) != 1 {
		t.Fatalf("InfiniDysk didn't make an account: %s", res.Status)
	}
	cookie := res.Cookies()[0]
	person := service{url: page, header: "Cookie", login: cookie.Name + "=" + cookie.Value}
	var settings struct{ Revision string }
	person.must(t, "GET", "/settings", nil, &settings)
	port, err := strconv.Atoi(newsPort[1:])
	if err != nil {
		t.Fatal(err)
	}
	person.must(t, "PATCH", "/settings", object{"revision": settings.Revision, "changes": object{"providers": []object{{
		"id": "00000000-0000-4000-8000-000000000001", "name": "Rig", "hostname": host, "port": port, "tls": false,
		"username": newsUser, "password": newsPassword, "max_connections": 4,
	}}}}, nil)
}

// serveNZB is the place where an indexer keeps an NZB. It returns the address
// for a container.
func serveNZB(t *testing.T, host string, nzb []byte) string {
	t.Helper()
	const port = ":18996"
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-nzb")
		_, _ = w.Write(nzb)
	})}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return "http://" + host + port + "/release.nzb"
}

// grab adds a film to Radarr, gives it a release for that film, and waits until
// Radarr has put it in the library.
func (a service) grab(t *testing.T, release, protocol, from string) {
	t.Helper()
	var film object
	eventually(t, "Radarr to look up the film", func() error {
		return a.call(t, "GET", fmt.Sprintf("/movie/lookup/tmdb?tmdbId=%d", sintel), nil, &film)
	})
	film["qualityProfileId"], film["rootFolderPath"], film["monitored"], film["minimumAvailability"] = 1, "/data/library/films", true, "released"
	a.must(t, "POST", "/movie", film, nil)
	var pushed []struct {
		Approved   bool
		Rejections []string
	}
	a.must(t, "POST", "/release/push", object{
		"title": release, "downloadUrl": from, "protocol": protocol, "publishDate": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339),
	}, &pushed)
	if len(pushed) != 1 || !pushed[0].Approved {
		t.Fatalf("Radarr doesn't want the release: %+v", pushed)
	}
	eventually(t, "Radarr to put the film in the library", func() error {
		if a.run(t, "RefreshMonitoredDownloads"); a.hasFilm(t) {
			return nil
		}
		var queue json.RawMessage
		return errors.Join(a.call(t, "GET", "/queue/details", nil, &queue), fmt.Errorf("its queue is %.1500s", queue))
	})
}

func (a service) hasFilm(t *testing.T) bool {
	t.Helper()
	var found []struct{ HasFile bool }
	a.must(t, "GET", fmt.Sprintf("/movie?tmdbId=%d", sintel), nil, &found)
	return len(found) == 1 && found[0].HasFile
}

// run lets Radarr do one of its own jobs, and waits until it is done.
func (a service) run(t *testing.T, name string) {
	t.Helper()
	var job struct {
		ID     int
		Status string
	}
	a.must(t, "POST", "/command", object{"name": name}, &job)
	eventually(t, "Radarr to finish "+name, func() error {
		if err := a.call(t, "GET", fmt.Sprintf("/command/%d", job.ID), nil, &job); err != nil {
			return err
		}
		if job.Status != "completed" {
			return errors.New(job.Status)
		}
		return nil
	})
}
