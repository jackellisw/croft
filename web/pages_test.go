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
	"slices"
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
	"github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/pages"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/internal/warm"
	"github.com/jackellisw/croft/packs"
)

type object = map[string]any

const data = "/srv/media/data"

// A part is a container in a stack, with the folders that it shares.
type part struct{ name, image, folders string }

// home is a stack with a source on disk and one behind a mount.
var home = []part{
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

// finders are the apps for music and books. Only the answers about requests have them.
var finders = []part{
	{"bindery", "ghcr.io/vavallee/bindery:latest", data + ":/data:rslave"},
	{"lidarr", "lscr.io/linuxserver/lidarr:latest", data + ":/data:rslave"},
}

// containers describes a stack the way that Docker does.
func containers(stack []part) []object {
	var list []object
	for _, h := range stack {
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

// configure connects the engine to home, and to more. answers has a server for
// each app that answers, by pack. The others don't.
func configure(t *testing.T, answers map[string]http.HandlerFunc, more ...part) engine.Config {
	t.Helper()
	return configureFor(t, containers(slices.Concat(home, more)), answers)
}

// configureFor does the same for other containers.
func configureFor(t *testing.T, list []object, answers map[string]http.HandlerFunc) engine.Config {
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
		Packs: all, Docker: docker.New(serveDocker(t, list)),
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
// number at TMDB, with when they were added.
var library = []struct {
	title string
	year  int
	added string
	// at is how far it got.
	at string
}{
	{"Elephants Dream", 2006, "2026-12-19T17:51:00Z", "shown"},
	{"Big Buck Bunny", 2008, "2026-12-21T09:30:00Z", "wanted"},
	{"Sintel", 2010, "2026-12-20T20:14:00Z", "shown"},
	{"Tears of Steel", 2012, "2026-12-21T07:52:00Z", "saved"},
	{"Cosmos Laundromat", 2015, "2026-12-20T22:40:00Z", "failed"},
	{"Agent 327: Operation Barbershop", 2017, "2026-12-19T18:20:00Z", "shown"},
	{"Spring", 2019, "2026-12-19T17:58:00Z", "shown"},
	{"Coffee Run", 2020, "2026-12-19T18:01:00Z", "shown"},
	{"Sprite Fright", 2021, "2026-12-19T18:05:00Z", "shown"},
}

// shows is what the series manager in home knows. left is how much of each
// download is still to come, by the number of the episode.
var shows = []struct {
	title    string
	year     int
	added    string
	episodes []string
	here     int
	left     map[int]int
}{
	{"Pioneer One", 2010, "2026-12-20T20:10:00Z", []string{"Earthfall", "The Man From Mars", "Alone in the Night", "Triangular Diplomacy", "Sea Change", "War of the World"}, 4, map[int]int{6: 38}},
	{"Caminandes", 2013, "2026-12-21T18:30:00Z", []string{"Llama Drama", "Gran Dillama", "Llamigos"}, 0, map[int]int{1: 60, 2: 60, 3: 60}},
}

func serve(answers map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := answers[r.URL.Path]
		if pick, yes := body.(func(*http.Request) any); yes {
			body = pick(r)
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}
}

// films are the answers about the library: from the film manager, from the media
// server, and the requests.
func films() (known, queue, played, asked []object, numbers map[string]object) {
	numbers = map[string]object{}
	for i, f := range library {
		number := 1000 + i
		file := object(nil)
		at := fmt.Sprintf("/data/library/films/%s (%d)/%[1]s.mkv", f.title, f.year)
		if f.at == "shown" || f.at == "saved" {
			file = object{"path": at}
		}
		if f.at == "shown" {
			played = append(played, object{"Name": f.title, "ProductionYear": f.year, "Path": strings.TrimPrefix(at, "/data"), "ProviderIds": object{"Tmdb": strconv.Itoa(number)}, "Type": "Movie"})
		}
		if f.at == "failed" {
			queue = append(queue, object{"movieId": i + 1, "status": "failed", "trackedDownloadStatus": "ok", "size": 100, "sizeleft": 0, "downloadClient": "SABnzbd", "errorMessage": "Too many parts are missing"})
		}
		known = append(known, object{"id": i + 1, "tmdbId": number, "title": f.title, "originalTitle": f.title, "alternateTitles": []object{}, "year": f.year, "monitored": true, "isAvailable": true, "added": f.added, "movieFile": file})
		asked = append(asked, object{"id": i + 1, "status": map[bool]int{true: 5, false: 2}[f.at == "shown"], "type": "movie", "media": object{"tmdbId": number}})
		numbers["/api/v1/movie/"+strconv.Itoa(number)] = object{"title": f.title, "originalTitle": f.title, "releaseDate": fmt.Sprintf("%d-05-01", f.year)}
	}
	// Nobody has approved this one, so only Seerr knows it.
	asked = append(asked, object{"id": 99, "status": 1, "type": "movie", "media": object{"tmdbId": 2000}})
	numbers["/api/v1/movie/2000"] = object{"title": "Charge", "originalTitle": "Charge", "releaseDate": "2022-12-14"}
	return known, queue, played, asked, numbers
}

// tv are the same answers about the shows, with the episodes of each one by its number.
func tv() (known, queue, played, asked []object, episodes map[string][]object) {
	episodes = map[string][]object{}
	for i, s := range shows {
		id, number := i+1, 3000+i
		known = append(known, object{"id": id, "tvdbId": number, "title": s.title, "alternateTitles": []object{}, "year": s.year, "monitored": true, "status": "ended", "added": s.added, "statistics": object{"episodeFileCount": s.here, "episodeCount": len(s.episodes)}})
		asked = append(asked, object{"id": 50 + i, "status": 2, "type": "tv", "media": object{"tmdbId": number, "tvdbId": number}})
		if s.here > 0 {
			played = append(played, object{"Name": s.title, "ProductionYear": s.year, "ProviderIds": object{"Tvdb": strconv.Itoa(number)}, "Type": "Series"})
		}
		for n, name := range s.episodes {
			n++
			one := object{"id": 100*id + n, "seasonNumber": 1, "episodeNumber": n, "title": name, "airDateUtc": fmt.Sprintf("%d-06-%02dT00:00:00Z", s.year, n), "monitored": true, "hasFile": n <= s.here}
			if n <= s.here {
				one["episodeFile"] = object{"path": fmt.Sprintf("/data/library/tv/%s/S01E%02d.mkv", s.title, n)}
			}
			episodes[strconv.Itoa(id)] = append(episodes[strconv.Itoa(id)], one)
			if left := s.left[n]; left > 0 {
				queue = append(queue, object{"seriesId": id, "episodeId": 100*id + n, "episodeHasFile": false, "status": "downloading", "trackedDownloadStatus": "ok", "size": 100, "sizeleft": left, "downloadClient": "SABnzbd"})
			}
		}
	}
	return known, queue, played, asked, episodes
}

// albums is Lidarr's list. Nobody wants the last one, so the page leaves it out.
func albums() (known []object) {
	for i, a := range []struct {
		title        string
		year         int
		wanted       bool
		tracks, here int
	}{{"Ghosts I-IV", 2008, true, 36, 0}, {"The Slip", 2008, true, 10, 10}, {"Year Zero", 2007, false, 16, 0}} {
		known = append(known, object{
			"id": i + 1, "title": a.title, "foreignAlbumId": fmt.Sprintf("group-%d", i), "monitored": a.wanted, "releaseDate": fmt.Sprintf("%d-05-05T00:00:00Z", a.year),
			"artist": object{"artistName": "Nine Inch Nails", "monitored": true}, "statistics": object{"trackCount": a.tracks, "trackFileCount": a.here},
		})
	}
	return known
}

// homeAnswers are the apps in home that an item goes through. sabnzbd is the port of the download client.
func homeAnswers(sabnzbd *int) map[string]http.HandlerFunc {
	none := []object{}
	movies, loading, playsFilms, askedFilms, numbers := films()
	series, coming, playsTV, askedTV, episodes := tv()
	seerr := map[string]any{
		"/api/v1/settings/public": object{"initialized": true}, "/api/v1/settings/radarr": none, "/api/v1/settings/sonarr": none,
		"/api/v1/settings/jellyfin": object{"ip": "", "port": 8096},
		"/api/v1/request": func(r *http.Request) any {
			return object{"results": map[string][]object{"movie": askedFilms, "tv": askedTV}[r.URL.Query().Get("mediaType")]}
		},
	}
	for path, about := range numbers {
		seerr[path] = about
	}
	finder := func(name, folder, health string, more map[string]any) http.HandlerFunc {
		said := none
		if health != "" {
			said = []object{{"source": "IndexerLongTermStatusCheck", "type": "error", "message": health}}
		}
		answers := map[string]any{
			"/api/v3/system/status": object{"appName": name}, "/api/v3/rootfolder": []object{{"path": folder, "accessible": true}}, "/api/v3/health": said,
			"/api/v3/downloadclient": []object{{"name": "SABnzbd", "enable": true, "fields": []object{{"name": "host", "value": "sabnzbd"}, {"name": "port", "value": sabnzbd}}}},
			"/api/v3/indexer":        []object{{"name": "NZB One", "implementation": "Newznab", "enableRss": true, "enableAutomaticSearch": true, "enableInteractiveSearch": true, "fields": []object{{"name": "baseUrl", "value": "https://indexer.example/"}}}},
		}
		for path, answer := range more {
			answers[path] = answer
		}
		return serve(answers)
	}
	book := object{"items": []object{{
		"id": 1, "foreignBookId": "OL450125W", "title": "Frankenstein", "releaseDate": "1818-01-01T00:00:00Z", "monitored": true, "status": "wanted", "mediaType": "ebook",
		"createdAt": "2026-12-20T18:30:00Z", "author": object{"authorName": "Mary Shelley"},
	}}}
	return map[string]http.HandlerFunc{
		"lidarr": serve(map[string]any{
			"/api/v1/system/status": object{"appName": "Lidarr"}, "/api/v1/health": none, "/api/v1/rootfolder": []object{{"path": "/data/library/music", "accessible": true}},
			"/api/v1/downloadclient": none, "/api/v1/indexer": []object{{"name": "NZB One", "implementation": "Newznab", "enableRss": true}}, "/api/v1/album": albums(), "/api/v1/queue/details": none,
		}),
		"bindery": serve(map[string]any{
			"/api/v1/health": object{"status": "ok"}, "/api/v1/downloadclient": []object{{"name": "SABnzbd", "enabled": true, "host": "sabnzbd", "port": sabnzbd, "health": object{"status": "ok"}}},
			"/api/v1/system/health": object{"checks": none}, "/api/v1/wanted/missing": book, "/api/v1/book": book,
			"/api/queue": object{"records": []object{{"bookId": 1, "status": "failed", "trackedDownloadStatus": "error", "size": 100, "sizeleft": 0, "downloadClient": "SABnzbd"}}},
		}),
		"seerr":   serve(seerr),
		"sabnzbd": serve(map[string]any{"/api": object{"version": "4.5.5"}}),
		"radarr": finder("Radarr", "/data/library/films", "All indexers are unavailable due to failures for more than 6 hours",
			map[string]any{"/api/v3/queue/details": loading, "/api/v3/movie": movies}),
		"sonarr": finder("Sonarr", "/data/library/tv", "", map[string]any{
			"/api/v3/queue/details": coming, "/api/v3/series": series,
			"/api/v3/episode": func(r *http.Request) any { return episodes[r.URL.Query().Get("seriesId")] },
		}),
		"jellyfin": serve(map[string]any{
			"/System/Info/Public": object{"ProductName": "Jellyfin Server"}, "/Library/VirtualFolders": []object{{"Name": "Films", "Locations": []string{"/library/films"}}},
			"/Items": func(r *http.Request) any {
				return object{"Items": map[string][]object{"Movie": playsFilms, "Series": playsTV}[r.URL.Query().Get("IncludeItemTypes")]}
			},
		}),
	}
}

func requestPages(t *testing.T) pages.Pages {
	t.Helper()
	sabnzbd := 0
	cfg := configure(t, homeAnswers(&sabnzbd), finders...)
	for _, p := range cfg.Packs {
		if p.ID == "sabnzbd" {
			sabnzbd = p.Run.Ports[p.API.Port]
		}
	}
	cfg.Keys = map[string]string{"jellyfin": "a-key-that-was-typed", "bindery": "a-key-that-was-typed"}
	return pages.Pages{Configure: func() (engine.Config, error) { return cfg, nil }}
}

func TestRequestsAnswer(t *testing.T) {
	answer, err := requestPages(t).Requests(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "requests", answer)
}

func TestRequestAnswers(t *testing.T) {
	p := requestPages(t)
	for name, title := range map[string]string{
		"request-ready": "Sintel", "request-stuck": "Big Buck Bunny (2008)", "request-failed": "Cosmos Laundromat", "request-series": "Pioneer One", "request-approval": "Charge",
		"request-album": "Ghosts I-IV", "request-book": "Frankenstein",
	} {
		answer, err := p.Request(t.Context(), "", title)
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

// These numbers are made up for the page's tests. Nobody measured them, and
// none of them may ever get into internal/pages/reference.yaml.
func TestPerformanceAnswers(t *testing.T) {
	const ms = time.Millisecond
	at := time.Date(2026, 12, 20, 20, 5, 0, 0, time.UTC)
	speed := pages.SpeedTest{Speed: engine.Speed{
		At: at, Container: "jellyfin", App: "Jellyfin", Film: "Sintel (2010)", Place: "rclone", Behind: []string{"rclone", "InfiniDysk"},
		First: 1110 * ms, Later: 830 * ms, Skip: 2420 * ms, Slowest: 3100 * ms, Mount: 640 * ms, Mbit: 870, Read: 268959744,
		Notes: []string{"Croft can't tell whether it was quiet before the test. After a quiet time, a start can take longer."},
	}}
	failed := pages.SpeedTest{Speed: engine.Speed{At: at.Add(time.Hour), Container: "jellyfin"}, Problem: "Jellyfin couldn't read Sintel (2010). It took too long to answer."}
	play := func(device, title string, way engine.Manner, why ...string) pages.Played {
		return pages.Played{Play: engine.Play{Container: "jellyfin", App: "Jellyfin", Device: device, Title: title, Way: way, Why: why}, At: at}
	}
	plays := []pages.Played{
		play("Living room TV", "Sintel (2010)", engine.Direct),
		play("Phone", "Big Buck Bunny (2008)", engine.Direct),
		play("Bedroom TV", "Tears of Steel (2012)", engine.Converted, "It can't show these subtitles"),
		play("Old tablet", "Spring (2019)", engine.CantTell),
	}
	reference, err := pages.ReadReference([]byte("machine: Test machine\nstart_ms: 900\nskip_ms: 800\nfetch: 940\nmeasured: 2026-12-20\nhow: made up for this test\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := configure(t, nil)
	tuned := tunedHome{preset: "balanced"}
	for name, tt := range map[string]struct {
		tests     []pages.SpeedTest
		plays     []pages.Played
		reference *pages.Reference
		home      *tunedHome
	}{
		"performance-untested": {},
		"performance":          {tests: []pages.SpeedTest{speed}, plays: plays, home: &tuned},
		"performance-failed":   {tests: []pages.SpeedTest{failed}, plays: plays},
		"performance-compared": {tests: []pages.SpeedTest{speed}, plays: plays[:2], reference: reference},
		"performance-custom":   {home: &tunedHome{preset: "max_playback", readAhead: 256, pictures: true}},
		"performance-unseen":   {home: &tunedHome{preset: "balanced", silent: true}},
		"performance-locked":   {home: &tunedHome{preset: "max_playback", locked: true}},
	} {
		answer, err := pages.Pages{
			Configure: func() (engine.Config, error) { return cfg, nil },
			Tests:     func(context.Context) ([]pages.SpeedTest, error) { return tt.tests, nil },
			Plays:     func(context.Context) ([]pages.Played, error) { return tt.plays, nil },
			Reference: tt.reference,
			Speeds: func(context.Context) (engine.Speeds, error) {
				if tt.home == nil {
					return engine.Speeds{}, nil
				}
				return tt.home.speeds(t), nil
			},
			Machine: func(disks []string) machine.Machine {
				if len(disks) != 1 || disks[0] != "8:1" {
					t.Errorf("asked about the disks %q", disks)
				}
				return machine.Machine{Processor: "AMD Ryzen 5 5500U, 6 cores", Memory: "12 GB", Disk: "NVMe", Network: machine.Network{Speed: 1000, Port: 2500}}
			},
		}.Performance(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		compare(t, name, answer)
	}
}

// warming is a warm up that somebody else thought of.
type warming struct {
	pages.Warmer
	status warm.Status
}

func (w warming) Status(context.Context) (warm.Status, error) { return w.status, nil }

func TestWarmAnswers(t *testing.T) {
	now := time.Now()
	film := func(title string, why warm.Reason, at time.Duration, warmed time.Time) warm.Film {
		return warm.Film{Upcoming: engine.Upcoming{Container: "jellyfin", ID: title, Title: title, At: at}, Reason: why, Warmed: warmed}
	}
	films := []warm.Film{
		film("Pioneer One S1 E4", warm.Next, 0, now),
		film("Sintel (2010)", warm.Stopped, 6*time.Minute+12*time.Second, now),
		film("Spring (2019)", warm.Arrived, 0, time.Time{}),
	}
	for name, s := range map[string]warm.Status{
		"warm-off":    {Streams: true},
		"warm":        {Streams: true, On: true, Used: 2e8, Films: films},
		"warm-limit":  {Streams: true, On: true, Used: 1.1e9, Limit: 1e9, Full: true, Films: films[2:]},
		"warm-blind":  {Streams: true, On: true, Blind: true, Limit: 5e9, Films: films[2:]},
		"warm-cant":   {Streams: true, Cant: "rclone and InfiniDysk 1.x keep nothing of what was read"},
		"warm-nobody": {},
	} {
		answer, err := pages.Pages{Warmer: warming{status: s}}.Warm(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		compare(t, name, answer)
	}
}
