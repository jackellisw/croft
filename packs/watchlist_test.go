package packs_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	pulsarrImage = "lakker/pulsarr:latest"
	pulsarrKey   = "pulsarr-key-0123456789" //nolint:gosec // It is made up.
	// farKey is what Pulsarr holds for Radarr. Nobody may see it.
	farKey = "radarr-key-0123456789" //nolint:gosec // It is made up.
)

// pulsarr answers as release 1.2.0 does. It gives the health to anybody, and the
// rest only to a caller with a key. A call that isn't here would do something.
func pulsarr(t *testing.T, status int, database, workflow, radarrs string) http.HandlerFunc {
	a := map[string]string{
		"/v1/watchlist-workflow/status": `{"success":true,"status":"` + workflow + `","message":"","lastError":null}`,
		"/v1/radarr/instances":          "[" + radarrs + "]",
		"/v1/sonarr/instances":          "[]",
	}
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/health":
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"status":"` + map[bool]string{true: "healthy", false: "unhealthy"}[database == "ok"] + `","timestamp":"2026-12-22T10:00:00.000Z","checks":{"database":"` + database + `"}}`))
		case a[r.URL.Path] == "" || r.Method != http.MethodGet || r.URL.RawQuery != "":
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		case r.Header.Get("X-Api-Key") != pulsarrKey:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(a[r.URL.Path]))
		}
	}
}

func TestPulsarr(t *testing.T) {
	const database, watches = "pulsarr/database", "pulsarr/watches"
	for i, tt := range []struct {
		name               string
		app                http.HandlerFunc
		key                string
		answers            pack.Status
		database, workflow pack.Status
		say                string
	}{
		{"it works", pulsarr(t, 200, "ok", "running", ""), pulsarrKey, pack.OK, pack.OK, pack.OK, "Pulsarr is watching the watchlists."},
		{"nobody started it", pulsarr(t, 200, "ok", "stopped", ""), pulsarrKey, pack.OK, pack.OK, pack.Broken, "Pulsarr isn't watching any watchlists, so nothing new is requested."},
		{"it is starting", pulsarr(t, 200, "ok", "starting", ""), pulsarrKey, pack.OK, pack.OK, pack.Unknown, "Pulsarr is just starting or stopping its watch."},
		{"it has no database", pulsarr(t, 503, "failed", "running", ""), pulsarrKey, pack.OK, pack.Broken, engine.Blocked, ""},
		{"Croft has no key", pulsarr(t, 200, "ok", "running", ""), "", pack.OK, pack.OK, pack.Unknown, "Croft needs a key for Pulsarr."},
		{"the key is old", pulsarr(t, 200, "ok", "running", ""), "another-key-0123456789", pack.OK, pack.OK, pack.Unknown, "Pulsarr didn't accept Croft's key."},
		{"another app is there", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, pulsarrKey, pack.Unknown, "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.30.1.%d", i+1)
			port := fake(t, ip, 0, false, tt.app)
			b := box("pulsarr", pulsarrImage, "media", ip, fmt.Sprintf("listenPort=%d", port))
			b["Mounts"] = []m{{"Source": "/nowhere/pulsarr", "Destination": "/app/data"}}
			found := world{files: map[string]string{"pulsarr": tt.key}, boxes: []m{b}}.look(t)
			expect(t, found["pulsarr/answers"], tt.answers, "")
			if tt.database != "" {
				expect(t, found[database], tt.database, "")
				expect(t, found[watches], tt.workflow, tt.say)
			}
			if tt.workflow == engine.Blocked && found[watches].BlockedBy != database {
				t.Errorf("it waits for %q", found[watches].BlockedBy)
			}
		})
	}
}

func TestPulsarrReachesRadarr(t *testing.T) {
	const reach = "pulsarr/reaches-film-manager@radarr"
	entry := func(url, key string) string {
		return fmt.Sprintf(`{"id":1,"name":"Films","baseUrl":%q,"apiKey":%q,"isDefault":true,"tags":[]}`, url, key)
	}
	for i, tt := range []struct {
		name, url, key string
		status         pack.Status
		problem        string
	}{
		{"it can", "http://radarr:PORT", farKey, pack.OK, ""},
		{"on the wrong port", "http://radarr:9", farKey, pack.Broken, reach + ": Pulsarr looks for Radarr on the wrong port."},
		{"with an old key", "http://radarr:PORT", "old-key-0123456789", pack.Broken, reach + ": Pulsarr's key for Radarr is wrong."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.30.%d.%d", i+10, app) }
			rp := fake(t, at(1), 0, false, answers(farKey, arr("Radarr", nil)))
			pp := fake(t, at(2), 0, false, pulsarr(t, 200, "ok", "running", entry(strings.ReplaceAll(tt.url, "PORT", fmt.Sprint(rp)), tt.key)))
			found := world{
				ports: map[string]int{"radarr": rp, "pulsarr": pp}, keys: map[string]string{"pulsarr": pulsarrKey},
				boxes: []m{box("radarr", radarrImage, "media", at(1), "RADARR__AUTH__APIKEY="+farKey), box("pulsarr", pulsarrImage, "media", at(2))},
			}.look(t)
			if got := found[reach].Status; got != tt.status {
				t.Errorf("%s is %q, want %q", reach, got, tt.status)
			}
			if got := problemsIn(found); got != tt.problem {
				t.Errorf("got the problems %q, want %q", got, tt.problem)
			}
			for id, r := range found {
				if text := fmt.Sprintf("%+v", r); strings.Contains(text, tt.key) || strings.Contains(text, pulsarrKey) {
					t.Errorf("%s shows a key: %s", id, text)
				}
			}
		})
	}
}

// Without its database, Pulsarr doesn't work. That is one problem.
func TestPulsarrInADatabase(t *testing.T) {
	db := box("db", postgresImage, "media", "127.30.2.1")
	db["State"] = m{"Running": false}
	pp := fake(t, "127.30.2.2", 0, false, pulsarr(t, 503, "failed", "running", ""))
	found := world{
		ports: map[string]int{"pulsarr": pp}, keys: map[string]string{"pulsarr": pulsarrKey},
		boxes: []m{db, box("pulsarr", pulsarrImage, "media", "127.30.2.2", "dbType=postgres", "dbHost=db")},
	}.look(t)
	if got := problemsIn(found); got != "db/running: PostgreSQL stopped." {
		t.Errorf("got the problems %q", got)
	}
}
