package packs_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const (
	plexImage = "lscr.io/linuxserver/plex:latest"
	plexKey   = "rig-only-plex-token"

	// Plex 1.43.6 gave these answers, without the values that Croft doesn't read.
	plexIdentity  = `{"MediaContainer":{"size":0,"apiVersion":"1.2.5","claimed":false,"machineIdentifier":"715be1a96ddfe7d6","version":"1.43.6.11212-fa660d0cd"}}`
	plexNothing   = `{"MediaContainer":{"size":0,"allowSync":false}}`
	plexLibraries = `{"MediaContainer":{"size":2,"allowSync":false,"title1":"Plex Library","Directory":[
		{"key":"1","type":"movie","title":"Films","Location":[{"id":1,"path":"/films"}]},
		{"key":"2","type":"show","title":"Shows","Location":[{"id":2,"path":"/shows"},{"id":3,"path":"/more"}]}]}}`
	plexFilm = `{"ratingKey":"1","type":"movie","title":"Sintel","year":2010,"Media":[{"id":4,"Part":[{"id":7,"key":"/library/parts/7/1797908126/file.mkv","file":"/films/Sintel (2010).mkv"}]}]`
)

func plexList(entries string) string {
	return `{"MediaContainer":{"size":1,"allowSync":false,"Metadata":[` + entries + `]}}`
}

// plex answers the way Plex does, in XML unless it is asked for JSON.
func plex(t *testing.T, over map[string]string) http.HandlerFunc {
	t.Helper()
	a := map[string]string{"/identity": plexIdentity, "/library/sections/all": plexLibraries, "/library/all": plexList(plexFilm + "}"), "/status/sessions": plexNothing}
	for path, answer := range over {
		a[path] = answer
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/identity" && r.Header.Get("X-Plex-Token") != plexKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path == "/library/parts/7/0/file" {
			w.Header().Set("Content-Range", "bytes 0-3/4")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("film"))
			return
		}
		body, ok := a[r.URL.Path]
		if !ok {
			t.Errorf("Croft asked Plex for %s", r.URL)
		}
		if r.Header.Get("Accept") != "application/json" {
			body = `<?xml version="1.0" encoding="UTF-8"?><MediaContainer size="0"/>`
		}
		_, _ = w.Write([]byte(body))
	}
}

// plexConfig is a stack with only Plex, whose token is in its settings.
func plexConfig(t *testing.T, over, files map[string]string, gone string) engine.Config {
	t.Helper()
	b := box("plex", plexImage, "media", "127.7.3.1")
	b["Mounts"] = append(b["Mounts"].([]m), m{"Source": "/nowhere/films", "Destination": "/films"}, m{"Source": "/nowhere/shows", "Destination": "/shows"}, m{"Source": "/nowhere/more", "Destination": "/more"})
	cfg := world{ports: map[string]int{"plex": fake(t, "127.7.3.1", 0, false, plex(t, over))}, files: files, boxes: []m{b}}.config(t)
	cfg.ReadMedia = true
	cfg.Probe = func(_ context.Context, folder string) mounts.State {
		if folder == gone {
			return mounts.Missing
		}
		return mounts.Live
	}
	cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
	return cfg
}

