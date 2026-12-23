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

const (
	rivenImage = "spoked/riven:latest"
	rivenKey   = "riven-key-0123456789" //nolint:gosec // It is made up.
)

// riven answers as release 0.23.6 does. Its address for Real-Debrid asks that
// service, and one of its settings calls loads them again, so Croft must not call those.
func riven(t *testing.T, ready, services, settings string) http.HandlerFunc {
	a := map[string]string{
		"/api/v1/health":           `{"message":"` + ready + `"}`,
		"/api/v1/services":         services,
		"/api/v1/settings/get/all": settings,
	}
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/":
			_, _ = w.Write([]byte(`{"message":"Riven is running!","version":"0.23.6"}`))
		case a[r.URL.Path] == "" || r.Method != http.MethodGet || r.URL.RawQuery != "":
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		case r.Header.Get("X-Api-Key") != rivenKey:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(a[r.URL.Path]))
		}
	}
}

const (
	rivenServices = `{"overseerr":false,"scraping":true,"downloader":true,"realdebrid":true,"updater":true}`
	rivenOff      = `{"enabled":false,"url":"http://localhost:1","api_key":""}`
)

// rivenSettings is a part of Riven's settings. The rest holds more keys.
func rivenSettings(plex, prowlarr string) string {
	return fmt.Sprintf(`{"api_key":%q,"database":{"host":"postgresql+psycopg2://riven:%s@db/riven"},"downloaders":{"real_debrid":{"enabled":true,"api_key":%q}},
		"updaters":{"updater_interval":120,"plex":%s,"jellyfin":%s,"emby":%s},"content":{"overseerr":%s},"scraping":{"after_2":2.0,"prowlarr":%s,"comet":%s}}`,
		rivenKey, farKey, farKey, plex, rivenOff, rivenOff, rivenOff, prowlarr, rivenOff)
}

func TestRiven(t *testing.T) {
	const works = "riven/works"
	plain := rivenSettings(rivenOff, rivenOff)
	for i, tt := range []struct {
		name          string
		app           http.HandlerFunc
		key           string
		debrid, works pack.Status
		say           string
	}{
		{"it works", riven(t, "True", rivenServices, plain), rivenKey, pack.OK, pack.OK, "Riven is at work."},
		{"it waits for settings", riven(t, "False", rivenServices, plain), rivenKey, pack.OK, pack.Unknown, "Riven hasn't begun its work. It is still starting, or it waits for its settings."},
		{"no debrid service", riven(t, "False", strings.Replace(rivenServices, `"downloader":true`, `"downloader":false`, 1), plain), rivenKey, pack.Broken, engine.Blocked, ""},
		// A later version lists only the services themselves.
		{"it doesn't say", riven(t, "True", `{"realdebrid":false,"plex":true}`, plain), rivenKey, pack.Unknown, pack.OK, ""},
		{"Croft has no key", riven(t, "True", rivenServices, plain), "", pack.Unknown, pack.Unknown, "Croft needs a key for Riven."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.31.1.%d", i+1)
			b := box("riven", rivenImage, "media", ip)
			b["Mounts"] = []m{{"Source": "/nowhere/riven", "Destination": "/riven/data"}}
			found := world{ports: map[string]int{"riven": fake(t, ip, 0, false, tt.app)}, files: map[string]string{"riven": tt.key}, boxes: []m{b}}.look(t)
			expect(t, found["riven/answers"], pack.OK, "Riven answers.")
			expect(t, found["riven/debrid"], tt.debrid, "")
			expect(t, found[works], tt.works, tt.say)
		})
	}
}

