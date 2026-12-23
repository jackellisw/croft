package packs_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const altmountImage = "ghcr.io/kipsilabs/altmount:latest"

// altmount answers as release 0.4.0 does. With its login on, which is usual, only
// a person who is signed in sees the providers. Its copy of SABnzbd's API acts on
// a GET, so nothing but these two calls may be made.
func altmount(t *testing.T, login bool, providers string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet || r.URL.RawQuery != "":
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
		case r.URL.Path == "/live":
			_, _ = w.Write([]byte(`{"status":"ok","timestamp":"2026-12-22T10:00:00Z"}`))
		case r.URL.Path != "/api/system/pool/metrics":
			t.Errorf("Croft asked AltMount for %s", r.URL.Path)
		case login:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"message":"Authentication required"}`))
		default:
			_, _ = w.Write([]byte(providers))
		}
	}
}

func usenetPool(providers string) string {
	return `{"success":true,"data":{"total_errors":0,"providers":[` + providers + `]}}`
}

const newsServer = `{"id":"a","host":"news.example.test","used_connections":0,"max_connections":20,"state":"active","error_count":0,"ping_ms":31}`

func TestAltMount(t *testing.T) {
	const has = "altmount/has-provider"
	for i, tt := range []struct {
		name   string
		app    http.HandlerFunc
		status pack.Status
		say    string
		notes  int
	}{
		{"it works", altmount(t, false, usenetPool(newsServer)), pack.OK, "AltMount has a usenet provider. It doesn't say whether the login works.", 0},
		{"a provider is over its limit", altmount(t, false, usenetPool(strings.Replace(newsServer, `"state"`, `"quota_exceeded":true,"state"`, 1))), pack.OK, "", 1},
		{"no provider", altmount(t, false, usenetPool("")), pack.Broken, "AltMount has no usenet provider, so its films can't play.", 0},
		{"it wants a login", altmount(t, true, ""), pack.Unknown, "AltMount shows its usenet providers only to somebody who is signed in.", 0},
		{"another shape", altmount(t, false, `{"success":true,"data":null}`), pack.Unknown, "Croft doesn't understand an answer from AltMount.", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.34.1.%d", i+1)
			port := fake(t, ip, 0, false, tt.app)
			found := world{boxes: []m{box("altmount", altmountImage, "media", ip, fmt.Sprintf("PORT=%d", port))}}.look(t)
			expect(t, found["altmount/answers"], pack.OK, "AltMount answers.")
			expect(t, found[has], tt.status, tt.say)
			if got := found[has].Notes; len(got) != tt.notes {
				t.Errorf("the notes are %q", got)
			}
		})
	}
}

func TestAltMountsMount(t *testing.T) {
	for _, tt := range []struct {
		name      string
		providers string
		state     mounts.State
		mount     pack.Status
		problem   string
	}{
		{"it works", newsServer, mounts.Live, pack.OK, ""},
		{"it is dead", newsServer, mounts.Dead, pack.Broken, "altmount/mount"},
		{"it hangs without a provider", "", mounts.Stuck, engine.Blocked, "altmount/has-provider"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			port := fake(t, "127.34.2.1", 0, false, altmount(t, false, usenetPool(tt.providers)))
			b := box("altmount", altmountImage, "media", "127.34.2.1")
			b["Mounts"] = []m{{"Source": "/zurg_mnt", "Destination": "/mnt", "Propagation": "rshared", "RW": true}}
			found := lookAtMount(t, world{ports: map[string]int{"altmount": port}, boxes: []m{b}}, tt.state)
			if got := found["altmount/mount"].Status; got != tt.mount {
				t.Errorf("the mount is %q, want %q", got, tt.mount)
			}
			if got := problemsIn(found); (got == "") != (tt.problem == "") || !strings.HasPrefix(got, tt.problem) || strings.Count(got, "altmount/") > 1 {
				t.Errorf("got the problems %q, want only %q", got, tt.problem)
			}
		})
	}
}

func TestRadarrReachesAltMount(t *testing.T) {
	const reach = "radarr/reaches-download-client@altmount"
	port := fake(t, "127.34.3.1", 0, false, altmount(t, true, ""))
	for _, tt := range []struct {
		name   string
		port   int
		status pack.Status
		say    string
	}{
		{"it can", port, pack.OK, "Radarr can reach AltMount."},
		{"on the wrong port", 9, pack.Broken, "Radarr looks for AltMount on the wrong port."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rp := fake(t, "127.34.3.2", 0, false, answers("r", arr("Radarr", client("altmount", tt.port))))
			found := world{ports: map[string]int{"altmount": port, "radarr": rp}, boxes: []m{
				box("altmount", altmountImage, "media", "127.34.3.1"), box("radarr", radarrImage, "media", "127.34.3.2", "RADARR__AUTH__APIKEY=r"),
			}}.look(t)
			expect(t, found[reach], tt.status, tt.say)
		})
	}
}
