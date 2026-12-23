package packs_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const binderyImage = "ghcr.io/vavallee/bindery:v1.57.0"

// These answers follow the source of Bindery 1.57.0. The rig checks them
// against the real one.
const (
	testedClient   = `{"id":1,"name":"qBittorrent","type":"qbittorrent","host":"qbittorrent","port":8080,"apiKey":"","enabled":true,"health":{"status":"ok","message":""}}`
	untestedClient = `{"id":2,"name":"SABnzbd","type":"sabnzbd","host":"sabnzbd","port":8080,"apiKey":"","apiKeyConfigured":true,"enabled":true,"health":{"status":"unknown","message":"Bindery cannot check where sabnzbd puts completed downloads"}}`
	lockedOut      = `{"id":1,"name":"qBittorrent","type":"qbittorrent","host":"qbittorrent","port":8080,"apiKey":"","enabled":true,"health":{"status":"error","message":"qBittorrent category path check failed: login failed"}}`
)

func bindery(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/v1/health": `{"status":"ok","version":"v1.57.0"}`, "/api/v1/system/health": `{"checks":[],"passing":6,"total":6}`,
		"/api/v1/rootfolder":     `[{"id":1,"path":"/data/library/books","freeSpace":5}]`,
		"/api/v1/downloadclient": "[]", "/api/v1/indexer": `[{"id":1,"name":"Good","enabled":true}]`, "/api/v1/prowlarr": "[]",
	}
	maps.Copy(a, over)
	return a
}

// opens lets a caller without a key in at one address, as Bindery does.
func opens(path, body string, keyed http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == path {
			_, _ = w.Write([]byte(body))
			return
		}
		keyed(w, r)
	}
}

func binderySays(source, severity, message string) map[string]string {
	return map[string]string{"/api/v1/system/health": fmt.Sprintf(`{"checks":[{"source":%q,"code":"x","severity":%q,"message":%q}],"passing":5,"total":6}`, source, severity, message)}
}

// Each fault that Bindery knows about lands in one check, with its cause.
func TestBinderyFaults(t *testing.T) {
	for _, tt := range []struct {
		name  string
		over  map[string]string
		id    string
		want  pack.Status
		say   string
		notes []string
	}{
		{"no client", nil, "has-clients", pack.Broken, "Bindery has no download client.", nil},
		{"a client that is switched off", map[string]string{"/api/v1/downloadclient": `[{"id":1,"name":"SABnzbd","enabled":false}]`}, "has-clients", pack.Broken, "Bindery has no download client switched on.", nil},
		{"no indexers", map[string]string{"/api/v1/indexer": "[]"}, "has-indexers", pack.Broken, "Bindery has no indexers.", nil},
		{"indexers that are switched off", map[string]string{"/api/v1/indexer": `[{"id":1,"enabled":false}]`}, "has-indexers", pack.Broken, "None of Bindery's indexers is switched on.", nil},
		{"no folder in its settings", map[string]string{"/api/v1/rootfolder": "[]"}, "root-folders", pack.Unknown, "Bindery's settings name no library folder, so Croft can't check it.", nil},
		{"an indexer refuses it", binderySays("indexer", "error", "Indexer Good refused Bindery: wrong key"), "indexers", pack.Broken, "Bindery says: Indexer Good refused Bindery: wrong key", nil},
		{"an indexer is busy", binderySays("indexer", "warning", "Indexer Good is rate limiting Bindery"), "indexers", pack.OK, "Bindery has a warning about its indexers.", []string{"Indexer Good is rate limiting Bindery"}},
		{"downloads failed", binderySays("queue", "warning", "2 failed downloads are waiting in the queue."), "own-warnings", pack.OK, "Bindery has a warning.", []string{"2 failed downloads are waiting in the queue."}},
		{"it can't read its queue", binderySays("queue", "error", "Bindery could not read the queue to check it."), "own-warnings", pack.Broken, "Bindery says: Bindery could not read the queue to check it.", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := check(t, "bindery", bindery(tt.over))
			got := results[slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/"+tt.id })]
			expect(t, got, tt.want, tt.say)
			if !slices.Equal(got.Notes, tt.notes) {
				t.Errorf("its notes are %q, want %q", got.Notes, tt.notes)
			}
		})
	}
}

