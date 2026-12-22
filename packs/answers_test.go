package packs_test

import (
	"cmp"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// ownKey is the key that Croft uses in these tests.
const ownKey = "1111111122222222"

// These answers follow the apps' source code. The rig checks them against the real apps.
const (
	noIndexers  = `{"source":"IndexerRssCheck","type":"error","message":"No indexers available"}`
	noClient    = `{"source":"DownloadClientCheck","type":"warning","message":"No download client is available"}`
	badClient   = `{"source":"DownloadClientCheck","type":"error","message":"Unable to communicate with SABnzbd."}`
	resting     = `{"source":"DownloadClientStatusCheck","type":"error","message":"DownloadClientStatusCheckAllClientMessage"}`
	lostFolder  = `{"source":"RootFolderCheck","type":"error","message":"Missing root folder: /films"}`
	newVersion  = `{"source":"UpdateCheck","type":"warning","message":"New update is available"}`
	badDatabase = `{"source":"SqliteVersionCheck","type":"error","message":"SQLite is too old"}`
)

// goodIndexer is somewhere on the internet.
const goodIndexer = `{"name":"Good","implementation":"Newznab","enableRss":true,"enableAutomaticSearch":true,"enableInteractiveSearch":true,"fields":[{"name":"baseUrl","value":"https://indexer.example/"}]}`

// Croft reads the list itself. An app's own warning about it comes late.
func TestNoIndexers(t *testing.T) {
	off := strings.Replace(goodIndexer, `"enableRss":true`, `"enableRss":false`, 1)
	for _, tt := range []struct{ id, name, list, say string }{
		{"radarr", "Radarr", "", "Radarr has no indexers."},
		{"radarr", "Radarr", off, "Radarr has no indexer that it checks for new releases."},
		{"radarr", "Radarr", off + "," + goodIndexer, ""},
		{"sonarr", "Sonarr", "", "Sonarr has no indexers."},
		{"prowlarr", "Prowlarr", "", "Prowlarr has no indexers."},
		{"prowlarr", "Prowlarr", `{"enable":false}`, "None of Prowlarr's indexers is switched on."},
		{"prowlarr", "Prowlarr", `{"enable":false},{"enable":true}`, ""},
	} {
		replies := map[string]string{}
		for _, version := range []string{"/api/v1", "/api/v3"} {
			replies[version+"/system/status"] = `{"appName":"` + tt.name + `"}`
			replies[version+"/indexer"] = "[" + tt.list + "]"
			for _, path := range []string{"/health", "/applications", "/indexerproxy", "/rootfolder", "/downloadclient"} {
				replies[version+path] = "[]"
			}
		}
		results := check(t, tt.id, replies)
		got := results[slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/has-indexers" })]
		if want := (map[bool]pack.Status{true: pack.OK, false: pack.Broken})[tt.say == ""]; got.Status != want || tt.say != "" && got.Say != tt.say {
			t.Errorf("%s with [%s]: %s %q, want %s %q", tt.name, tt.list, got.Status, got.Say, want, tt.say)
		}
	}
}

// An app's own health warnings each land in the right check, once.
func TestHealthWarnings(t *testing.T) {
	tests := []struct {
		name, health string
		// want lists the checks that aren't plainly ok, with what they say.
		want []string
	}{
		{"none", "", nil},
		{"no indexers", noIndexers, []string{"indexers broken NAME says: No indexers available"}},
		{"no download client", noClient, []string{"download-clients ok No download client is available"}},
		{"an unreachable client", badClient, []string{"download-clients broken NAME says: Unable to communicate with SABnzbd."}},
		{"a client that is being avoided", resting, []string{"rested-clients ok It is still avoiding a download client that failed earlier. It tries again within an hour."}},
		{"a missing folder", lostFolder, []string{"used-folders ok Missing root folder: /films. This can be up to six hours old."}},
		{"small things", newVersion, []string{"other-warnings ok New update is available"}},
		{"several at once", newVersion + "," + badDatabase + "," + noIndexers, []string{"indexers broken NAME says: No indexers available", "own-warnings broken NAME says: SQLite is too old", "other-warnings ok New update is available"}},
	}
	for id, name := range map[string]string{"radarr": "Radarr", "sonarr": "Sonarr"} {
		for _, tt := range tests {
			t.Run(id+"/"+tt.name, func(t *testing.T) {
				results := check(t, id, map[string]string{
					"/api/v3/system/status":  `{"appName":"` + name + `"}`,
					"/api/v3/health":         "[" + tt.health + "]",
					"/api/v3/rootfolder":     `[{"path":"/films","accessible":true}]`,
					"/api/v3/downloadclient": "[]",
					"/api/v3/indexer":        "[" + goodIndexer + "]",
				})
				var got []string
				for _, r := range results {
					line := strings.TrimPrefix(r.ID, "app/") + " " + string(r.Status) + " "
					switch {
					case r.Status != pack.OK:
						got = append(got, line+r.Say)
					case len(r.Notes) > 0:
						got = append(got, line+strings.Join(r.Notes, " "))
					}
				}
				var want []string
				for _, line := range tt.want {
					want = append(want, strings.ReplaceAll(line, "NAME", name))
				}
				if !slices.Equal(got, want) {
					t.Errorf("got  %q\nwant %q", got, want)
				}
			})
		}
	}
}

// check runs one real pack against an app that gives fixed answers.
func check(t *testing.T, id string, answers map[string]string) []engine.Result {
	t.Helper()
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := answers[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(app.Close)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	p := all[slices.IndexFunc(all, func(p pack.Pack) bool { return p.ID == id })]
	p.Run.Ports = map[string]int{p.API.Port: app.Listener.Addr().(*net.TCPAddr).Port}

	image := cmp.Or(p.Run.Image, p.Recognise.Images[0]) // Croft can't start every app that it checks.
	container, err := json.Marshal(map[string]any{
		"Id": "app", "Name": "/app", "State": map[string]any{"Running": true},
		"Config": map[string]any{"Image": image}, "HostConfig": map[string]any{"NetworkMode": "host"},
	})
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			_, _ = w.Write([]byte("[" + string(container) + "]"))
			return
		}
		_, _ = w.Write(container)
	}))
	daemon.Listener = l
	daemon.Start()
	t.Cleanup(daemon.Close)

	report, err := engine.Check(t.Context(), engine.Config{
		Space: lotsOfRoom,
		Packs: []pack.Pack{p}, Docker: docker.New(socket), Keys: map[string]string{"app": ownKey},
		HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return report.Results
}

func lotsOfRoom(context.Context, string) (mounts.Space, mounts.State) {
	return mounts.Space{Free: 500e9, Total: 1e12}, mounts.Live
}
