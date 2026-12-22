//go:build rig

package rig

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var (
	bindery  = withKey("http://127.0.0.1:18787/api/v1", rigKey)
	chaptarr = withKey("http://127.0.0.1:18789/api/v1", rigKey)
)

// qBittorrent's page has a login of its own. Bindery uses that, not the API key.
const qbittorrentPassword = "rig-only-torrents"

// The apps that find books run beside the usual stack. A fault in one of them
// has one cause, and films still play.
func TestBooks(t *testing.T) {
	s := healthy(t)
	s.startBooks(t)

	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for id, say := range map[string]string{
		"rig-bindery/root-folders":                            "Bindery can open its library folders.",
		"rig-bindery/reaches-download-client@rig-sabnzbd":     "Bindery can reach SABnzbd.",
		"rig-bindery/reaches-download-client@rig-qbittorrent": "Bindery can reach qBittorrent.",
		"rig-bindery/reaches-indexer-manager@rig-prowlarr":    "Bindery can reach Prowlarr.",
		"rig-bindery/download-clients":                        "Bindery reports no trouble with its download clients.",
		"rig-bindery/has-indexers":                            "Bindery has an indexer that is switched on.",
		"rig-lazylibrarian/answers":                           "LazyLibrarian answers. Croft can't see its folders, search sites or download clients.",
		"rig-prowlarr/reaches-book-manager@rig-lazylibrarian": "Prowlarr can reach LazyLibrarian.",
		"rig-chaptarr/root-folders":                           "Chaptarr can open its library folders.",
		"rig-chaptarr/reaches-download-client@rig-sabnzbd":    "Chaptarr can reach SABnzbd.",
		"rig-chaptarr/reaches-indexer-manager@rig-prowlarr":   "Chaptarr can reach Prowlarr.",
		"rig-chaptarr/download-clients":                       "Chaptarr reports no trouble with its download clients.",
		"rig-chaptarr/indexers":                               "Chaptarr can use its indexers.",
		"rig-prowlarr/reaches-book-manager@rig-chaptarr":      "Prowlarr can reach Chaptarr.",
	} {
		if results[id].Say != say {
			t.Errorf("%s says %q, want %q", id, results[id].Say, say)
		}
	}
	if got := r.says(); code != 0 || got != "Everything Croft checked is working. That includes reading part of a real film from each source." {
		t.Errorf("Croft says %q, with exit code %d", got, code)
	}
	if t.Failed() {
		return
	}

	s.followBook(t)
	for _, f := range s.bookFaults() {
		if !t.Run(f.name, func(t *testing.T) { s.bookFault(t, f) }) {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}
}

// A bookFault has one problem, by ID. say is how its sentence starts.
type bookFault struct {
	name             string
	sabotage, repair func(*testing.T)
	problem, say     string
	waiting          []string
}

func (s *stack) bookFaults() []bookFault {
	return []bookFault{
		{
			name:     "Bindery has a wrong password for qBittorrent",
			sabotage: func(t *testing.T) { signIn(t, "wrong", "error") },
			repair:   func(t *testing.T) { signIn(t, qbittorrentPassword, "ok") },
			problem:  "rig-bindery/download-clients", say: "Bindery can't use qBittorrent. It says: ",
		},
		s.lostFolder("Bindery", "library/bindery", "Bindery can't open its library folder /library/bindery.", "rig-bindery/used-folders"),
		s.stopped("Bindery", "rig-bindery/download-clients", "rig-bindery/reaches-download-client@rig-sabnzbd"),
		// Croft can't see the folders and clients of LazyLibrarian, so it can only stop.
		s.stopped("LazyLibrarian", "rig-lazylibrarian/answers", "rig-prowlarr/reaches-book-manager@rig-lazylibrarian"),
		{
			name:     "Chaptarr has a wrong password for qBittorrent",
			sabotage: giveTorrents, repair: takeTorrents,
			problem: "rig-chaptarr/download-clients", say: "Chaptarr says: ",
		},
		s.lostFolder("Chaptarr", "library/chaptarr", "Chaptarr can't open its library folder /library/chaptarr.", "rig-chaptarr/used-folders"),
		s.stopped("Chaptarr", "rig-chaptarr/download-clients", "rig-chaptarr/reaches-download-client@rig-sabnzbd", "rig-prowlarr/reaches-book-manager@rig-chaptarr"),
	}
}

func (s *stack) lostFolder(app, folder, say string, waiting ...string) bookFault {
	at := filepath.Join(s.dir, folder)
	return bookFault{
		name:     app + " loses its library folder",
		sabotage: func(t *testing.T) { s.must(t, "mv", at, at+"-gone") },
		repair:   func(t *testing.T) { s.must(t, "mv", at+"-gone", at) },
		problem:  "rig-" + strings.ToLower(app) + "/root-folders", say: say, waiting: waiting,
	}
}

func (s *stack) stopped(app string, waiting ...string) bookFault {
	container := "rig-" + strings.ToLower(app)
	return bookFault{
		name:     app + " stops",
		sabotage: func(t *testing.T) { s.must(t, "docker", "stop", container) },
		repair:   func(t *testing.T) { s.fix(t, container+"/running") },
		problem:  container + "/running", say: app + " stopped.", waiting: waiting,
	}
}

// bookFault breaks one thing, and checks that Croft names it and nothing else.
func (s *stack) bookFault(t *testing.T, f bookFault) {
	t.Helper()
	f.sabotage(t)
	results, r, code := s.check(t)
	var broken []string
	for _, one := range r.Results {
		if one.Status == "broken" {
			broken = append(broken, one.ID)
		}
	}
	if !slices.Equal(broken, []string{f.problem}) || !strings.HasPrefix(results[f.problem].Say, f.say) {
		t.Errorf("Croft reports %q and says %q, want only %s with %q", broken, results[f.problem].Say, f.problem, f.say)
	}
	if got := r.says(); code != 1 || !strings.HasPrefix(got, f.say) || !strings.HasSuffix(got, " Downloaded films and streamed films still play.") {
		t.Errorf("Croft says %q, with exit code %d", got, code)
	}
	for _, id := range f.waiting {
		if results[id].Status != "blocked" || results[id].BlockedBy != f.problem {
			t.Errorf("%s is %s by %q, want it blocked by the problem", id, results[id].Status, results[id].BlockedBy)
		}
	}
	f.repair(t)
	s.works(t, "again")
}

// startBooks starts the apps for books, and connects them the way a person does.
func (s *stack) startBooks(t *testing.T) {
	t.Helper()
	for _, folder := range []string{"config/bindery", "config/lazylibrarian", "config/chaptarr", "library/bindery", "library/lazylibrarian", "library/chaptarr", "downloads/books"} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			for _, name := range []string{"rig-bindery", "rig-lazylibrarian", "rig-chaptarr", "rig-prowlarr"} {
				out, _ := s.command("docker", "logs", "--tail", "80", name)
				t.Log(name, out)
			}
		}
	})
	serveBooks(t)
	books := newznab(t)
	books["name"] = "Books"
	for _, f := range books["fields"].([]any) {
		if field := f.(object); field["name"] == "baseUrl" {
			field["value"] = "http://indexer.rig" + bookIndexerPort
		}
	}
	prowlarr.must(t, "POST", "/indexer", books, nil)
	s.write(t, "config/lazylibrarian/config.ini", lazySettings)
	s.compose(t, "--profile", "books", "up", "--detach", "--no-deps", "bindery", "lazylibrarian", "chaptarr")
	s.setUpBindery(t)
	// Prowlarr tries the key before it saves this.
	eventually(t, "Prowlarr to accept LazyLibrarian", func() error {
		return prowlarr.call(t, "POST", "/applications", application("LazyLibrarian", "http://lazylibrarian:5299", rigKey), nil)
	})
	setUpChaptarr(t)
}