// Bindery signs in to qBittorrent to test it, and can't test SABnzbd.
func TestBinderyClients(t *testing.T) {
	for i, tt := range []struct {
		name, client string
		up           bool
		reaches      pack.Status
		says         string
		status       pack.Status
		note         bool
	}{
		{"all is well", testedClient, true, pack.OK, "Bindery reports no trouble with its download clients.", pack.OK, false},
		{"Bindery can't sign in", lockedOut, true, pack.OK, "Bindery can't use qBittorrent. It says: qBittorrent category path check failed: login failed", pack.Broken, false},
		{"Bindery can't test it", untestedClient, true, pack.OK, "Bindery reports no trouble with its download clients.", pack.OK, true},
		{"the client stopped", lockedOut, false, engine.Blocked, "", engine.Blocked, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.8.%d.%d", i+1, app) }
			id, image := "qbittorrent", qbitImage
			if tt.client == untestedClient {
				id, image = "sabnzbd", sabImage
			}
			cp := fake(t, at(1), 0, false, answers("", map[string]string{
				"/api": `{"version":"5.2.0"}`, "/api/v2/app/webapiVersion": "2.15.1", "/api/v2/transfer/info": `{"connection_status":"connected"}`, "/api/v2/torrents/info": "[]",
			}))
			bp := fake(t, at(2), 0, false, opens("/api/v1/health", `{"status":"ok"}`, answers("b", bindery(map[string]string{
				"/api/v1/downloadclient": "[" + strings.Replace(tt.client, "8080", strconv.Itoa(cp), 1) + "]",
			}))))
			peer := box(id, image, "media", at(1))
			peer["State"] = m{"Running": tt.up}
			found := world{ports: map[string]int{id: cp, "bindery": bp}, files: map[string]string{"bindery": "b"}, boxes: []m{
				peer, box("bindery", binderyImage, "media", at(2)),
			}}.look(t)
			expect(t, found["bindery/reaches-download-client@"+id], tt.reaches, "")
			got := found["bindery/download-clients"]
			expect(t, got, tt.status, tt.says)
			if (len(got.Notes) == 1) != tt.note {
				t.Errorf("its notes are %q", got.Notes)
			}
		})
	}
}

// Bindery answers a ping without a key. It refuses everything else, and Croft
// then says what it needs, not that Bindery is broken.
func TestBinderyWithoutKey(t *testing.T) {
	port := fake(t, "127.8.9.1", 0, false, opens("/api/v1/health", `{"status":"ok"}`, answers("b", bindery(nil))))
	found := world{ports: map[string]int{"bindery": port}, boxes: []m{box("bindery", binderyImage, "media", "127.8.9.1")}}.look(t)
	expect(t, found["bindery/answers"], pack.OK, "Bindery answers.")
	expect(t, found["bindery/has-clients"], pack.Unknown, "Croft needs a key for Bindery.")
}

// bookStack is a new stack that also finds books.
func bookStack(t *testing.T, app string) setup.Work {
	t.Helper()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+app+", prowlarr, sabnzbd, qbittorrent]\n"), all)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	return work
}

func composeOf(t *testing.T, work setup.Work) string {
	t.Helper()
	i := slices.IndexFunc(work.Steps, func(s engine.Step) bool { return s.File != nil && strings.Contains(s.File.Text, "services:") })
	if i < 0 {
		t.Fatal("there is no Compose file")
	}
	return work.Steps[i].File.Text
}

// Croft gives Bindery its folders, SABnzbd and Prowlarr. ready_test.go carries it out.
func TestNewStackWithBindery(t *testing.T) {
	work := bookStack(t, "bindery")
	compose := composeOf(t, work)
	for _, want := range []string{
		"BINDERY_LIBRARY_DIR: /data/library/books\n", "BINDERY_AUDIOBOOK_DIR: /data/library/audiobooks\n", "BINDERY_DOWNLOAD_DIR: /data/downloads\n",
		"user: 1000:1000\n", "- /srv/media/data:/data\n", `- "127.0.0.1:8787:8787"`,
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("%q isn't in\n%s", want, compose)
		}
	}
	var folders, others []string
	for _, step := range work.Steps {
		if step.Do != engine.Add || step.Container != "croft-bindery" {
			continue
		}
		if strings.Contains(string(step.Entry.Body), `{"path"`) {
			folders = append(folders, string(step.Entry.Body))
		} else {
			others = append(others, step.Entry.What)
		}
	}
	if want := []string{`{"path":"/data/library/books"}`, `{"path":"/data/library/audiobooks"}`}; !slices.Equal(folders, want) {
		t.Errorf("Croft adds %q, want %q", folders, want)
	}
	if want := []string{"Prowlarr", "SABnzbd", "the search sites from Prowlarr"}; !slices.Equal(others, want) {
		t.Errorf("Croft adds %q, want %q", others, want)
	}
	for _, want := range []string{"Open Bindery at http://localhost:8787 to make your login.", "Open Bindery at http://localhost:8787 to add qBittorrent in its settings."} {
		if !slices.Contains(work.Finish, want) {
			t.Errorf("%q isn't left to do: %q", want, work.Finish)
		}
	}
}