// Riven keeps the address of each media server in its settings, in no list.
func TestRivenReachesItsApps(t *testing.T) {
	const plexReach, searchReach = "riven/reaches-media-server@plex", "riven/reaches-indexer-manager@prowlarr"
	on := func(url string) string {
		return fmt.Sprintf(`{"enabled":true,"url":%q,"token":%q,"api_key":%q}`, url, farKey, farKey)
	}
	for i, tt := range []struct {
		name, plex string
		plexIs     pack.Status
		prowlarrIs pack.Status
		change     func(plex m)
		problem    string
	}{
		{name: "it can", plex: "http://plex:PLEX", plexIs: pack.OK, prowlarrIs: pack.OK},
		{name: "on the wrong port", plex: "http://plex:9", plexIs: pack.Broken, prowlarrIs: pack.OK, problem: plexReach + ": Riven looks for Plex on the wrong port."},
		{
			name: "Plex stopped", plex: "http://plex:PLEX", plexIs: engine.Blocked, prowlarrIs: pack.OK,
			change: func(plex m) { plex["State"] = m{"Running": false} }, problem: "plex/running: Plex stopped.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.31.%d.%d", i+10, app) }
			media := fake(t, at(1), 0, false, answers("", map[string]string{"/identity": `{"MediaContainer":{"machineIdentifier":"x"}}`}))
			search := fake(t, at(2), 0, false, answers(farKey, searching(otherSite, "")))
			app := fake(t, at(3), 0, false, riven(t, "True", rivenServices, rivenSettings(
				on(strings.ReplaceAll(tt.plex, "PLEX", fmt.Sprint(media))), on(fmt.Sprintf("http://prowlarr:%d", search)))))
			plex := box("plex", plexImage, "media", at(1))
			if tt.change != nil {
				tt.change(plex)
			}
			found := world{
				ports: map[string]int{"plex": media, "prowlarr": search, "riven": app}, keys: map[string]string{"riven": rivenKey},
				boxes: []m{plex, box("prowlarr", prowlarrImage, "media", at(2), "PROWLARR__AUTH__APIKEY="+farKey), box("riven", rivenImage, "media", at(3))},
			}.look(t)
			if found[plexReach].Status != tt.plexIs || found[searchReach].Status != tt.prowlarrIs {
				t.Errorf("Plex is %q and Prowlarr %q, want %q and %q", found[plexReach].Status, found[searchReach].Status, tt.plexIs, tt.prowlarrIs)
			}
			if got := problemsIn(found); got != tt.problem {
				t.Errorf("got the problems %q, want %q", got, tt.problem)
			}
			for id, r := range found {
				if text := fmt.Sprintf("%+v", r); strings.Contains(text, farKey) || strings.Contains(text, rivenKey) {
					t.Errorf("%s shows a key: %s", id, text)
				}
			}
		})
	}
}

// The new version of Riven mounts its own films. The old one uses another app's mount.
func TestRivensMount(t *testing.T) {
	port := fake(t, "127.31.2.1", 0, false, riven(t, "True", rivenServices, rivenSettings(rivenOff, rivenOff)))
	for _, tt := range []struct {
		name, propagation string
		state             mounts.State
		status            pack.Status
	}{
		{"it works", "rshared", mounts.Live, pack.OK},
		{"it is dead", "rshared", mounts.Dead, pack.Broken},
		{"it has none", "rprivate", mounts.Live, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := box("riven", rivenImage, "media", "127.31.2.1")
			b["Mounts"] = []m{{"Source": "/zurg_mnt", "Destination": "/mount", "Propagation": tt.propagation, "RW": true}}
			found := lookAtMount(t, world{ports: map[string]int{"riven": port}, keys: map[string]string{"riven": rivenKey}, boxes: []m{b}}, tt.state)
			if got := found["riven/mount"].Status; got != tt.status {
				t.Errorf("the mount is %q, want %q", got, tt.status)
			}
		})
	}
}

const clydeImage = "godver3/clyde:dev"