// setUpChaptarr connects Chaptarr to the other apps. Prowlarr knows it as Readarr.
//
// Sources, read 22 December 2026:
//
//	https://github.com/Chaptarr/chaptarr/tree/04c1ed1fba2ba08b72ea5e80f85578eaa076ffe3/src/Chaptarr.Api.V1
//	https://github.com/Prowlarr/Prowlarr/tree/b0b5774bf3bd594d0fb2dcd151495b5d034920ef/src/NzbDrone.Core/Applications/Readarr
func setUpChaptarr(t *testing.T) {
	t.Helper()
	eventually(t, "Chaptarr to start", func() error { return chaptarr.call(t, "GET", "/system/status", nil, nil) })
	chaptarr.must(t, "POST", "/rootfolder", object{
		"name": "Books", "path": "/library/chaptarr", "folderType": 2, "ebookQualityProfileId": 1, "ebookMetadataProfileId": 2,
	}, nil)
	chaptarr.must(t, "POST", "/downloadclient", sabnzbdClient("ebookCategory", ""), nil)
	prowlarr.must(t, "POST", "/applications", application("Readarr", "http://chaptarr:8789", rigKey), nil)
	eventually(t, "Chaptarr to get an indexer", func() error {
		var indexers []object
		if err := chaptarr.call(t, "GET", "/indexer", nil, &indexers); err != nil || len(indexers) == 0 {
			return errors.Join(err, errors.New("it has none yet"))
		}
		return nil
	})
}