const lazyImage = "lscr.io/linuxserver/lazylibrarian:latest"

// These answers follow the source of LazyLibrarian at commit e953b36b. It answers
// everybody with HTTP status 200, and Croft calls it without a key.
const (
	noKey  = `{"Success": false, "Data": "", "Error": {"Code": 400, "Message": "Missing parameter: apikey"}}`
	apiOff = `{"Success": false, "Data": "", "Error": {"Code": 501, "Message": "API not enabled"}}`
)

// LazyLibrarian works without its API, so that is no fault. Croft never claims
// more than that it answers.
func TestLazyLibrarianAnswers(t *testing.T) {
	for _, tt := range []struct {
		name, answer string
		notes        int
	}{{"with its API", noKey, 0}, {"without its API", apiOff, 1}} {
		t.Run(tt.name, func(t *testing.T) {
			results := check(t, "lazylibrarian", map[string]string{"/api": tt.answer})
			by := map[string]engine.Result{}
			for _, r := range results {
				by[r.ID] = r
			}
			expect(t, by["app/answers"], pack.OK, "LazyLibrarian answers. Croft can't see its folders, search sites or download clients.")
			if got := by["app/open-to-others"]; got.Status != pack.OK || len(got.Notes) != tt.notes || !got.Minor {
				t.Errorf("got %s with %q", got.Status, got.Notes)
			}
		})
	}
	results := check(t, "lazylibrarian", map[string]string{"/api": `{"hello": "another app"}`})
	if got := results[slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/answers" })]; got.Status == pack.OK {
		t.Errorf("another app at that address counts as LazyLibrarian: %s", got.Say)
	}
}

const chaptarrImage = "chaptarr/chaptarr:0.9.1000"

// chaptarr is a healthy one without download clients. The answers follow the
// source of Chaptarr 0.9.1000, and the rig checks them against the real one.
func chaptarr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/v1/system/status": `{"appName":"Chaptarr","version":"0.9.1000"}`, "/api/v1/health": "[]",
		"/api/v1/rootfolder":     `[{"id":1,"name":"Books","path":"/data/library/books","folderType":2,"accessible":true}]`,
		"/api/v1/downloadclient": "[]", "/api/v1/indexer": `[{"id":1,"name":"Good","enableRss":true,"implementation":"MyAnonaMouse"}]`,
	}
	maps.Copy(a, over)
	return a
}

func chaptarrSays(source, severity, message string) map[string]string {
	return map[string]string{"/api/v1/health": fmt.Sprintf(`[{"source":%q,"type":%q,"message":%q}]`, source, severity, message)}
}

func chaptarrClient(host string, port int, enable bool) string {
	return fmt.Sprintf(`[{"id":1,"name":"SABnzbd","enable":%t,"implementation":"Sabnzbd","fields":[{"name":"host","value":%q},{"name":"port","value":%d},{"name":"apiKey","value":"********"}]}]`, enable, host, port)
}

