package packs_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// These answers follow the apps' source code. The rig checks the calls against the real apps.
const (
	// A film in Radarr, without most of what Croft doesn't read. More goes at the end.
	sintel = `{"id":7,"title":"Sintel","originalTitle":"Sintel","alternateTitles":[{"sourceType":"tmdb","movieMetadataId":7,"title":"Durian","id":1}],
		"status":"released","year":2010,"hasFile":false,"path":"/films/Sintel (2010)","monitored":true,"isAvailable":true,"tmdbId":45745`
	sintelFile = `,"movieFile":{"movieId":7,"relativePath":"Sintel (2010).mkv","path":"/films/Sintel (2010)/Sintel (2010).mkv","size":1,"id":3}`
	queued     = `"movieId":7,"title":"Sintel.2010.720p","size":10,"protocol":"torrent","downloadClient":"qBittorrent","id":1`
	// The download of another film never counts.
	another = `{"movieId":8,"title":"Other.2011.720p","size":10,"sizeleft":0,"id":2,"status":"failed","errorMessage":"Not about this film"}`
)

// request is an entry in Seerr's list. Its status is a number.
func request(status string) string {
	return `{"pageInfo":{"pages":1,"pageSize":1000,"results":1,"page":1},"results":[{"id":1,"status":` + status + `,"type":"movie","is4k":false,"media":{"id":1,"mediaType":"movie","tmdbId":45745,"status":3}}]}`
}