// giveTorrents gives Chaptarr a client for torrents, with a password that is
// wrong, and waits until Chaptarr has noticed. Its check misses a wrong key for
// SABnzbd, which TestMusicFaults covers with Lidarr.
//
// Chaptarr always tests a new client that is switched on. Only a change of one
// that it has already can skip that:
//
//	https://github.com/Chaptarr/chaptarr/blob/04c1ed1fba2ba08b72ea5e80f85578eaa076ffe3/src/Chaptarr.Api.V1/ProviderControllerBase.cs
func giveTorrents(t *testing.T) {
	t.Helper()
	var client object
	chaptarr.must(t, "POST", "/downloadclient", object{
		"name": "qBittorrent", "enable": false, "protocol": "torrent", "priority": 1,
		"implementation": "QBittorrent", "configContract": "QBittorrentSettings",
		"fields": fields(object{"host": "gluetun", "port": 18080, "username": "rig", "password": "wrong"}),
	}, &client)
	client["enable"] = true
	chaptarr.must(t, "PUT", fmt.Sprintf("/downloadclient/%v?forceSave=true", client["id"]), client, nil)
	eventually(t, "Chaptarr to notice the wrong password", func() error {
		err := healthOf(t, chaptarr)
		if err != nil && strings.Contains(err.Error(), "DownloadClientCheck") {
			return nil
		}
		return errors.Join(err, errors.New("it says nothing about qBittorrent yet"))
	})
}

func takeTorrents(t *testing.T) {
	t.Helper()
	var clients []struct {
		ID             int
		Implementation string
	}
	chaptarr.must(t, "GET", "/downloadclient", nil, &clients)
	for _, c := range clients {
		if c.Implementation == "QBittorrent" {
			chaptarr.must(t, "DELETE", fmt.Sprintf("/downloadclient/%d", c.ID), nil, nil)
		}
	}
}

// A person would choose these in LazyLibrarian's own settings.
const lazySettings = `[General]
logdir = /config/log
ebook_dir = /library/lazylibrarian
download_dir = /downloads
[API]
api_enabled = True
api_key = ` + rigKey + `
[Telemetry]
telemetry_enable = False
`

// setUpBindery connects Bindery to the other apps.
//
// Sources, read 22 December 2026:
//
//	https://github.com/vavallee/bindery/blob/eb9392980b8d61126219481ca8aa59e2d9c34b8d/docs/API.md
//	https://github.com/vavallee/bindery/blob/eb9392980b8d61126219481ca8aa59e2d9c34b8d/internal/downloader/health.go
func (s *stack) setUpBindery(t *testing.T) {
	t.Helper()
	s.post(t, "/app/setPreferences", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"json": {`{"web_ui_username":"rig","web_ui_password":"` + qbittorrentPassword + `"}`}}.Encode()))
	s.post(t, "/torrents/createCategory", "application/x-www-form-urlencoded",
		strings.NewReader(url.Values{"category": {"books"}, "savePath": {"/downloads/books"}}.Encode()))

	eventually(t, "Bindery to start", func() error { return bindery.call(t, "GET", "/rootfolder", nil, nil) })
	bindery.must(t, "POST", "/rootfolder", object{"path": "/library/bindery"}, nil)
	bindery.must(t, "POST", "/downloadclient", object{"name": "SABnzbd", "type": "sabnzbd", "host": "sabnzbd", "port": 8080, "apiKey": sabnzbdKey, "category": "*", "enabled": true}, nil)
	// qBittorrent uses the network of Gluetun's container.
	bindery.must(t, "POST", "/downloadclient", object{"name": "qBittorrent", "type": "qbittorrent", "host": "gluetun", "port": 18080, "username": "rig", "password": qbittorrentPassword, "category": "books", "enabled": true}, nil)
	var manager struct{ ID int }
	bindery.must(t, "POST", "/prowlarr", object{"name": "Prowlarr", "url": "http://prowlarr:9696", "apiKey": rigKey, "enabled": true, "syncOnStartup": true}, &manager)
	bindery.must(t, "POST", fmt.Sprintf("/prowlarr/%d/sync", manager.ID), nil, nil)
	binderyHears(t, "ok")
}