// Each fault that Chaptarr knows about lands in one check, with its cause.
func TestChaptarrFaults(t *testing.T) {
	const metadata = "Metadata server Chaptarr is unavailable. Retrying in soon. Last error: timeout"
	for _, tt := range []struct {
		name  string
		over  map[string]string
		id    string
		want  pack.Status
		say   string
		notes []string
	}{
		{"another app answers", map[string]string{"/api/v1/system/status": `{"appName":"Readarr"}`}, "answers", pack.Broken, "Chaptarr isn't answering.", nil},
		{"no client", nil, "has-clients", pack.Broken, "Chaptarr has no download client.", nil},
		{"a client that is switched off", map[string]string{"/api/v1/downloadclient": chaptarrClient("sab", 8080, false)}, "has-clients", pack.Broken, "Chaptarr has no download client switched on.", nil},
		{"no indexers", map[string]string{"/api/v1/indexer": "[]"}, "has-indexers", pack.Broken, "Chaptarr has no indexers.", nil},
		{"indexers that are switched off", map[string]string{"/api/v1/indexer": `[{"id":1,"enableRss":false}]`}, "has-indexers", pack.Broken, "Chaptarr has no indexer that it checks for new releases.", nil},
		{"no folder", map[string]string{"/api/v1/rootfolder": "[]"}, "root-folders", pack.Broken, "Chaptarr has no library folder.", nil},
		{"a folder is gone", map[string]string{"/api/v1/rootfolder": `[{"path":"/data/library/books","accessible":false}]`}, "root-folders", pack.Broken, "Chaptarr can't open its library folder /data/library/books.", nil},
		{"every indexer fails", chaptarrSays("IndexerStatusCheck", "error", "All indexers are unavailable due to failures"), "indexers", pack.Broken, "Chaptarr says: All indexers are unavailable due to failures", nil},
		{"one indexer fails", chaptarrSays("IndexerStatusCheck", "warning", "Indexers unavailable due to failures: Good"), "indexers", pack.OK, "Chaptarr has a warning about its indexers.", []string{"Indexers unavailable due to failures: Good"}},
		{"its server for book data is down", chaptarrSays("MetadataServerCheck", "warning", metadata), "own-warnings", pack.OK, "Chaptarr has a warning.", []string{metadata}},
		{"it can't find the downloads", chaptarrSays("RemotePathMappingCheck", "error", "The folder doesn't exist"), "own-warnings", pack.Broken, "Chaptarr says: The folder doesn't exist", nil},
		{"there is an update", chaptarrSays("UpdateCheck", "warning", "New update is available"), "other-warnings", pack.OK, "Chaptarr has a warning, but it still works.", []string{"New update is available"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := check(t, "chaptarr", chaptarr(tt.over))
			got := results[slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/"+tt.id })]
			expect(t, got, tt.want, tt.say)
			if !slices.Equal(got.Notes, tt.notes) {
				t.Errorf("its notes are %q, want %q", got.Notes, tt.notes)
			}
		})
	}
}

// Chaptarr signs in to its download clients, so it knows about a wrong key. When
// a client has stopped, that is the one problem.
func TestChaptarrClients(t *testing.T) {
	const wrongKey = "Unable to communicate with SABnzbd. Error response received from SABnzbd: API Key Incorrect"
	for i, tt := range []struct {
		name, host string
		up         bool
		health     map[string]string
		link       string
		reaches    pack.Status
		says       string
		status     pack.Status
	}{
		{"all is well", "sabnzbd", true, nil, "@sabnzbd", pack.OK, "Chaptarr reports no trouble with its download clients.", pack.OK},
		{"a client that fails", "sabnzbd", true, chaptarrSays("DownloadClientCheck", "error", wrongKey), "@sabnzbd", pack.OK, "Chaptarr says: " + wrongKey, pack.Broken},
		{"the client stopped", "sabnzbd", false, chaptarrSays("DownloadClientCheck", "error", "Unable to communicate with SABnzbd."), "@sabnzbd", engine.Blocked, "", engine.Blocked},
		{"the address it starts with", "localhost", true, chaptarrSays("DownloadClientCheck", "error", "Unable to communicate with SABnzbd."), "", pack.Broken, "", engine.Blocked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.13.%d.%d", i+1, app) }
			sp := fake(t, at(1), 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
			over := map[string]string{"/api/v1/downloadclient": chaptarrClient(tt.host, sp, true)}
			maps.Copy(over, tt.health)
			cp := fake(t, at(2), 0, false, answers("c", chaptarr(over)))
			sab := box("sabnzbd", sabImage, "media", at(1))
			sab["State"] = m{"Running": tt.up}
			found := world{ports: map[string]int{"sabnzbd": sp, "chaptarr": cp}, boxes: []m{
				sab, box("chaptarr", chaptarrImage, "media", at(2), "CHAPTARR__AUTH__APIKEY=c"),
			}}.look(t)
			expect(t, found["chaptarr/reaches-download-client"+tt.link], tt.reaches, "")
			expect(t, found["chaptarr/download-clients"], tt.status, tt.says)
		})
	}

	// All that Chaptarr reports about a wrong key for SABnzbd.
	sp := fake(t, "127.13.9.1", 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
	over := chaptarrSays("DownloadClientStatusCheck", "error", "All download clients are unavailable due to failures")
	over["/api/v1/downloadclient"] = chaptarrClient("sabnzbd", sp, true)
	found := world{ports: map[string]int{"sabnzbd": sp, "chaptarr": fake(t, "127.13.9.2", 0, false, answers("c", chaptarr(over)))}, boxes: []m{
		box("sabnzbd", sabImage, "media", "127.13.9.1"), box("chaptarr", chaptarrImage, "media", "127.13.9.2", "CHAPTARR__AUTH__APIKEY=c"),
	}}.look(t)
	expect(t, found["chaptarr/rested-clients"], pack.Broken, "Chaptarr stopped using its download clients for now, because they failed.")
}

// Croft can't copy a database, so it can't undo an update of a Chaptarr that uses
// one. The second spelling is the one in Chaptarr's own README.
func TestNoUpdateOfChaptarrInADatabase(t *testing.T) {
	for env, refuses := range map[string]bool{"CHAPTARR__POSTGRES__HOST=db": true, "Chaptarr__Postgres__Host=db": true, "TZ=UTC": false} {
		b := box("app", chaptarrImage, "media", "127.13.9.1", env)
		b["Config"].(m)["Labels"] = m{"com.docker.compose.project": "media", "com.docker.compose.service": "app", "com.docker.compose.config-hash": "same", "com.docker.compose.project.config_files": "/srv/compose.yaml", "com.docker.compose.project.working_dir": "/srv"}
		cfg := world{boxes: []m{b}}.config(t)
		cfg.ReadKey = func(context.Context, string, string, pack.KeySource) (string, appkey.State) {
			return "", appkey.Missing
		}
		hash := func(context.Context, docker.Compose) (string, error) { return "", errors.New("it goes on") }
		if _, err := engine.PlanUpdate(t.Context(), cfg, hash, nil, "app", "/state/copies/app/1", nil); err == nil || strings.Contains(err.Error(), "keeps its data in a database") != refuses {
			t.Errorf("%s: got %v, want a refusal: %v", env, err, refuses)
		}
	}
}

// Croft gives Chaptarr its folders and its download clients. Without a login, a
// person adds it to Prowlarr, because their login changes its key.
func TestNewStackWithChaptarr(t *testing.T) {
	work := bookStack(t, "chaptarr")
	compose := composeOf(t, work)
	for _, want := range []string{"image: chaptarr/chaptarr:0.9.1000@sha256:", `PUID: "1000"`, "- /srv/media/data:/data\n", `- "127.0.0.1:8789:8789"`} {
		if !strings.Contains(compose, want) {
			t.Errorf("%q isn't in\n%s", want, compose)
		}
	}
	var folders []string
	for _, step := range work.Steps {
		if step.Do == engine.Add && step.Container == "croft-chaptarr" && strings.Contains(string(step.Entry.Body), `"path"`) {
			folders = append(folders, string(step.Entry.Body))
		}
		if step.Entry != nil && step.Entry.KeyOf == "croft-chaptarr" {
			t.Errorf("Croft gives away a key that is about to change: %s", step.Entry.Body)
		}
	}
	if len(folders) != 2 || !strings.Contains(folders[0], `"path":"/data/library/books"`) || !strings.Contains(folders[1], `"path":"/data/library/audiobooks"`) {
		t.Errorf("Croft adds %q, want a folder for books and one for audiobooks", folders)
	}
	if !slices.Contains(work.Finish, "Open Chaptarr at http://localhost:8789 to choose a login first, because that changes its key. Then add Chaptarr to Prowlarr as Readarr.") {
		t.Errorf("left to do: %q", work.Finish)
	}
}

func bookApp(implementation, url string) string {
	return fmt.Sprintf(`[{"name":%[1]q,"implementation":%[1]q,"syncLevel":"fullSync","fields":[{"name":"baseUrl","value":%[2]q},{"name":"apiKey","value":"********"}]}]`, implementation, url)
}

// Prowlarr names the apps that it passes search sites on to.
func TestProwlarrAndBooks(t *testing.T) {
	const direct, stray = "prowlarr/reaches-book-manager@lazylibrarian", "prowlarr/reaches-book-manager"
	const asReadarr = "prowlarr/reaches-book-manager@chaptarr"
	for i, tt := range []struct {
		name, implementation, host string
		up                         bool
		id                         string
		status                     pack.Status
		say                        string
	}{
		{"all is well", "LazyLibrarian", "lazylibrarian", true, direct, pack.OK, "Prowlarr can reach LazyLibrarian."},
		{"it stopped", "LazyLibrarian", "lazylibrarian", false, direct, engine.Blocked, ""},
		{"the address it starts with", "LazyLibrarian", "localhost", true, stray, pack.Broken, "Prowlarr looks for LazyLibrarian inside its own container."},
		{"Chaptarr goes in as Readarr", "Readarr", "chaptarr", true, asReadarr, pack.OK, "Prowlarr can reach Chaptarr."},
		{"a real Readarr", "Readarr", "readarr", true, "", "", ""},
		{"an app that Croft doesn't know", "Mylar", "mylar", true, "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.9.%d.%d", i+1, app) }
			lp := fake(t, at(1), 0, false, answers("", map[string]string{"/api": noKey}))
			cp := fake(t, at(3), lp, false, answers("c", chaptarr(nil)))
			pp := fake(t, at(2), 0, false, answers("p", map[string]string{
				"/api/v1/system/status": `{"appName":"Prowlarr"}`, "/api/v1/health": "[]", "/api/v1/indexer": `[{"enable":true}]`, "/api/v1/indexerproxy": "[]",
				"/api/v1/applications": bookApp(tt.implementation, fmt.Sprintf("http://%s:%d", tt.host, lp)),
			}))
			app := box("lazylibrarian", lazyImage, "media", at(1))
			app["State"] = m{"Running": tt.up}
			found := world{ports: map[string]int{"lazylibrarian": lp, "prowlarr": pp, "chaptarr": cp}, boxes: []m{
				app, box("chaptarr", chaptarrImage, "media", at(3), "CHAPTARR__AUTH__APIKEY=c"), box("prowlarr", "lscr.io/linuxserver/prowlarr:latest", "media", at(2), "PROWLARR__AUTH__APIKEY=p"),
			}}.look(t)
			for _, id := range []string{direct, stray, asReadarr} {
				if got, asked := found[id]; id == tt.id {
					expect(t, got, tt.status, tt.say)
				} else if asked {
					t.Errorf("%s: %s %q, want nothing", id, got.Status, got.Say)
				}
			}
		})
	}
}

