package web_test

// The answers behind the pages, from the real packs and a stack that exists
// only in this file.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/appkey"
	changes "github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/pages"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

type object = map[string]any

const data = "/srv/media/data"

// home is a stack with a source on disk and one behind a mount.
var home = []struct{ name, image, folders string }{
	{"bazarr", "lscr.io/linuxserver/bazarr:latest", data + "/library:/library"},
	{"infinidysk", "ghcr.io/infinidysk/infinidysk:latest", ""},
	{"jellyfin", "lscr.io/linuxserver/jellyfin:latest", data + "/library:/library " + data + "/streams:/streams:rslave"},
	{"prowlarr", "lscr.io/linuxserver/prowlarr:latest", ""},
	{"radarr", "lscr.io/linuxserver/radarr:latest", data + ":/data:rslave"},
	{"rclone", "rclone/rclone:latest", data + "/streams:/streams:rshared"},
	{"sabnzbd", "lscr.io/linuxserver/sabnzbd:latest", data + "/downloads:/downloads"},
	{"seerr", "ghcr.io/seerr-team/seerr:latest", "/srv/media/settings/seerr:/app/config"},
	{"sonarr", "lscr.io/linuxserver/sonarr:latest", data + ":/data:rslave"},
	{"homepage", "example.org/homepage:latest", ""},
}

// containers describes home the way that Docker does.
func containers() []object {
	var list []object
	for _, h := range home {
		mounts := []object{{"Source": "/srv/media/settings/" + h.name, "Destination": "/config", "RW": true}}
		for _, share := range strings.Fields(h.folders) {
			parts := append(strings.Split(share, ":"), "")
			mounts = append(mounts, object{"Source": parts[0], "Destination": parts[1], "Propagation": parts[2], "RW": true})
		}
		c := object{
			"Id": h.name, "Name": "/" + h.name, "State": object{"Running": true}, "Config": object{"Image": h.image},
			"HostConfig": object{"NetworkMode": "media"}, "Mounts": mounts,
			"NetworkSettings": object{"Networks": object{"media": object{"IPAddress": "127.0.0.1"}}},
		}
		if h.name == "rclone" {
			c["Args"] = []string{"mount", "usenet:", "/streams/usenet"}
		}
		list = append(list, c)
	}
	return list
}

// configure connects the engine to home. answers has a server for each app that
// answers, by pack. The others don't.
func configure(t *testing.T, answers map[string]http.HandlerFunc) engine.Config {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].Run == nil || all[i].API == nil {
			continue
		}
		port := 1 // This machine can run a real stack, with every app on its usual port.
		if h := answers[all[i].ID]; h != nil {
			server := httptest.NewServer(h)
			t.Cleanup(server.Close)
			port = server.Listener.Addr().(*net.TCPAddr).Port
		}
		all[i].Run.Ports = map[string]int{all[i].API.Port: port}
	}
	return engine.Config{
		Packs: all, Docker: docker.New(serveDocker(t, containers())),
		HostMounts: func() ([]mounts.Entry, error) {
			return []mounts.Entry{
				{Path: "/srv/media", Type: "ext4", Device: "8:1"},
				{Path: data + "/streams/usenet", Type: "fuse.rclone", Device: "0:91"},
			}, nil
		},
		ReadKey: func(_ context.Context, root, _ string, source pack.KeySource) (string, appkey.State) {
			wants := strings.ReplaceAll(strings.ToLower(source.At), "_", "")
			if !strings.HasSuffix(wants, "apikey") {
				return "", appkey.Missing
			}
			return "a-key-for-" + filepath.Base(root), appkey.Found
		},
		Probe: func(context.Context, string) mounts.State { return mounts.Live },
		Space: func(context.Context, string) (mounts.Space, mounts.State) {
			return mounts.Space{Free: 5.6e12, Total: 14.3e12}, mounts.Live
		},
		FirstLink: func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live },
		Owner:     func(context.Context, string) (mounts.Owner, mounts.State) { return mounts.Owner{}, mounts.Denied },
		SameUsers: func(int) bool { return false },
	}
}

func serveDocker(t *testing.T, list []object) string {
	t.Helper()
	mux := http.NewServeMux()
	say := func(body any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(body) }
	}
	mux.HandleFunc("GET /containers/json", say(list))
	mux.HandleFunc("GET /networks", say([]object{}))
	for _, c := range list {
		mux.HandleFunc("GET /containers/"+c["Id"].(string)+"/json", say(c))
	}
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(mux)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	return socket
}