// signIn changes the password that Bindery uses for qBittorrent, and waits until
// Bindery has tried it.
func signIn(t *testing.T, password, want string) {
	t.Helper()
	id := binderyHears(t, "")
	bindery.must(t, "PUT", fmt.Sprintf("/downloadclient/%d", id), object{"password": password}, nil)
	binderyHears(t, want)
}

// binderyHears waits until Bindery says this about qBittorrent, and returns its
// number. Without a status, anything will do.
func binderyHears(t *testing.T, want string) (id int) {
	t.Helper()
	eventually(t, "Bindery to test qBittorrent", func() error {
		var clients []struct {
			ID     int
			Name   string
			Health struct{ Status, Message string }
		}
		if err := bindery.call(t, "GET", "/downloadclient", nil, &clients); err != nil {
			return err
		}
		for _, c := range clients {
			if c.Name != "qBittorrent" {
				continue
			}
			if id = c.ID; want != "" && c.Health.Status != want {
				return fmt.Errorf("it is %q: %s", c.Health.Status, c.Health.Message)
			}
			return nil
		}
		return errors.New("Bindery doesn't have it")
	})
	return id
}

const bookIndexerPort = ":18997"

// serveBooks answers like a usenet indexer that knows one book. Radarr and
// Sonarr don't get it, because it has nothing for them.
func serveBooks(t *testing.T) {
	t.Helper()
	const caps = `<?xml version="1.0" encoding="UTF-8"?>
<caps><limits max="100" default="50"/>
<searching><search available="yes" supportedParams="q"/><book-search available="yes" supportedParams="q,author,title"/></searching>
<categories><category id="3000" name="Audio"><subcat id="3030" name="Audiobook"/></category><category id="7000" name="Books"><subcat id="7020" name="EBook"/></category></categories></caps>`
	const books = `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>
<item><title>Rig.Author.-.Rig.Book.2020.EPUB-RIG</title><guid>http://indexer.rig/7020</guid><link>http://indexer.rig/7020.nzb</link><pubDate>%s</pubDate>
<enclosure url="http://indexer.rig/7020.nzb" length="1000000" type="application/x-nzb"/>
<newznab:attr name="category" value="7000"/><newznab:attr name="category" value="7020"/><newznab:attr name="size" value="1000000"/></item></channel></rss>`
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("t") == "caps" {
			_, _ = io.WriteString(w, caps)
			return
		}
		_, _ = fmt.Fprintf(w, books, time.Now().UTC().Format(time.RFC1123Z))
	})}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", bookIndexerPort)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
}

// Croft builds a stack that also finds books, and takes it away again.
func TestBooksSetup(t *testing.T) {
	s, home := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	out := s.setUp(t, home, "bindery, lazylibrarian, chaptarr, prowlarr, sabnzbd", "")
	for _, want := range []string{"Open Bindery at http://localhost:8787 to make your login.", "Open LazyLibrarian at http://localhost:5299 to choose a login", "Open Chaptarr at http://localhost:8789 to choose a login first"} {
		if !strings.Contains(out, want) {
			t.Errorf("Croft doesn't say %q", want)
		}
	}
	s.expect(t, "the apps for books to work", []string{
		"croft-bindery/answers", "croft-bindery/root-folders", "croft-bindery/used-folders",
		"croft-lazylibrarian/answers", "croft-prowlarr/reaches-book-manager@croft-lazylibrarian",
		"croft-chaptarr/answers", "croft-chaptarr/root-folders", "croft-chaptarr/used-folders",
	}, nil)
	for _, folder := range []string{"books", "audiobooks"} {
		if _, err := os.Stat(home + "/data/library/" + folder); err != nil {
			t.Errorf("there is no folder for %s: %v", folder, err)
		}
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
}
