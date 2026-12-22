package packs_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// pioneer is a series in Sonarr, without most of what Croft doesn't read.
func pioneer(wanted, here int) string {
	return fmt.Sprintf(`{"id":3,"title":"Pioneer One","alternateTitles":[{"title":"Pioneer 1","seasonNumber":-1}],"status":"continuing","ended":false,"year":2010,
		"path":"/tv/Pioneer One","monitored":true,"tvdbId":170551,"tmdbId":33050,"imdbId":"tt1748166","added":"2026-12-01T10:00:00Z",
		"statistics":{"seasonCount":1,"episodeFileCount":%d,"episodeCount":%d,"totalEpisodeCount":6,"sizeOnDisk":1}}`, here, wanted)
}

// episode is an entry in Sonarr's list of episodes. An episode with a file is here.
func episode(number int, title, airs string, here bool) string {
	file := ""
	if here {
		file = fmt.Sprintf(`,"episodeFile":{"id":%d,"path":"/tv/Pioneer One/S01E0%d.mkv"}`, number, number)
	}
	return fmt.Sprintf(`{"id":10%d,"seriesId":3,"seasonNumber":1,"episodeNumber":%d,"title":%q,"airDateUtc":%q,"hasFile":%v,"monitored":true%s}`, number, number, title, airs, here, file)
}

// download is an entry in Sonarr's queue for one episode of a series.
func download(series, number int, rest string) string {
	return fmt.Sprintf(`{"id":%d,"seriesId":%d,"episodeId":10%d,"episodeHasFile":false,"size":100,"sizeleft":60,"downloadClient":"qBittorrent","protocol":"torrent",%s}`, number, series, number, rest)
}

const (
	loading   = `"status":"downloading","trackedDownloadStatus":"ok","trackedDownloadState":"downloading","statusMessages":[]`
	importing = `"status":"completed","trackedDownloadStatus":"warning","trackedDownloadState":"importBlocked","statusMessages":[{"title":"x","messages":["No files found are eligible for import"]}]`
	inPlayer  = `{"Items":[{"Name":"Pioneer One","Id":"p","ProductionYear":2010,"ProviderIds":{"Tvdb":"170551"},"Type":"Series"}],"TotalRecordCount":1,"StartIndex":0}`
	noItems   = `{"Items":[],"TotalRecordCount":0,"StartIndex":0}`
	oneShow   = `{"id":2,"status":%d,"type":"tv","is4k":false,"media":{"id":2,"mediaType":"tv","tmdbId":33050,"tvdbId":170551,"status":3}}`
)

// tvStack is Seerr, Sonarr, Radarr and Jellyfin. asked counts the calls.
type tvStack struct {
	series, episodes, queue string
	requested               string // Seerr's entries about TV.
	shows                   string // Jellyfin's list of TV.

	asked *calls
}

type calls struct {
	sync.Mutex
	times map[string]int
}

func (s *tvStack) count(app string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.asked.Lock()
		s.asked.times[app+" "+r.URL.Path]++
		s.asked.Unlock()
		next(w, r)
	}
}