func TestTraceWithRealPacks(t *testing.T) {
	const jellyfinHasIt = `{"Items":[{"Name":"Sintel","OriginalTitle":"Sintel","Id":"abc","Path":"/films/Sintel (2010)/Sintel (2010).mkv","ProductionYear":2010,"ProviderIds":{"Tmdb":"45745","Imdb":"tt1727587"},"Type":"Movie"}],"TotalRecordCount":1,"StartIndex":0}`
	tests := []struct {
		name, title            string
		requests, films, queue string
		jellyfin               string
		status                 pack.Status
		say                    string
		quote                  string
	}{
		{name: "it plays", requests: request("5"), films: sintel + sintelFile + "}", jellyfin: jellyfinHasIt, status: pack.OK, say: "Nothing that Croft checked stops Sintel (2010) from playing in Jellyfin."},
		{name: "another title", title: "durian", films: sintel + sintelFile + "}", jellyfin: jellyfinHasIt, status: pack.OK, say: "Nothing that Croft checked stops Sintel (2010) from playing in Jellyfin."},
		{name: "not in the media server", films: sintel + sintelFile + "}", say: "Jellyfin doesn't list Sintel (2010)."},
		{name: "waiting for a yes", requests: request("1"), say: "The request for Sintel (2010) is waiting for somebody to approve it in Seerr."},
		{name: "declined", requests: request("3"), say: "Somebody declined the request for Sintel (2010) in Seerr."},
		{name: "not passed on", requests: request("4"), say: "Seerr couldn't pass on the request for Sintel (2010)."},
		{name: "not monitored", films: strings.Replace(sintel, `"monitored":true`, `"monitored":false`, 1) + "}", say: "Radarr has Sintel (2010) in its list, but isn't looking for it, because it isn't monitored."},
		{name: "not out", films: strings.Replace(sintel, `"isAvailable":true`, `"isAvailable":false`, 1) + "}", say: "Radarr isn't looking for Sintel (2010) yet, because it isn't out."},
		{name: "not found", films: sintel + "}", say: "Radarr is looking for Sintel (2010), but hasn't found a download yet."},
		{name: "delayed", films: sintel + "}", queue: `{` + queued + `,"status":"delay"}`, say: "Radarr found Sintel (2010), and waits before it downloads it, as its delay profile says."},
		{name: "no download client", films: sintel + "}", queue: `{` + queued + `,"status":"downloadClientUnavailable"}`, say: "Radarr found Sintel (2010), but couldn't give it to a download client."},
		{name: "downloading", films: sintel + "}", queue: `{` + queued + `,"status":"downloading","trackedDownloadStatus":"ok","trackedDownloadState":"downloading","statusMessages":[]}`, say: "Sintel (2010) is downloading now."},
		{name: "paused", films: sintel + "}", queue: `{` + queued + `,"status":"paused","trackedDownloadStatus":"ok","trackedDownloadState":"downloading","statusMessages":[]}`, say: "The download of Sintel (2010) is paused."},
		{
			name: "stalled", films: sintel + "}", queue: `{` + queued + `,"status":"warning","trackedDownloadStatus":"ok","trackedDownloadState":"downloading","statusMessages":[],"errorMessage":"The download is stalled with no connections"}`,
			say: "The download of Sintel (2010) has a problem.", quote: "Radarr says: The download is stalled with no connections",
		},
		{
			name: "stuck", films: sintel + "}", queue: `{` + queued + `,"status":"completed","trackedDownloadStatus":"warning","trackedDownloadState":"importBlocked","statusMessages":[{"title":"Sintel.2010.720p","messages":["No files found are eligible for import"]}]}`,
			say: "The download of Sintel (2010) is stuck in Radarr.", quote: "Radarr says: No files found are eligible for import",
		},
		{name: "unknown to all", say: "Croft found no film called “Sintel” in Seerr, Radarr or Jellyfin."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.title == "" {
				tt.title = "Sintel"
			}
			if tt.status == "" {
				tt.status = engine.Stopped
			}
			if tt.requests == "" {
				tt.requests = `{"pageInfo":{},"results":[]}`
			}
			if tt.jellyfin == "" {
				tt.jellyfin = `{"Items":[],"TotalRecordCount":0,"StartIndex":0}`
			}
			asks := seerr("[]")
			asks["/api/v1/request"] = tt.requests
			asks["/api/v1/movie/45745"] = `{"id":45745,"title":"Sintel","originalTitle":"Sintel","releaseDate":"2010-09-30"}`
			films := arr("Radarr", map[string]string{"/api/v3/movie": "[" + tt.films + "]", "/api/v3/queue/details": "[" + strings.TrimSuffix(another+","+tt.queue, ",") + "]"})
			sp := fake(t, "127.7.1.1", 0, false, answers("s", asks))
			rp := fake(t, "127.7.1.2", 0, false, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v3/queue/details" && r.URL.RawQuery != "" {
					t.Errorf("Croft asked Radarr for the downloads of %q, not for all of them once", r.URL.RawQuery)
				}
				answers("r", films)(w, r)
			})
			jp := fake(t, "127.7.1.3", 0, false, func(w http.ResponseWriter, r *http.Request) {
				if term := r.URL.Query().Get("searchTerm"); r.URL.Path == "/Items" && term != "" && !slices.Contains([]string{"Sintel", "durian", "Durian"}, term) {
					t.Errorf("Croft asked Jellyfin for %q", term)
				}
				if r.URL.Path == "/Items" && r.URL.Query().Get("searchTerm") == "durian" {
					_, _ = w.Write([]byte(`{"Items":[]}`))
					return
				}
				answers("", map[string]string{"/System/Info/Public": `{"ProductName":"Jellyfin Server"}`, "/Library/VirtualFolders": `[{"Name":"Films","Locations":["/films"]}]`, "/Items": tt.jellyfin})(w, r)
			})
			w := world{ports: map[string]int{"radarr": rp, "seerr": sp, "jellyfin": jp}, keys: map[string]string{"jellyfin": "j"}, boxes: []m{
				box("radarr", radarrImage, "media", "127.7.1.2", "RADARR__AUTH__APIKEY=r"),
				box("seerr", seerrImage, "media", "127.7.1.1", "API_KEY=s"),
				box("jellyfin", "lscr.io/linuxserver/jellyfin:latest", "media", "127.7.1.3"),
			}}
			for _, b := range w.boxes {
				b["Mounts"] = []m{{"Source": "/nowhere/films", "Destination": "/films"}}
			}
			cfg := w.config(t)
			cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
			cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
			found, err := engine.Trace(t.Context(), cfg, "", tt.title)
			if err != nil {
				t.Fatal(err)
			}
			if found.Status != tt.status || found.Say != tt.say {
				t.Errorf("got %s %q, want %s %q: %+v", found.Status, found.Say, tt.status, tt.say, found.Steps)
			}
			var quoted []string
			for _, step := range found.Steps {
				quoted = append(quoted, step.Evidence...)
			}
			if tt.quote != "" && !slices.Contains(quoted, tt.quote) {
				t.Errorf("evidence %q, want %q", quoted, tt.quote)
			}
		})
	}
}