func TestActivityAnswer(t *testing.T) {
	cfg := configure(t, nil)
	now := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	var entries []history.Entry
	add := func(at string, p changes.Plan, result history.Result, step int, say string) {
		t.Helper()
		started, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		e := history.Entry{ID: int64(len(entries) + 1), Title: p.Title, Plan: plan, Started: started, Result: result, Step: step, Say: say}
		entries = append([]history.Entry{e}, entries...)
	}
	fix := func(problem, wrong, say string, steps ...engine.Step) changes.Plan {
		p, _ := changes.For(engine.Result{ID: problem, Say: wrong, Fix: &engine.Fix{Say: say, Steps: steps}})
		return p
	}
	built := newStack(t)
	add("2026-12-19T18:05:00Z", built, history.Worked, len(built.Steps), built.Done)
	add("2026-12-20T10:20:00Z", fix("rclone/running", "The mount died because rclone stopped.", "Clear the dead mount, then start rclone again.", steps...),
		history.Failed, 1, `Step 2 of 2 didn't work. docker said "no such image".`)
	add("2026-12-20T21:03:00Z", updateOf("bazarr", "Bazarr"), history.Undone, 6, "Afterwards, something that worked was broken. Bazarr isn't answering. Croft put back how it was.")
	add("2026-12-21T08:15:00Z", fix("jellyfin/sees-mount@rclone", "Jellyfin can't see the mount, although this machine can.", "Restart it, so that it picks up the mount.",
		engine.Step{Do: engine.Restart, Container: "jellyfin"}), history.Worked, 1, "Fixed.")
	add("2026-12-21T20:42:00Z", updateOf("sonarr", "Sonarr"), history.Worked, 6, "Updated.")

	p := pages.Pages{
		Configure: func() (engine.Config, error) { return cfg, nil },
		Events:    func(context.Context) ([]api.Event, error) { return desk.Events(entries, false, now), nil },
	}
	answer, err := p.Activity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "activity", answer)
}

func TestCatalogAnswer(t *testing.T) {
	cfg := configure(t, nil)
	answer, err := pages.Pages{Configure: func() (engine.Config, error) { return cfg, nil }}.Catalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "catalog", answer)
}

func TestStorageAnswer(t *testing.T) {
	cfg := configure(t, nil)
	answer, err := pages.Pages{Configure: func() (engine.Config, error) { return cfg, nil }}.Storage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "storage", answer)
}

func TestSettingsAnswer(t *testing.T) {
	cfg := configure(t, map[string]http.HandlerFunc{
		"sonarr": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
	})
	cfg.Keys = map[string]string{"infinidysk": "a-key-that-was-typed"}
	answer, err := pages.Pages{
		Configure:   func() (engine.Config, error) { return cfg, nil },
		HasPassword: func() (bool, error) { return true, nil },
	}.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf("%+v", answer); strings.Contains(text, "a-key") {
		t.Errorf("the settings hold a key: %s", text)
	}
	compare(t, "settings", answer)
}

// library is what the film manager in home knows: Blender's open films, by their
// number at TMDB, with when they were added. Three of them have no file yet.
var library = []struct {
	title string
	year  int
	added string
	here  bool
}{
	{"Elephants Dream", 2006, "2026-12-19T17:51:00Z", true},
	{"Big Buck Bunny", 2008, "2026-12-21T09:30:00Z", false},
	{"Sintel", 2010, "2026-12-20T20:14:00Z", true},
	{"Tears of Steel", 2012, "2026-12-21T07:52:00Z", true},
	{"Cosmos Laundromat", 2015, "2026-12-20T22:40:00Z", false},
	{"Agent 327: Operation Barbershop", 2017, "2026-12-19T18:20:00Z", true},
	{"Spring", 2019, "2026-12-19T17:58:00Z", true},
	{"Coffee Run", 2020, "2026-12-19T18:01:00Z", true},
	{"Sprite Fright", 2021, "2026-12-19T18:05:00Z", true},
	{"Charge", 2022, "2026-12-21T19:10:00Z", false},
}