func (s *tvStack) config(t *testing.T) engine.Config {
	t.Helper()
	s.asked = &calls{times: map[string]int{}}
	if s.shows == "" {
		s.shows = noItems
	}
	asks := seerr("[]")
	asks["/api/v1/tv/33050"] = `{"id":33050,"name":"Pioneer One","originalName":"Pioneer One","firstAirDate":"2010-06-16"}`
	tv := arr("Sonarr", map[string]string{"/api/v3/series": "[" + s.series + "]", "/api/v3/episode": "[" + s.episodes + "]", "/api/v3/queue/details": "[" + s.queue + "]"})
	films := arr("Radarr", map[string]string{"/api/v3/movie": "[" + sintel + "}]", "/api/v3/queue/details": "[]"})
	w := world{keys: map[string]string{"jellyfin": "j"}, ports: map[string]int{
		"seerr": fake(t, "127.7.6.1", 0, false, s.count("seerr", func(w http.ResponseWriter, r *http.Request) {
			answer := maps.Clone(asks) // Croft asks for films and series at the same time.
			answer["/api/v1/request"] = `{"pageInfo":{},"results":[]}`
			if r.URL.Query().Get("mediaType") == "tv" {
				answer["/api/v1/request"] = `{"pageInfo":{},"results":[` + s.requested + `]}`
			}
			answers("s", answer)(w, r)
		})),
		"sonarr": fake(t, "127.7.6.2", 0, false, s.count("sonarr", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v3/episode" && r.URL.Query().Get("seriesId") != "3" {
				t.Errorf("Croft asked Sonarr for the episodes of %q", r.URL.RawQuery)
			}
			answers("n", tv)(w, r)
		})),
		"radarr": fake(t, "127.7.6.3", 0, false, s.count("radarr", answers("r", films))),
		"jellyfin": fake(t, "127.7.6.4", 0, false, s.count("jellyfin", func(w http.ResponseWriter, r *http.Request) {
			items := noItems
			if r.URL.Query().Get("IncludeItemTypes") == "Series" {
				items = s.shows
			}
			answers("", map[string]string{"/System/Info/Public": `{"ProductName":"Jellyfin Server"}`, "/Library/VirtualFolders": `[{"Name":"TV","Locations":["/tv"]}]`, "/Items": items})(w, r)
		})),
	}, boxes: []m{
		box("seerr", seerrImage, "media", "127.7.6.1", "API_KEY=s"),
		box("sonarr", sonarrImage, "media", "127.7.6.2", "SONARR__AUTH__APIKEY=n"),
		box("radarr", radarrImage, "media", "127.7.6.3", "RADARR__AUTH__APIKEY=r"),
		box("jellyfin", "lscr.io/linuxserver/jellyfin:latest", "media", "127.7.6.4"),
	}}
	for _, b := range w.boxes {
		b["Mounts"] = []m{{"Source": "/nowhere/tv", "Destination": "/tv"}}
	}
	cfg := w.config(t)
	cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
	cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
	return cfg
}

func TestTraceASeriesWithRealPacks(t *testing.T) {
	const (
		past, future = "2010-06-16T00:00:00Z", "2999-01-01T00:00:00Z"
		plays        = "Nothing that Croft checked stops Pioneer One (2010) from playing in Jellyfin."
	)
	first, second := episode(1, "Earthfall", past, true), episode(2, "The Man From Mars", "2010-12-14T00:00:00Z", false)
	unaired := episode(3, "Alone in the Night", future, false)
	tests := []struct {
		name    string
		stack   tvStack
		status  pack.Status
		say     string
		missing []engine.Part
	}{
		{name: "it is all there", stack: tvStack{series: pioneer(1, 1), episodes: first, shows: inPlayer}, status: pack.OK, say: plays},
		{name: "the next one hasn't aired", stack: tvStack{series: pioneer(1, 1), episodes: first + "," + unaired, shows: inPlayer}, status: pack.OK, say: plays},
		{
			name: "one is missing", stack: tvStack{series: pioneer(2, 1), episodes: first + "," + second + "," + unaired, shows: inPlayer}, status: engine.Stopped,
			say:     "1 of 2 episodes of Pioneer One (2010) is missing. Sonarr is looking for S1 E2 The Man From Mars, but hasn't found a download yet.",
			missing: []engine.Part{{Name: "S1 E2 The Man From Mars", State: pack.Stuck, Say: "Nothing found yet"}},
		},
		{
			name: "one is downloading", stack: tvStack{series: pioneer(2, 1), episodes: first + "," + second, queue: download(9, 2, importing) + "," + download(3, 2, loading), shows: inPlayer}, status: engine.Stopped,
			say:     "1 of 2 episodes of Pioneer One (2010) is missing. S1 E2 The Man From Mars is downloading now.",
			missing: []engine.Part{{Name: "S1 E2 The Man From Mars", State: pack.Waiting, Say: "Downloading, 40%"}},
		},
		{
			name: "one is stuck", stack: tvStack{series: pioneer(2, 1), episodes: first + "," + second, queue: download(3, 2, importing)}, status: engine.Stopped,
			say:     "1 of 2 episodes of Pioneer One (2010) is missing. The download of S1 E2 The Man From Mars is stuck in Sonarr.",
			missing: []engine.Part{{Name: "S1 E2 The Man From Mars", State: pack.Stuck, Say: "Stuck in Sonarr"}},
		},
		{name: "nothing has aired", stack: tvStack{series: strings.Replace(pioneer(0, 0), "continuing", "upcoming", 1), episodes: unaired}, status: engine.Stopped, say: "Sonarr isn't looking for Pioneer One (2010) yet, because it isn't out."},
		{name: "waiting for a yes", stack: tvStack{requested: fmt.Sprintf(oneShow, 1)}, status: engine.Stopped, say: "The request for Pioneer One (2010) is waiting for somebody to approve it in Seerr."},
		{name: "not in the media server", stack: tvStack{series: pioneer(1, 1), episodes: first}, status: engine.Stopped, say: "Jellyfin doesn't list Pioneer One (2010)."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			found, err := engine.Trace(t.Context(), tt.stack.config(t), "", "pioneer one")
			if err != nil {
				t.Fatal(err)
			}
			if found.Kind != pack.TV || found.Status != tt.status || found.Say != tt.say {
				t.Errorf("got %s %s %q, want %s %q: %+v", found.Kind, found.Status, found.Say, tt.status, tt.say, found.Steps)
			}
			var missing []engine.Part
			if found.Parts != nil {
				missing = found.Parts.Missing
			}
			if !slices.Equal(missing, tt.missing) {
				t.Errorf("missing %+v, want %+v", missing, tt.missing)
			}
		})
	}
}