// clyde answers as release 1.0.13 does. Its page for connections starts searches
// at the person's indexers, and Croft must never set that off.
func clyde(t *testing.T, login bool, status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method != http.MethodGet || r.URL.RawQuery != "":
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
		case r.URL.Path == "/site.webmanifest":
			_, _ = w.Write([]byte(`{"name":"Clyde","short_name":"Clyde","icons":[]}`))
		case r.URL.Path != "/program_operation/api/program_status":
			t.Errorf("Croft asked for %s", r.URL.Path)
		case login:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"Authentication required"}`))
		default:
			_, _ = w.Write([]byte(`{"status":"` + status + `"}`))
		}
	}
}

func TestClyde(t *testing.T) {
	for i, tt := range []struct {
		name          string
		image         string
		app           http.HandlerFunc
		answers, runs pack.Status
		say           string
	}{
		{"it works", clydeImage, clyde(t, false, "Running"), pack.OK, pack.OK, "Clyde's program is running."},
		{"under its old name", "godver3/cli_debrid:main", clyde(t, false, "Running"), pack.OK, pack.OK, ""},
		{"it is stopped", clydeImage, clyde(t, false, "Stopped"), pack.OK, pack.Broken, "Clyde's program is stopped, so it finds nothing new."},
		{"it is starting", clydeImage, clyde(t, false, "Starting"), pack.OK, pack.Unknown, "Clyde's program is just starting or stopping."},
		{"it wants a login", clydeImage, clyde(t, true, ""), pack.OK, pack.Unknown, "Clyde says whether its program runs only to somebody who is signed in."},
		{"another app is there", clydeImage, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) }, pack.Unknown, pack.Unknown, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.32.1.%d", i+1)
			port := fake(t, ip, 0, false, tt.app)
			found := world{boxes: []m{box("clyde", tt.image, "media", ip, fmt.Sprintf("CLI_DEBRID_PORT=%d", port))}}.look(t)
			expect(t, found["clyde/answers"], tt.answers, "")
			expect(t, found["clyde/runs"], tt.runs, tt.say)
		})
	}
}

// Its own mount is optional. With an app like Zurg beside it, it has none.
func TestClydesMount(t *testing.T) {
	port := fake(t, "127.32.2.1", 0, false, clyde(t, false, "Running"))
	for _, tt := range []struct {
		name, propagation string
		state             mounts.State
		status            pack.Status
	}{
		{"it works", "rshared", mounts.Live, pack.OK},
		{"it is dead", "rshared", mounts.Dead, pack.Broken},
		{"it has none", "rprivate", mounts.Live, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := box("clyde", clydeImage, "media", "127.32.2.1")
			b["Mounts"] = []m{{"Source": "/zurg_mnt", "Destination": "/mnt/clid", "Propagation": tt.propagation, "RW": true}}
			found := lookAtMount(t, world{ports: map[string]int{"clyde": port}, boxes: []m{b}}, tt.state)
			if got := found["clyde/mount"].Status; got != tt.status {
				t.Errorf("the mount is %q, want %q", got, tt.status)
			}
		})
	}
}

func TestMediastorm(t *testing.T) {
	const say = "mediastorm answers. Croft can't see whether its sources work."
	for i, tt := range []struct {
		name   string
		app    http.HandlerFunc
		status pack.Status
		say    string
	}{
		{"it works", onlyThese(t, map[string]string{"/health": `{"status":"ok"}`}), pack.OK, say},
		{"it has a fault", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, pack.Broken, "mediastorm isn't answering."},
		{"another app is there", onlyThese(t, map[string]string{"/health": `{"healthy":true}`}), pack.Unknown, "Croft doesn't understand an answer from mediastorm."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.33.1.%d", i+1)
			found := world{ports: map[string]int{"mediastorm": fake(t, ip, 0, false, tt.app)}, boxes: []m{box("mediastorm", "godver3/mediastorm:latest", "media", ip)}}.look(t)
			expect(t, found["mediastorm/answers"], tt.status, tt.say)
		})
	}
}

// mediastorm doesn't start without its database, and it stops when it can't reach
// it. What it knows of the database holds the password.
func TestMediastormStopped(t *testing.T) {
	const password = "rig-only-database" //nolint:gosec // It is made up.
	b := box("mediastorm", "godver3/mediastorm:latest", "media", "127.33.2.1", "DATABASE_URL=postgres://mediastorm:"+password+"@postgres:5432/mediastorm")
	b["State"] = m{"Running": false, "ExitCode": 1}
	found := world{boxes: []m{b}}.look(t)
	if got := problemsIn(found); got != "mediastorm/running: mediastorm stopped." {
		t.Errorf("got the problems %q", got)
	}
	if text := fmt.Sprintf("%+v", found); strings.Contains(text, password) {
		t.Error("Croft shows the password")
	}
}