func TestPlex(t *testing.T) {
	signedIn := map[string]string{"plex": plexKey}
	nothing := map[string]string{"/library/sections/all": plexNothing, "/library/all": plexNothing}
	tests := []struct {
		name        string
		over, files map[string]string
		gone        string
		// folders and plays are a status and a sentence.
		folders, plays string
	}{
		{name: "it works", files: signedIn, folders: "ok Plex can see its library folders.", plays: "ok Plex can read Sintel."},
		{name: "a second folder of one library is gone", files: signedIn, gone: "/nowhere/more", folders: "broken Plex can't see a folder in its Shows library.", plays: "blocked Croft can't check this until another problem is fixed."},
		{name: "it has no libraries", over: nothing, files: signedIn, folders: "broken Plex has no libraries.", plays: "blocked Croft can't check this until another problem is fixed."},
		{name: "it has no films", over: map[string]string{"/library/all": plexNothing}, files: signedIn, folders: "ok Plex can see its library folders.", plays: "skipped Plex has no films or episodes yet."},
		{name: "a list is missing for no reason", over: map[string]string{"/library/all": `{"MediaContainer":{"size":3}}`}, files: signedIn, folders: "ok Plex can see its library folders.", plays: "unknown Croft doesn't understand an answer from Plex."},
		{name: "nobody signed in", folders: "unknown Croft needs a key for Plex.", plays: "unknown Croft needs a key for Plex."},
		{name: "its token is old", files: map[string]string{"plex": "an-old-plex-token"}, folders: "unknown Plex didn't accept Croft's key.", plays: "unknown Plex didn't accept Croft's key."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report, err := engine.Check(t.Context(), plexConfig(t, tt.over, tt.files, tt.gone))
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, r := range report.Results {
				got[r.ID] = string(r.Status) + " " + r.Say
				for _, text := range append(r.Evidence, r.Say) {
					if strings.Contains(text, "plex-token") {
						t.Errorf("%s shows the token: %q", r.ID, text)
					}
				}
			}
			for id, want := range map[string]string{"plex/answers": "ok Plex answers.", "plex/library-folders": tt.folders, "plex/plays-a-file": tt.plays} {
				if got[id] != want {
					t.Errorf("%s is %q, want %q", id, got[id], want)
				}
			}
		})
	}
}

func TestPlexTrace(t *testing.T) {
	const guids = `,"Guid":[{"id":"imdb://tt1727587"},{"id":"tmdb://45745"}]}`
	const plays = "Nothing that Croft checked stops Sintel (2010) from playing in Plex."
	tests := []struct{ name, films, say string }{
		{"by its number, under another name", plexList(strings.Replace(plexFilm, "Sintel", "Der Film", 1) + guids), plays},
		{"by its name, when Plex knows no number", plexList(plexFilm + "}"), plays},
		{"another film with the same name", plexList(plexFilm + strings.Replace(guids, "45745", "9", 1)), "“Sintel (2010)” can mean 2 films. Say which one, with its year."},
		{"no films at all", plexNothing, "Plex doesn't list Sintel (2010)."},
		{"no list, and Plex says that there is one", `{"MediaContainer":{"size":3}}`, "Croft can't tell where Sintel (2010) stopped. Croft doesn't understand an answer from Plex."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := world{ports: map[string]int{
				"plex":   fake(t, "127.7.3.1", 0, false, plex(t, map[string]string{"/library/all": tt.films})),
				"radarr": fake(t, "127.7.3.2", 0, false, answers("r", arr("Radarr", map[string]string{"/api/v3/movie": "[" + sintel + sintelFile + "}]"}))),
			}, files: map[string]string{"plex": plexKey}, boxes: []m{
				box("plex", plexImage, "media", "127.7.3.1"),
				box("radarr", radarrImage, "media", "127.7.3.2", "RADARR__AUTH__APIKEY=r"),
			}}
			for _, b := range w.boxes {
				b["Mounts"] = append(b["Mounts"].([]m), m{"Source": "/nowhere/films", "Destination": "/films"})
			}
			cfg := w.config(t)
			cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
			cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
			found, err := engine.Trace(t.Context(), cfg, "", "Sintel (2010)")
			if err != nil {
				t.Fatal(err)
			}
			if found.Say != tt.say {
				t.Errorf("got %q, want %q: %+v", found.Say, tt.say, found)
			}
		})
	}
}

// Nobody has to give Croft a claim token, or do anything in Plex. The person signs in
// afterwards, and the plan has everything that comes after that.
func TestSetupPlexAlone(t *testing.T) {
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: [plex]\n"), all)
	if err != nil {
		t.Fatal(err)
	}
	if details := s.Details(); len(details) != 0 {
		t.Errorf("Croft asks for %+v", details)
	}
	work, err := s.Work(nil, setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	if len(work.Finish) != 0 {
		t.Errorf("left to do: %q", work.Finish)
	}
	at := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Do == engine.ClaimApp })
	after, err := json.Marshal(work.Steps[at+1:])
	if err != nil || at < 0 || !strings.Contains(string(after), "/data/library/films") {
		t.Errorf("after step %d the plan has %s", at, after)
	}
}
