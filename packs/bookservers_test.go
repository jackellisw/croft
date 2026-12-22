package packs_test

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const bookKey = "book-key"

// A shelf is an app that people read or listen to books with, as a server that
// gives fixed answers.
type shelf struct {
	pack, name, image string
	// open are the answers without a key, before and after somebody made an account.
	open, fresh map[string]string
	// list is the call for the libraries, which wants bookKey in header.
	list, header, value string
	// library is the answer with one library, and none the one without any.
	library, none string
}

var shelves = []shelf{{
	pack: "audiobookshelf", name: "Audiobookshelf", image: "ghcr.io/advplyr/audiobookshelf:latest",
	open:  map[string]string{"/status": `{"app":"audiobookshelf","serverVersion":"3.0.0","isInit":true}`},
	fresh: map[string]string{"/status": `{"app":"audiobookshelf","serverVersion":"3.0.0","isInit":false,"ConfigPath":"/config"}`},
	list:  "/api/libraries", header: "Authorization", value: "Bearer " + bookKey,
	library: `{"libraries":[{"name":"Mine","mediaType":"book","folders":[{"fullPath":"/library/mine"}]}]}`,
	none:    `{"libraries":[]}`,
}, {
	pack: "kavita", name: "Kavita", image: "lscr.io/linuxserver/kavita:latest",
	open: map[string]string{"/api/admin/exists": "true"}, fresh: map[string]string{"/api/admin/exists": "false"},
	list: "/api/library/libraries", header: "X-Api-Key", value: bookKey,
	library: `[{"id":1,"name":"Mine","type":2,"folders":["/library/mine"]}]`, none: "[]",
}, {
	pack: "komga", name: "Komga", image: "gotson/komga:latest",
	open: map[string]string{"/api/v1/claim": `{"isClaimed":true}`}, fresh: map[string]string{"/api/v1/claim": `{"isClaimed":false}`},
	list: "/api/v1/libraries", header: "X-Api-Key", value: bookKey,
	library: `[{"id":"0","name":"Mine","root":"/library/mine","unavailable":false}]`, none: "[]",
}, {
	pack: "bookorbit", name: "BookOrbit", image: "ghcr.io/bookorbit/bookorbit:latest",
	open: map[string]string{
		"/api/v1/health":            `{"status":"ok","info":{"database":{"status":"up"}},"error":{},"details":{"database":{"status":"up"}}}`,
		"/api/v1/auth/setup-status": `{"needsSetup":false,"allowRegistration":false}`,
	},
	fresh: map[string]string{
		"/api/v1/health":            `{"status":"ok","info":{"database":{"status":"up"}},"error":{},"details":{"database":{"status":"up"}}}`,
		"/api/v1/auth/setup-status": `{"needsSetup":true,"allowRegistration":true}`,
	},
	list: "/api/v1/libraries", header: "X-Api-Key", value: bookKey,
	library: `[{"id":1,"name":"Mine","folders":[{"id":1,"path":"/library/mine"}]}]`, none: "[]",
}}

// serve answers like the app. A nil open means that it answers nothing.
func (s shelf) serve(t *testing.T, ip string, open map[string]string, libraries string) int {
	t.Helper()
	return fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
		answer, ok := open[r.URL.Path]
		switch {
		case open == nil:
			w.WriteHeader(http.StatusInternalServerError)
		case ok:
			_, _ = w.Write([]byte(answer))
		case r.Method != http.MethodGet || r.URL.Path != s.list:
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		case r.Header.Get(s.header) != s.value:
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(libraries))
		}
	})
}