// homeAnswers are the apps in home that a film goes through.
func homeAnswers() map[string]http.HandlerFunc {
	var known, played, asked []object
	numbers := map[string]object{}
	for i, f := range library {
		number := 1000 + i
		file := object(nil)
		at := fmt.Sprintf("/data/library/films/%s (%d)/%[1]s.mkv", f.title, f.year)
		if f.here {
			file = object{"path": at}
			played = append(played, object{"Name": f.title, "ProductionYear": f.year, "Path": strings.TrimPrefix(at, "/data"), "ProviderIds": object{"Tmdb": strconv.Itoa(number)}, "Type": "Movie"})
		}
		known = append(known, object{"id": i + 1, "tmdbId": number, "title": f.title, "originalTitle": f.title, "alternateTitles": []object{}, "year": f.year, "monitored": true, "isAvailable": true, "added": f.added, "movieFile": file})
		asked = append(asked, object{"id": i + 1, "status": map[bool]int{true: 5, false: 2}[f.here], "type": "movie", "media": object{"tmdbId": number}})
		numbers["/api/v1/movie/"+strconv.Itoa(number)] = object{"title": f.title, "originalTitle": f.title, "releaseDate": fmt.Sprintf("%d-05-01", f.year)}
	}
	say := func(answers map[string]any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			body, ok := answers[r.URL.Path]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(body)
		}
	}
	none := []object{}
	seerr := map[string]any{
		"/api/v1/settings/public": object{"initialized": true}, "/api/v1/settings/radarr": none, "/api/v1/settings/sonarr": none,
		"/api/v1/settings/jellyfin": object{"ip": "", "port": 8096}, "/api/v1/request": object{"results": asked},
	}
	for path, about := range numbers {
		seerr[path] = about
	}
	return map[string]http.HandlerFunc{
		"seerr": say(seerr),
		"radarr": say(map[string]any{
			"/api/v3/system/status": object{"appName": "Radarr"}, "/api/v3/rootfolder": []object{{"path": "/data/library/films", "accessible": true}},
			"/api/v3/health":         []object{{"source": "IndexerLongTermStatusCheck", "type": "error", "message": "All indexers are unavailable due to failures for more than 6 hours"}},
			"/api/v3/downloadclient": none, "/api/v3/queue/details": none, "/api/v3/movie": known,
			"/api/v3/indexer": []object{{"name": "NZB One", "implementation": "Newznab", "enableRss": true, "enableAutomaticSearch": true, "enableInteractiveSearch": true, "fields": []object{{"name": "baseUrl", "value": "https://indexer.example/"}}}},
		}),
		"jellyfin": say(map[string]any{
			"/System/Info/Public": object{"ProductName": "Jellyfin Server"}, "/Library/VirtualFolders": []object{{"Name": "Films", "Locations": []string{"/library/films"}}},
			"/Items": object{"Items": played},
		}),
	}
}

func filmPages(t *testing.T) pages.Pages {
	t.Helper()
	cfg := configure(t, homeAnswers())
	cfg.Keys = map[string]string{"jellyfin": "a-key-that-was-typed"}
	return pages.Pages{Configure: func() (engine.Config, error) { return cfg, nil }}
}

func TestFilmsAnswer(t *testing.T) {
	answer, err := filmPages(t).Films(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "films", answer)
}

func TestFilmAnswers(t *testing.T) {
	p := filmPages(t)
	for name, title := range map[string]string{"film-ready": "Sintel", "film-stuck": "Big Buck Bunny (2008)"} {
		answer, err := p.Film(t.Context(), title)
		if err != nil {
			t.Fatal(err)
		}
		compare(t, name, answer)
	}
}

// newStack is the plan for a stack of a few apps.
func newStack(t *testing.T) changes.Plan {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: []string{"jellyfin", "seerr", "radarr", "prowlarr", "sabnzbd"}}, all)
	if err != nil {
		t.Fatal(err)
	}
	work, err := stack.Work(nil, setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Undo: work.Undo, Done: work.Done})
}

// updateOf is the plan for an update, with the steps that the engine plans.
func updateOf(container, app string) changes.Plan {
	compose := &docker.Compose{Project: "media", Service: container, Dir: "/srv/media", Files: []string{"/srv/media/compose.yaml"}}
	image, copies := "lscr.io/linuxserver/"+container, "/home/sam/.local/state/croft/copies/"+container+"/1/1"
	step := func(do engine.Action, more engine.Step) engine.Step {
		more.Do, more.Container = do, container
		return more
	}
	on := engine.Step{Compose: compose, Services: []string{container}}
	folder := engine.Step{Image: "sha256:1f2e", From: engine.Folder{Path: "/srv/media/settings/" + container}, To: engine.Folder{Path: copies}}
	return changes.Update(engine.Update{
		Container: container, App: app, Newest: "sha256:3d4c", Affects: []string{container},
		Steps: []engine.Step{
			step(engine.Pull, engine.Step{Image: image + "@sha256:3d4c"}), step(engine.Measure, folder), step(engine.ComposeStop, on), step(engine.Copy, folder),
			step(engine.Tag, engine.Step{Image: image + "@sha256:3d4c", Ref: image + ":latest"}), step(engine.ComposeUp, on),
		},
		Back: []engine.Return{{Step: step(engine.ComposeUp, on), From: 6}},
	}, false)
}
