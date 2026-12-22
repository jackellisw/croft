package packs_test

import (
	"net/http"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

const decypharrImage = "cy01/blackhole:latest"

// Decypharr lists each debrid service with the account that it logged in to.
// Until a login works, the account has only the name that the user gave the service.
func TestDecypharrServices(t *testing.T) {
	const (
		works = "Decypharr could log in to its debrid services when it last asked them."
		fails = "Decypharr can't log in to realdebrid. The service refuses its key, or Decypharr can't reach it."
		in    = `{"profile":{"name":"torbox","id":7,"username":"me@example.test","type":"pro"}}`
		out   = `{"profile":{"name":"realdebrid","id":0,"username":"","email":"","type":"","premium":0}}`
	)
	for _, tt := range []struct {
		name, list string
		status     pack.Status
		say        string
	}{
		{"works", in, pack.OK, works},
		{"never logged in", out, pack.Broken, fails},
		// Each film comes from one of them, so one that works doesn't make up for the other.
		{"one of two", in + "," + out, pack.Broken, fails},
		// It can also stream from usenet, and then it needs no debrid service.
		{"none", "", pack.Skipped, "Decypharr has no debrid service."},
		{"another shape", `{"name":"realdebrid"}`, pack.Unknown, "Croft doesn't understand an answer from Decypharr."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			port := fake(t, "127.7.0.11", 0, false, answers("", map[string]string{
				"/version":     `{"version":"v2.7.2","channel":"stable"}`,
				"/debug/stats": `{"debrids":[` + tt.list + `],"mount":{"enabled":true,"ready":true,"type":"dfs"}}`,
			}))
			got := world{ports: map[string]int{"decypharr": port}, boxes: []m{box("decypharr", decypharrImage, "media", "127.7.0.11")}}.look(t)
			expect(t, got["decypharr/debrid-services"], tt.status, tt.say)
		})
	}
}

// Decypharr sends a caller without a good key to its login page, and only its
// /api addresses answer 401. Its settings hold the key for the debrid service,
// so nothing but the two calls below may be made.
func TestDecypharrKey(t *testing.T) {
	const token = "decypharr-token-1" //nolint:gosec // It is made up.
	port := fake(t, "127.7.0.8", 0, false, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/version":
			_, _ = w.Write([]byte(`{"version":"v2.7.2","channel":"stable"}`))
		case r.URL.Path != "/debug/stats":
			t.Errorf("Croft asked Decypharr for %s", r.URL.Path)
		case r.Header.Get("Authorization") != "Bearer "+token:
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		default:
			_, _ = w.Write([]byte(`{"debrids":[{"profile":{"name":"realdebrid","id":1}}]}`))
		}
	})
	for _, tt := range []struct {
		name, key string
		status    pack.Status
		say       string
	}{
		{"Croft finds it", token, pack.OK, ""},
		{"Croft finds none", "", pack.Unknown, "Croft needs a key for Decypharr."},
		{"it is old", "decypharr-token-0", pack.Unknown, "Decypharr didn't accept Croft's key."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := box("decypharr", decypharrImage, "media", "127.7.0.8")
			c["Mounts"] = []m{{"Source": "/nowhere/decypharr", "Destination": "/app"}}
			got := world{ports: map[string]int{"decypharr": port}, files: map[string]string{"decypharr": tt.key}, boxes: []m{c}}.look(t)
			expect(t, got["decypharr/answers"], pack.OK, "Decypharr answers.")
			expect(t, got["decypharr/debrid-services"], tt.status, tt.say)
		})
	}
}

// Sonarr and Radarr reach Decypharr as if it were qBittorrent.
func TestRadarrReachesDecypharr(t *testing.T) {
	port := fake(t, "127.7.0.9", 0, false, answers("", map[string]string{"/version": `{"version":"v2.7.2"}`, "/debug/stats": `{"debrids":[]}`}))
	for _, tt := range []struct {
		name, network string
		port          int
		status        pack.Status
		say           string
	}{
		{"it can", "media", port, pack.OK, "Radarr can reach Decypharr."},
		{"on another network", "other", port, pack.Broken, ""},
		{"on the wrong port", "media", 9, pack.Broken, "Radarr looks for Decypharr on the wrong port."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rp := fake(t, "127.7.0.10", 0, false, answers("r", arr("Radarr", client("decypharr", tt.port))))
			got := world{ports: map[string]int{"decypharr": port, "radarr": rp}, boxes: []m{
				box("decypharr", decypharrImage, "media", "127.7.0.9"),
				box("radarr", radarrImage, tt.network, "127.7.0.10", "RADARR__AUTH__APIKEY=r"),
			}}.look(t)
			for id, r := range got {
				if r.Status == pack.Broken && id != "radarr/reaches-download-client@decypharr" && id != "radarr/reaches-download-client" {
					t.Errorf("%s is a second problem: %s", id, r.Say)
				}
			}
			r, ok := got["radarr/reaches-download-client@decypharr"]
			if !ok {
				r = got["radarr/reaches-download-client"]
			}
			expect(t, r, tt.status, tt.say)
		})
	}
}