// Each fault that a pack can name is one problem, and none of them is about films.
func TestBookServers(t *testing.T) {
	for i, s := range shelves {
		answers, setUp, folders := "books/answers", "books/set-up", "books/library-folders"
		for _, tt := range []struct {
			name      string
			open      map[string]string
			libraries string
			key       string
			stopped   bool
			// folder is how the folder of the library is on this machine.
			folder mounts.State
			// id has status and say. Every other one is ok, waits for it, or says the same.
			id     string
			status pack.Status
			say    string
		}{
			{name: "it works", open: s.open, libraries: s.library, key: bookKey, id: folders, status: pack.OK, say: s.name + " can see its library folders."},
			{name: "it stopped", open: s.open, libraries: s.library, key: bookKey, stopped: true, id: "books/running", status: pack.Broken, say: s.name + " stopped."},
			{name: "it doesn't answer", key: bookKey, id: answers, status: pack.Broken, say: s.name + " isn't answering."},
			{name: "nobody made an account", open: s.fresh, libraries: s.library, key: bookKey, id: setUp, status: pack.Broken, say: "Nobody has made the first account in " + s.name + "."},
			{name: "there is no key", open: s.open, libraries: s.library, id: folders, status: pack.Unknown, say: "Croft needs a key for " + s.name + "."},
			{name: "the key is wrong", open: s.open, libraries: s.library, key: "old", id: folders, status: pack.Unknown, say: s.name + " didn't accept Croft's key."},
			{name: "a folder is gone", open: s.open, libraries: s.library, key: bookKey, folder: mounts.Missing, id: folders, status: pack.Broken, say: s.name + " can't see a folder in its Mine library."},
			{name: "it has no library", open: s.open, libraries: s.none, key: bookKey, id: folders, status: pack.Broken, say: s.name + " shows Croft no libraries."},
		} {
			t.Run(s.pack+"/"+tt.name, func(t *testing.T) {
				ip := fmt.Sprintf("127.7.40.%d", i+1)
				books := box("books", s.image, "media", ip)
				books["Mounts"] = []m{{"Source": "/srv/library", "Destination": "/library"}}
				if tt.stopped {
					books["State"] = m{"Running": false, "FinishedAt": time.Now().Add(-time.Hour)}
				}
				w := world{ports: map[string]int{s.pack: s.serve(t, ip, tt.open, tt.libraries)}, boxes: []m{books}}
				if tt.key != "" {
					w.keys = map[string]string{"books": tt.key}
				}
				cfg := w.config(t)
				cfg.Probe = func(_ context.Context, folder string) mounts.State {
					if folder == "/srv/library/mine" {
						return cmp.Or(tt.folder, mounts.Live)
					}
					return mounts.Live
				}
				report, err := engine.Check(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				seen := false
				for _, r := range report.Results {
					if r.ID == tt.id {
						seen = true
						expect(t, r, tt.status, tt.say)
					} else if r.Status != pack.OK && r.BlockedBy != tt.id && r.Say != tt.say {
						t.Errorf("%s is %s: %s", r.ID, r.Status, r.Say)
					}
				}
				if !seen {
					t.Errorf("Croft has no result named %s", tt.id)
				}
				if says := strings.Join(overview.Build(report, time.Now()).Headline, " "); strings.Contains(strings.ToLower(says), "film") {
					t.Errorf("Croft says %q about an app for books", says)
				}
			})
		}
	}
}

// Kavita's own image keeps its settings in another place than the one that Croft
// sets up. The key of the first account is in both.
func TestKavitaFindsItsKey(t *testing.T) {
	const ip = "127.7.41.1"
	kavita := shelves[slices.IndexFunc(shelves, func(s shelf) bool { return s.pack == "kavita" })]
	for _, tt := range []struct {
		image, config string
		found         bool
	}{
		{"lscr.io/linuxserver/kavita:latest", "/config", true},
		{"jvmilazz0/kavita:latest", "/kavita/config", true},
		{"ghcr.io/kareadita/kavita:latest", "/kavita/config", true},
		{"jvmilazz0/kavita:latest", "/config", false},
	} {
		books := box("books", tt.image, "media", ip)
		books["Mounts"] = []m{{"Source": "/srv/kavita", "Destination": tt.config}}
		w := world{ports: map[string]int{"kavita": kavita.serve(t, ip, kavita.open, kavita.none)}, files: map[string]string{"kavita": bookKey}, boxes: []m{books}}
		want := "Kavita shows Croft no libraries."
		if !tt.found {
			want = "Croft needs a key for Kavita."
		}
		if got := w.look(t)["books/library-folders"]; got.Say != want {
			t.Errorf("%s with its settings at %s: %q, want %q", tt.image, tt.config, got.Say, want)
		}
	}
}

// Komga remembers a folder that it couldn't open, and tells only an
// administrator where its folders are.
func TestKomgaLibraries(t *testing.T) {
	const ip = "127.7.42.1"
	komga := shelves[slices.IndexFunc(shelves, func(s shelf) bool { return s.pack == "komga" })]
	for _, tt := range []struct {
		name, library, id string
		status            pack.Status
		say               string
	}{
		{
			"it couldn't open the folder", strings.Replace(komga.library, "false", "true", 1),
			"books/last-scan", pack.Broken, "Komga couldn't open its Mine library at its last scan.",
		},
		{
			"the key isn't an administrator's", strings.Replace(komga.library, "/library/mine", "", 1),
			"books/library-folders", pack.Unknown, "Croft can't see every folder that Komga uses.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			books := box("books", komga.image, "media", ip)
			books["Mounts"] = []m{{"Source": "/srv/library", "Destination": "/library"}}
			w := world{ports: map[string]int{"komga": komga.serve(t, ip, komga.open, tt.library)}, keys: map[string]string{"books": bookKey}, boxes: []m{books}}
			cfg := w.config(t)
			cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
			report, err := engine.Check(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			expect(t, report.Results[slices.IndexFunc(report.Results, func(r engine.Result) bool { return r.ID == tt.id })], tt.status, tt.say)
		})
	}
}

// BookOrbit is no use without its database. Croft names the database if it knows
// the container, and else says what BookOrbit does.
func TestBookOrbitDatabase(t *testing.T) {
	const ip, down = "127.7.44.1", `{"status":"error","info":{},"error":{"database":{"status":"down","message":"no"}},"details":{"database":{"status":"down","message":"no"}}}`
	orbit := shelves[slices.IndexFunc(shelves, func(s shelf) bool { return s.pack == "bookorbit" })]
	for _, tt := range []struct {
		name    string
		env     []string
		db      bool
		stopped bool
		works   bool
		want    string
	}{
		{name: "it works", env: []string{"DATABASE_URL=", "POSTGRES_HOST=db"}, db: true, works: true},
		{name: "its database stopped", env: []string{"DATABASE_URL=", "POSTGRES_HOST=db"}, db: true, stopped: true, want: "db/running: PostgreSQL stopped."},
		{name: "a login doesn't work", env: []string{"DATABASE_URL=", "POSTGRES_HOST=db"}, db: true, want: "books/database: BookOrbit can't use its database."},
		{name: "a database that Croft can't see", env: []string{"DATABASE_URL=postgres://me:secret@far.example.test/books", "POSTGRES_HOST=postgres"}, works: true},
		{name: "a broken one that Croft can't see", env: []string{"DATABASE_URL=postgres://me:secret@far.example.test/books"}, want: "books/database: BookOrbit can't use its database."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			port := fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/health" && !tt.works {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte(down))
					return
				}
				_, _ = w.Write([]byte(cmp.Or(orbit.open[r.URL.Path], orbit.library)))
			})
			sql := quiet(t, "127.7.44.2", 0)
			books := box("books", orbit.image, "media", ip, append(tt.env, "POSTGRES_PORT="+strconv.Itoa(sql))...)
			books["Mounts"] = []m{{"Source": "/srv/library", "Destination": "/library"}}
			w := world{ports: map[string]int{"bookorbit": port, "postgresql": sql}, keys: map[string]string{"books": bookKey}, boxes: []m{books}}
			if tt.db {
				db := box("db", "pgvector/pgvector:pg18-trixie", "media", "127.7.44.2")
				if tt.stopped {
					db["State"] = m{"Running": false, "FinishedAt": time.Now().Add(-time.Hour)}
				}
				w.boxes = append(w.boxes, db)
			}
			cfg := w.config(t)
			cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
			report, err := engine.Check(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			found := map[string]engine.Result{}
			for _, r := range report.Results {
				found[r.ID] = r
				if strings.Contains(fmt.Sprintf("%+v", r), "secret") {
					t.Errorf("%s holds the login of the database", r.ID)
				}
			}
			if got := problems(found); got != tt.want {
				t.Errorf("Croft reports %q, want %q", got, tt.want)
			}
		})
	}
}

