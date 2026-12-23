package packs_test

import (
	"fmt"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const cleanuparrImage = "ghcr.io/cleanuparr/cleanuparr:latest"

var cleanuparrArrs = []string{"sonarr", "radarr", "lidarr", "whisparr", "chaptarr", "lazylibrarian"}

func cleanuparrHealth(status, description string) string {
	return fmt.Sprintf(`{"status":%q,"entries":{"database":{"status":"healthy","description":"ok"},"download_clients":{"status":%q,"description":%q,"data":{}}}}`, status, status, description)
}

// cleanuparr is one that somebody has set up, with no apps in it yet.
func cleanuparr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/auth/status":                   `{"setupCompleted":true,"plexLinked":false}`,
		"/health/detailed":                   cleanuparrHealth("healthy", "All 1 download clients are healthy"),
		"/api/configuration/download_client": `{"clients":[]}`,
	}
	for _, app := range cleanuparrArrs {
		a["/api/configuration/"+app] = `{"id":"x","type":"x","instances":[]}`
	}
	maps.Copy(a, over)
	return a
}

// cleanuparrHas is the answer about one kind of app. Cleanuparr hides the key.
func cleanuparrHas(name, url string, enabled bool) string {
	return fmt.Sprintf(`{"instances":[{"id":"1","enabled":%t,"name":%q,"url":%q,"apiKey":"••••••••"}]}`, enabled, name, url)
}

func TestCleanuparrFaults(t *testing.T) {
	const down = "1/2 download clients unhealthy: qBittorrent"
	faults(t, "cleanuparr", cleanuparr, []fault{
		{"it answers", nil, "answers", pack.OK, "Cleanuparr answers.", nil},
		{"all is well", nil, "download-clients", pack.OK, "Cleanuparr can use its download clients.", nil},
		{"another app answers", map[string]string{"/api/auth/status": `{"has_users":true}`}, "answers", pack.Unknown, "", nil},
		{"nobody has set it up", map[string]string{"/api/auth/status": `{"setupCompleted":false}`}, "set-up", pack.Broken, "Nobody has finished setting up Cleanuparr.", nil},
		{"every client fails", map[string]string{"/health/detailed": cleanuparrHealth("unhealthy", "1/1 download clients unhealthy: qBittorrent")}, "download-clients", pack.Broken, "Cleanuparr says: 1/1 download clients unhealthy: qBittorrent", nil},
		{"one of two clients fails", map[string]string{"/health/detailed": cleanuparrHealth("degraded", down)}, "download-clients", pack.OK, "Cleanuparr can use its download clients.", []string{down}},
		// It says this too when it hasn't looked at its clients yet.
		{"it has looked at no client", map[string]string{"/health/detailed": cleanuparrHealth("healthy", "No download clients configured")}, "download-clients", pack.Skipped, "Cleanuparr hasn't looked at a download client yet.", nil},
		{"an answer without the clients", map[string]string{"/health/detailed": `{"status":"healthy","entries":{}}`}, "download-clients", pack.Unknown, "", nil},
	})
}

func TestCleanuparrLinks(t *testing.T) {
	for i, tt := range []struct {
		name    string
		sonarr  string // PORT is Sonarr's port
		enabled bool
		change  func(map[string]m)
		link    string
		status  pack.Status
	}{
		{name: "all is well", sonarr: "http://sonarr:PORT", enabled: true, link: "@sonarr", status: pack.OK},
		{name: "the wrong port", sonarr: "http://sonarr:2", enabled: true, link: "@sonarr", status: pack.Broken},
		{name: "the address of itself", sonarr: "http://localhost:PORT", enabled: true, link: "", status: pack.Broken},
		{name: "Sonarr stopped", sonarr: "http://sonarr:PORT", enabled: true, change: stops("sonarr"), link: "@sonarr", status: engine.Blocked},
		{name: "somebody switched it off", sonarr: "http://nowhere:PORT", link: "", status: ""},
		{name: "an app that Croft doesn't know", sonarr: "http://192.0.2.50:PORT", enabled: true, link: "", status: pack.Unknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found := helping(t, i+1, "cleanuparr", cleanuparrImage, "c-secret", theHelped(), func(ports map[string]int) http.HandlerFunc {
				a := cleanuparr(map[string]string{"/api/configuration/sonarr": cleanuparrHas("My Sonarr", strings.ReplaceAll(tt.sonarr, "PORT", strconv.Itoa(ports["sonarr"])), tt.enabled)})
				open := map[string]string{"/api/auth/status": a["/api/auth/status"]}
				delete(a, "/api/auth/status")
				return guarded(t, "c-secret", open, a)
			}, tt.change)
			if got := found["cleanuparr/reaches-series-manager"+tt.link]; got.Status != tt.status {
				t.Errorf("the link to Sonarr is %q, want %q. Croft says %s", got.Status, tt.status, reached(found, "cleanuparr"))
			}
			noSecrets(t, found, "c-secret")
		})
	}
}