// Two media servers can each have films that the other one lacks.
func TestTraceTwoMediaServers(t *testing.T) {
	const (
		none = `{"Items":[],"TotalRecordCount":0}`
		// Emby 4.10 answers like this, says its API document.
		has   = `{"Items":[{"Name":"Der Film","OriginalTitle":"Sintel","Id":"12","Path":"/films/Sintel (2010)/Sintel (2010).mkv","ProductionYear":2010,"ProviderIds":{"Tmdb":"45745"},"Type":"Movie"}],"TotalRecordCount":1}`
		plays = "Nothing that Croft checked stops Sintel (2010) from playing in "
	)
	tests := []struct {
		name, jellyfin, emby string
		noKey, noFolder      bool // Emby's fault.
		status               pack.Status
		say                  string
	}{
		{"only Emby has it", none, has, false, false, pack.OK, plays + "Emby."},
		{"only Jellyfin has it", has, none, false, false, pack.OK, plays + "Jellyfin."},
		{"neither has it", none, none, false, false, engine.Stopped, "Emby doesn't list Sintel (2010). Jellyfin doesn't list Sintel (2010)."},
		{"neither has it, and Emby can't see its folder", none, none, false, true, engine.Stopped, "Emby doesn't list Sintel (2010). The likely cause: Emby can't see a folder in its Films library. Jellyfin doesn't list Sintel (2010)."},
		{"neither has it, and Jellyfin's library is empty", "[]", none, false, false, engine.Stopped, "Jellyfin doesn't list Sintel (2010). The likely cause: Jellyfin has no libraries. Emby doesn't list Sintel (2010)."},
		{"Jellyfin lacks it, and Emby has no key", none, has, true, false, pack.Unknown, "Croft can't tell where Sintel (2010) stopped. Croft needs a key for Emby."},
		{"there is only Emby", "", has, false, false, pack.OK, plays + "Emby."},
		{"there is only Emby, which lacks it", "", none, false, false, engine.Stopped, "Emby doesn't list Sintel (2010)."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := world{keys: map[string]string{"jellyfin": "j", "emby": "e"}, ports: map[string]int{}}
			libraries := `[{"Name":"Films","Locations":["/films"]}]`
			if tt.jellyfin == "[]" {
				libraries, tt.jellyfin = "[]", none
			}
			if tt.noKey {
				delete(w.keys, "emby")
			}
			add := func(name, image, ip string, h http.HandlerFunc, env ...string) {
				w.ports[name] = fake(t, ip, 0, false, h)
				b := box(name, image, "media", ip, env...)
				b["Mounts"] = []m{{"Source": "/nowhere/films", "Destination": "/films"}}
				w.boxes = append(w.boxes, b)
			}
			add("radarr", radarrImage, "127.7.1.2", answers("r", arr("Radarr", map[string]string{"/api/v3/movie": "[" + sintel + sintelFile + "}]"})), "RADARR__AUTH__APIKEY=r")
			add("emby", "lscr.io/linuxserver/emby:latest", "127.7.1.4", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/System/Info/Public" && r.Header.Get("X-Emby-Token") != "e" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				answers("", map[string]string{"/System/Info/Public": `{"Version":"4.10.3.0"}`, "/Library/VirtualFolders/Query": `{"Items":[{"Name":"Films","Locations":["` + map[bool]string{false: "/films", true: "/films/gone"}[tt.noFolder] + `"]}]}`, "/Items": tt.emby})(w, r)
			})
			if tt.jellyfin != "" {
				add("jellyfin", "lscr.io/linuxserver/jellyfin:latest", "127.7.1.3", answers("", map[string]string{"/System/Info/Public": `{"ProductName":"Jellyfin Server"}`, "/Library/VirtualFolders": libraries, "/Items": tt.jellyfin}))
			}
			cfg := w.config(t)
			cfg.Probe = func(_ context.Context, path string) mounts.State {
				if path == "/nowhere/films/gone" {
					return mounts.Missing
				}
				return mounts.Live
			}
			cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
			found, err := engine.Trace(t.Context(), cfg, "", "Sintel")
			if err != nil {
				t.Fatal(err)
			}
			if found.Status != tt.status || found.Say != tt.say {
				t.Errorf("got %s %q, want %s %q: %+v", found.Status, found.Say, tt.status, tt.say, found.Steps)
			}
		})
	}
}