// Grimmory answers without a login only to say that it runs, and whether somebody
// made an account. For that second answer it needs its database.
func TestGrimmory(t *testing.T) {
	const ip = "127.7.45.1"
	const done, fresh = `{"status":200,"message":"Done.","data":true}`, `{"status":200,"message":"Pending.","data":false}`
	for _, tt := range []struct {
		name, health, setup string
		id                  string
		status              pack.Status
		say                 string
	}{
		{"it works", `{"status":200,"message":"Pong","data":{"status":"UP","version":"v3.7.0"}}`, done, "set-up", pack.OK, "Grimmory is set up."},
		{"nobody made an account", `{"status":200,"message":"Pong","data":{"status":"UP"}}`, fresh, "set-up", pack.Broken, "Nobody has made the first account in Grimmory."},
		{"it lost its database", `{"status":200,"message":"Pong","data":{"status":"UP"}}`, "", "set-up", pack.Unknown, "Croft didn't get an answer from Grimmory."},
		{"it doesn't answer", "", "", "answers", pack.Broken, "Grimmory isn't answering."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			port := fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
				answer := map[string]string{"/api/v1/healthcheck": tt.health, "/api/v1/setup/status": tt.setup}[r.URL.Path]
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/healthcheck" && r.URL.Path != "/api/v1/setup/status" {
					t.Errorf("Croft sent %s %s", r.Method, r.URL)
				}
				if answer == "" {
					w.WriteHeader(http.StatusInternalServerError)
				}
				_, _ = w.Write([]byte(answer))
			})
			w := world{ports: map[string]int{"grimmory": port}, boxes: []m{box("books", "ghcr.io/grimmory-tools/grimmory:latest", "media", ip)}}
			expect(t, w.look(t)["books/"+tt.id], tt.status, tt.say)
		})
	}
}