// Cleanuparr can use both apps for books, and each has a setting of its own.
func TestCleanuparrBooks(t *testing.T) {
	others := []helped{
		{"chaptarr", chaptarrImage, "c", answers("c", chaptarr(nil))},
		{"lazylibrarian", "ghcr.io/linuxserver/lazylibrarian:latest", "", answers("", map[string]string{"/api": `{"Error":{"Code":402}}`})},
	}
	found := helping(t, 10, "cleanuparr", cleanuparrImage, "k", others, func(ports map[string]int) http.HandlerFunc {
		return answers("", cleanuparr(map[string]string{
			"/api/configuration/chaptarr":      cleanuparrHas("Books", fmt.Sprintf("http://chaptarr:%d", ports["chaptarr"]), true),
			"/api/configuration/lazylibrarian": cleanuparrHas("Magazines", "http://localhost:1", true),
		}))
	}, nil)
	expect(t, found["cleanuparr/reaches-book-manager@chaptarr"], pack.OK, "Cleanuparr can reach Chaptarr.")
	expect(t, found["cleanuparr/reaches-lazylibrarian"], pack.Broken, "")
}

// The wait for a client that stopped is one problem, and not two.
func TestCleanuparrFollowsItsClient(t *testing.T) {
	others := []helped{{"sabnzbd", sabImage, "", answers("", map[string]string{"/api": `{"version":"5.2.0"}`})}}
	found := helping(t, 11, "cleanuparr", cleanuparrImage, "k", others, func(ports map[string]int) http.HandlerFunc {
		return answers("", cleanuparr(map[string]string{
			"/health/detailed":                   cleanuparrHealth("unhealthy", "1/1 download clients unhealthy: SABnzbd"),
			"/api/configuration/download_client": fmt.Sprintf(`{"clients":[{"id":"1","enabled":true,"name":"SABnzbd","typeName":"SABnzbd","host":"http://sabnzbd:%d/","password":"••••••••"}]}`, ports["sabnzbd"]),
		}))
	}, stops("sabnzbd"))
	expect(t, found["cleanuparr/download-clients"], engine.Blocked, "")
	if by := found["cleanuparr/download-clients"].BlockedBy; by != "sabnzbd/running" {
		t.Errorf("it waits for %q", by)
	}
}

// Without its key, Croft can't look at the settings, and claims nothing.
func TestCleanuparrWithoutKey(t *testing.T) {
	a := cleanuparr(nil)
	open := map[string]string{"/api/auth/status": a["/api/auth/status"]}
	delete(a, "/api/auth/status")
	found := helping(t, 12, "cleanuparr", cleanuparrImage, "", nil, func(map[string]int) http.HandlerFunc { return guarded(t, "k", open, a) }, nil)
	expect(t, found["cleanuparr/answers"], pack.OK, "Cleanuparr answers.")
	expect(t, found["cleanuparr/download-clients"], pack.Unknown, "")
	nothingGreen(t, found, "cleanuparr")
}

// Before somebody makes an account, that is the one thing to say.
func TestNewCleanuparr(t *testing.T) {
	found := helping(t, 13, "cleanuparr", cleanuparrImage, "", nil, func(map[string]int) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/auth/status" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_, _ = w.Write([]byte(`{"setupCompleted":false}`))
		}
	}, nil)
	if got := problems(found); got != "cleanuparr/set-up: Nobody has finished setting up Cleanuparr." {
		t.Errorf("the problems are %q", got)
	}
	nothingGreen(t, found, "cleanuparr")
}