// Croft gives LazyLibrarian a key, and hands it to Prowlarr. A person adds
// qBittorrent. ready_test.go adds SABnzbd.
func TestNewStackWithLazyLibrarian(t *testing.T) {
	work := bookStack(t, "lazylibrarian")
	var settings, linked string
	for _, step := range work.Steps {
		if step.File != nil && strings.HasSuffix(step.File.Path, "/config.ini") {
			settings = step.File.Text
		}
		if step.Do == engine.Add && step.Container == "croft-prowlarr" && step.Entry.KeyOf == "croft-lazylibrarian" {
			linked = string(step.Entry.Body)
		}
	}
	for _, want := range []string{"ebook_dir = /data/library/books\n", "audio_dir = /data/library/audiobooks\n", "download_dir = /data/downloads\n", "api_enabled = True\n", "nzb_downloader_sabnzbd = True\n"} {
		if !strings.Contains(settings, want) {
			t.Errorf("%q isn't in\n%s", want, settings)
		}
	}
	for _, want := range []string{`"implementation":"LazyLibrarian"`, `"http://lazylibrarian:5299"`, `"http://prowlarr:9696"`, `"value":"{peer.key}"`} {
		if !strings.Contains(linked, want) {
			t.Errorf("Prowlarr gets %s, without %s", linked, want)
		}
	}
	if !slices.Contains(work.Finish, "Open LazyLibrarian at http://localhost:5299 to choose a login. If you download with qBittorrent, add it there too.") {
		t.Errorf("left to do: %q", work.Finish)
	}
}