func TestTraceWhatNoAppHas(t *testing.T) {
	stack := tvStack{}
	found, err := engine.Trace(t.Context(), stack.config(t), "", "Nobody")
	if err != nil {
		t.Fatal(err)
	}
	if want := "Croft found nothing called “Nobody” in Seerr, Sonarr, Radarr or Jellyfin."; found.Say != want || len(found.Steps) != 4 {
		t.Errorf("got %q and %d steps, want %q", found.Say, len(found.Steps), want)
	}
}

func TestRequestsWithRealPacks(t *testing.T) {
	stack := tvStack{
		series: pioneer(5, 3), queue: download(3, 2, loading), shows: inPlayer,
		requested: fmt.Sprintf(oneShow, 2) + `,{"id":4,"status":1,"type":"tv","media":{"tmdbId":1,"tvdbId":2}}`,
	}
	found, err := engine.Requests(t.Context(), stack.config(t))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, one := range found.Items {
		got = append(got, fmt.Sprintf("%s %s (%d): %s, %s", one.Kind, one.Title, one.Year, one.State, one.Say))
	}
	for _, some := range found.Unnamed {
		got = append(got, fmt.Sprintf("%s, %d without a name: %s, %s", some.Kind, some.Count, some.State, some.Say))
	}
	want := []string{"tv Pioneer One (2010): stuck, 2 episodes missing", "film Sintel (2010): stuck, Nothing found yet", "tv, 1 without a name: approval, Waits for your yes"}
	if !slices.Equal(got, want) || len(found.Why) != 0 {
		t.Errorf("got %q, want %q, and why %q", got, want, found.Why)
	}
	// Each list once, and nothing for each item. The media server and the requests have one list for each kind.
	lists := map[string]int{
		"sonarr /api/v3/series": 1, "sonarr /api/v3/queue/details": 1, "radarr /api/v3/movie": 1, "radarr /api/v3/queue/details": 1,
		"seerr /api/v1/request": 2, "jellyfin /Items": 2,
	}
	for call, times := range stack.asked.times {
		if lists[call] != times {
			t.Errorf("Croft made the call %q %d times, want %d", call, times, lists[call])
		}
	}
}