// These apps have no API. They answer everyone with a page, and Croft learns the
// rest from where that page leads.
func TestCalibreLibraries(t *testing.T) {
	for i, app := range []struct{ pack, name, image string }{
		{"calibre-web-automated", "Calibre-Web Automated", "crocodilestick/calibre-web-automated:latest"},
		{"calibre-web", "Calibre-Web", "lscr.io/linuxserver/calibre-web:latest"},
	} {
		for _, tt := range []struct {
			name string
			// leads is where the app sends a visitor. Without it, the app answers nothing.
			leads   string
			stopped bool
			want    map[string]string
		}{
			{"it works", "/login?next=%2Fadmin%2Fview", false, map[string]string{"library": app.name + " found its library."}},
			{"it has no library", "/admin/dbconfig", false, map[string]string{"library": app.name + " can't find a Calibre library."}},
			{"it doesn't answer", "", false, map[string]string{"answers": app.name + " isn't answering."}},
			{"it stopped", "/login", true, map[string]string{"running": app.name + " stopped."}},
		} {
			t.Run(app.pack+"/"+tt.name, func(t *testing.T) {
				ip := fmt.Sprintf("127.7.43.%d", i+1)
				port := fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.Method != http.MethodGet || r.URL.Path != "/login" && r.URL.Path != "/admin/view":
						t.Errorf("Croft sent %s %s", r.Method, r.URL)
					case tt.leads == "":
						w.WriteHeader(http.StatusInternalServerError)
					case r.URL.Path == "/login":
						_, _ = w.Write([]byte("<!DOCTYPE html><html><title>Login</title></html>"))
					default:
						http.Redirect(w, r, tt.leads, http.StatusFound)
					}
				})
				books := box("books", app.image, "media", ip)
				if tt.stopped {
					books["State"] = m{"Running": false, "FinishedAt": time.Now().Add(-time.Hour)}
				}
				report, err := engine.Check(t.Context(), world{ports: map[string]int{app.pack: port}, boxes: []m{books}}.config(t))
				if err != nil {
					t.Fatal(err)
				}
				broken := 0
				for _, r := range report.Results {
					if want, ok := tt.want[strings.TrimPrefix(r.ID, "books/")]; ok && r.Say != want {
						t.Errorf("%s: %q, want %q", r.ID, r.Say, want)
					}
					if r.Status == pack.Broken {
						broken++
					}
				}
				if want := map[bool]int{false: 1}[tt.name == "it works"]; broken != want {
					t.Errorf("Croft reports %d problems, want %d", broken, want)
				}
				if says := strings.Join(overview.Build(report, time.Now()).Headline, " "); strings.Contains(strings.ToLower(says), "film") {
					t.Errorf("Croft says %q about an app for books", says)
				}
			})
		}
	}
}

// readerStack reads a croft.yaml with these apps.
func readerStack(t *testing.T, apps string) (setup.Stack, []pack.Pack) {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+apps+"]\n"), all)
	if err != nil {
		t.Fatal(err)
	}
	return s, all
}

// A person can add each app to a stack that Croft built, and without it nothing
// in the plan is about books.
func TestAddBookServers(t *testing.T) {
	for _, tt := range []struct{ app, makes, finish string }{
		{"audiobookshelf", "library/audiobooks", "Open Audiobookshelf at http://localhost:13378 "},
		{"kavita", "library/books", "Open Kavita at http://localhost:5000 "},
		{"komga", "library/comics", "Open Komga at http://localhost:25600 "},
		{"calibre-web-automated", "library/books", "Open Calibre-Web Automated at http://localhost:8083 and sign in as admin "},
		{"calibre-web-automated", "downloads/books-to-add", "Open Calibre-Web Automated at http://localhost:8083 and sign in as admin "},
		{"calibre-web", "library/books", "Calibre-Web needs a library that you made with Calibre. "},
	} {
		t.Run(tt.app, func(t *testing.T) {
			old, all := readerStack(t, "jellyfin")
			text, err := old.Compose()
			if err != nil {
				t.Fatal(err)
			}
			if old, err = setup.Written(text, all); err != nil {
				t.Fatal(err)
			}
			now := setup.Now{Containers: map[string]bool{"croft-jellyfin": true}, Used: func(string) bool { return false }}
			makes := func(apps string) ([]string, []string) {
				s, _ := readerStack(t, apps)
				work, err := s.Work(&old, now)
				if err != nil {
					t.Fatal(err)
				}
				return work.Steps[0].Folders.Paths, work.Finish
			}
			folder := "/srv/media/data/" + tt.makes
			if folders, finish := makes("jellyfin, " + tt.app); !slices.Contains(folders, folder) || len(finish) != 1 || !strings.HasPrefix(finish[0], tt.finish) {
				t.Errorf("Croft makes %q, and says %q", folders, finish)
			}
			if folders, _ := makes("jellyfin"); slices.Contains(folders, folder) {
				t.Errorf("Croft makes %s for nobody", folder)
			}
		})
	}
}
