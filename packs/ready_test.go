package packs_test

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// These keys are in the settings of the pretend apps. Nothing that Croft says or
// writes may have one in it.
const (
	loadersKey   = "sabnzbd-key"
	torrentsKey  = "qbittorrent-key"
	searchersKey = "prowlarr-key"
	secondKey    = "chaptarr-second-key"
	streamersKey = "infinidysk-key"
	siteKey      = "made-up-key-of-a-site"
)

// A workshop is a new stack with managers for music, books and adult videos, and
// the apps that they use. Each app does what the source says that its pack links,
// at the commit named there. Nobody has run Croft against the real ones.
type workshop struct {
	*freshStack
	// categories are SABnzbd's. An app refuses one that isn't there.
	categories []string
	// streams are the categories of InfiniDysk, in the order that it lists them.
	streams []any
	// plex is the media server, if there is one.
	plex *plexStack
	// stored are the entries of each manager and of Prowlarr, with their keys.
	stored map[string][]m
	// found are the search sites that Bindery fetched from Prowlarr.
	found []m
	// bookish and lazy are what Bindery and LazyLibrarian hold.
	bookish struct {
		owner   string
		roots   []m
		servers []m
	}
	lazy map[string]string
	// login is the name and password of qBittorrent.
	login url.Values
}

const workshopApps = "lidarr, whisparr, chaptarr, bindery, lazylibrarian, prowlarr, sabnzbd, qbittorrent"

func newWorkshop(t *testing.T, n int) *workshop {
	t.Helper()
	s := &workshop{freshStack: emptyFresh(), categories: []string{"*", "movies", "tv", "audio"}, stored: map[string][]m{}, lazy: map[string]string{}, streams: []any{"audio", "software", "tv", "movies"}, login: url.Values{"web_ui_username": {"admin"}}}
	s.folders = []string{"/data/library/music", "/data/library/adult", "/data/library/books", "/data/library/audiobooks"}
	maps.Copy(s.world.files, map[string]string{
		"croft-lidarr": "lidarr-key", "croft-whisparr": "whisparr-key", "croft-chaptarr": "chaptarr-key", "croft-bindery": "bindery-key",
		"croft-lazylibrarian": "lazylibrarian-key", "croft-prowlarr": searchersKey, "croft-sabnzbd": loadersKey, "croft-qbittorrent": torrentsKey, "croft-infinidysk-v2": streamersKey,
	})
	s.start(t, n, []pretendApp{
		{"lidarr", "ghcr.io/linuxserver/lidarr", s.finder("lidarr", "/api/v1/", "musicCategory")},
		{"whisparr", "ghcr.io/hotio/whisparr", s.finder("whisparr", "/api/v3/", "tvCategory")},
		{"chaptarr", "chaptarr/chaptarr", s.finder("chaptarr", "/api/v1/", "audiobookCategory", "ebookCategory")},
		{"prowlarr", "ghcr.io/linuxserver/prowlarr", s.finder("prowlarr", "/api/v1/")},
		{"bindery", "ghcr.io/vavallee/bindery", s.bindery},
		{"lazylibrarian", "ghcr.io/linuxserver/lazylibrarian", s.lazyLibrarian(t)},
		{"sabnzbd", "ghcr.io/linuxserver/sabnzbd", s.sabnzbd},
		{"qbittorrent", "ghcr.io/linuxserver/qbittorrent", s.qbittorrent},
		{"infinidysk-v2", "ghcr.io/infinidysk/infinidysk-next", s.infinidysk},
	})
	return s
}

// infinidysk replaces what a patch names, and checks that nobody was faster.
func (s *workshop) infinidysk(w http.ResponseWriter, r *http.Request, body m) {
	switch {
	case r.URL.Path == "/api/v1/auth":
		reply(w, 200, m{"setup_required": true})
	case r.Header.Get("X-Api-Key") != streamersKey:
		reply(w, 401, nil)
	case r.Method == http.MethodPatch:
		if body["revision"] != 4.0 {
			reply(w, 409, nil)
			return
		}
		s.streams = body["changes"].(m)["sab"].(m)["categories"].([]any)
		reply(w, 200, m{})
	default:
		reply(w, 200, m{"revision": 4, "settings": m{"sab": m{"categories": s.streams}}})
	}
}

// refuses is how these managers say no.
func refuses(w http.ResponseWriter, why string) {
	reply(w, 400, []m{{"errorMessage": why}})
}

// named reports whether a list has an entry with that name.
func named(list []m, name any) bool {
	return slices.ContainsFunc(list, func(e m) bool { return strings.EqualFold(fmt.Sprint(e["name"]), fmt.Sprint(name)) })
}

// veiled is a list as an app shows it: with asterisks for the keys.
func veiled(list []m) []m {
	shown := []m{}
	for _, e := range list {
		text, _ := json.Marshal(e)
		var copied m
		_ = json.Unmarshal(text, &copied)
		fields, _ := copied["fields"].([]any)
		for _, f := range fields {
			if name := f.(m)["name"]; name == "apiKey" || name == "authToken" {
				f.(m)["value"] = "********"
			}
		}
		shown = append(shown, copied)
	}
	return shown
}

// finder is one of the apps that share Sonarr's code. categories are the fields
// that name one in its download clients.
func (s *workshop) finder(id, api string, categories ...string) func(http.ResponseWriter, *http.Request, m) {
	host := m{"id": 1, "authenticationMethod": "none", "authenticationRequired": "enabled", "username": "", "password": ""}
	s.hosts[id] = host
	return func(w http.ResponseWriter, r *http.Request, body m) {
		if r.URL.Path == "/" {
			if host["authenticationMethod"] != "none" {
				w.Header().Set("Location", "/login")
				reply(w, 302, nil)
			}
			return
		}
		if r.Header.Get("X-Api-Key") != s.world.files["croft-"+id] {
			reply(w, 401, nil)
			return
		}
		call := r.Method + " " + strings.TrimPrefix(r.URL.Path, api)
		kind := id + "/" + strings.TrimPrefix(r.URL.Path, api)
		switch call {
		case "GET config/host":
			reply(w, 200, host)
			return
		case "PUT config/host/1":
			maps.Copy(host, body)
			if id == "chaptarr" {
				s.world.files["croft-chaptarr"] = secondKey // It makes itself another one here.
			}
			reply(w, 202, m{"id": 1})
			return
		case "GET rootfolder", "GET downloadclient", "GET notification", "GET applications", "GET indexer":
			reply(w, 200, veiled(s.stored[kind]))
			return
		case "POST rootfolder":
			if !slices.Contains(s.folders, fmt.Sprint(body["path"])) {
				refuses(w, "Folder does not exist")
				return
			}
		case "POST downloadclient":
			if why := s.loads2(body, categories); why != "" {
				refuses(w, why)
				return
			}
		case "POST applications":
			app := strings.TrimSuffix(strings.TrimPrefix(field(body, "baseUrl"), "http://"), "/")
			app, _, _ = strings.Cut(app, ":")
			if body["implementation"] != map[string]string{"lidarr": "Lidarr", "whisparr": "Whisparr", "chaptarr": "Readarr", "lazylibrarian": "LazyLibrarian"}[app] || field(body, "apiKey") != s.world.files["croft-"+app] {
				refuses(w, "Unable to complete application test")
				return
			}
		case "POST notification":
			if !slices.ContainsFunc(s.plex.sections, func(l m) bool { return l["type"] == "artist" }) || field(body, "authToken") != serversKey || field(body, "host")+":"+field(body, "port") != "plex:32400" {
				refuses(w, "At least one Music library is required")
				return
			}
		case "POST indexer":
		default:
			reply(w, 404, nil)
			return
		}
		if named(s.stored[kind], body["name"]) && call != "POST rootfolder" {
			refuses(w, "Should be unique")
			return
		}
		body["id"] = len(s.stored[kind]) + 1
		s.stored[kind] = append(s.stored[kind], body)
		reply(w, 201, body)
	}
}

// loads2 is the test that a manager does with a new download client.
func (s *workshop) loads2(body m, categories []string) string {
	at := field(body, "host") + ":" + field(body, "port") + " " + field(body, "apiKey")
	switch body["implementation"] {
	case "Sabnzbd":
		known := s.categories
		switch at {
		case "sabnzbd:8080 " + loadersKey:
		case "infinidysk-v2:3000 " + streamersKey:
			known = nil
			for _, c := range s.streams {
				known = append(known, fmt.Sprint(c))
			}
		default:
			return "Unable to connect to SABnzbd"
		}
		for _, name := range categories {
			if !slices.Contains(known, field(body, name)) {
				return "Category does not exist"
			}
		}
	case "QBittorrent":
		if at != "qbittorrent:8081 "+torrentsKey {
			return "Authentication failure"
		}
	}
	return ""
}

func (s *workshop) sabnzbd(w http.ResponseWriter, r *http.Request, _ m) {
	_ = r.ParseForm()
	misc := s.hosts["sabnzbd"]
	if misc == nil {
		misc = m{"username": "", "password": ""}
		s.hosts["sabnzbd"] = misc
	}
	q := r.URL.Query()
	switch {
	case r.URL.Path == "/":
		if misc["username"] != "" && misc["password"] != "" {
			w.Header().Set("Location", "/login")
			reply(w, 303, nil)
		}
	case r.Form.Get("apikey") != loadersKey:
		reply(w, 403, nil)
	case q.Get("mode") == "set_config" && q.Get("section") == "categories":
		if name := strings.ToLower(r.PostForm.Get("keyword")); !slices.Contains(s.categories, name) {
			s.categories = append(s.categories, name)
		}
		reply(w, 200, m{"config": m{}})
	case q.Get("mode") == "set_config":
		misc[q.Get("keyword")] = r.PostForm.Get("value")
		reply(w, 200, m{"config": m{}})
	case q.Get("section") == "misc":
		reply(w, 200, m{"config": m{"misc": misc}})
	case q.Get("section") == "categories":
		list := []m{}
		for i, name := range s.categories {
			list = append(list, m{"name": name, "order": i, "dir": ""})
		}
		reply(w, 200, m{"config": m{"categories": list}})
	default:
		reply(w, 404, nil)
	}
}

func (s *workshop) qbittorrent(w http.ResponseWriter, r *http.Request, _ m) {
	_ = r.ParseForm()
	switch {
	case r.Header.Get("Authorization") != "Bearer "+torrentsKey:
		reply(w, 401, nil)
	case r.URL.Path == "/api/v2/app/preferences":
		reply(w, 200, m{"web_ui_username": s.login.Get("web_ui_username")})
	case r.URL.Path == "/api/v2/app/setPreferences":
		var sent map[string]string
		_ = json.Unmarshal([]byte(r.PostForm.Get("json")), &sent)
		for name, value := range sent {
			s.login.Set(name, value)
		}
	default:
		reply(w, 404, nil)
	}
}

func (s *workshop) bindery(w http.ResponseWriter, r *http.Request, body m) {
	b := &s.bookish
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1/")
	switch call {
	case "GET auth/status":
		reply(w, 200, m{"setupRequired": b.owner == ""})
		return
	case "POST auth/setup":
		b.owner = fmt.Sprint(body["username"])
		reply(w, 200, m{})
		return
	}
	if r.Header.Get("X-Api-Key") != "bindery-key" {
		reply(w, 401, nil)
		return
	}
	clients := s.stored["bindery/downloadclient"]
	switch call {
	case "GET rootfolder":
		reply(w, 200, append([]m{}, b.roots...))
	case "POST rootfolder":
		b.roots = append(b.roots, body)
		reply(w, 201, body)
	case "GET downloadclient":
		// It says only whether there is a key and a password.
		list := []m{}
		for _, c := range clients {
			list = append(list, m{"id": c["id"], "name": c["name"], "type": c["type"], "host": c["host"], "port": c["port"], "enabled": c["enabled"], "apiKey": "", "password": "", "apiKeyConfigured": c["apiKey"] != nil, "passwordConfigured": c["password"] != nil})
		}
		reply(w, 200, list)
	case "POST downloadclient":
		// It doesn't try a new client.
		body["id"] = len(clients) + 1
		s.stored["bindery/downloadclient"] = append(clients, body)
		reply(w, 201, body)
	case "GET prowlarr":
		list := []m{}
		for _, p := range b.servers {
			list = append(list, m{"id": p["id"], "name": p["name"], "url": p["url"], "apiKey": "", "apiKeyConfigured": true, "lastSyncAt": p["lastSyncAt"]})
		}
		reply(w, 200, list)
	case "POST prowlarr":
		body["id"], body["lastSyncAt"] = 7, nil
		b.servers = append(b.servers, body)
		reply(w, 201, body)
	case "POST prowlarr/7/sync":
		if b.servers[0]["url"] != "http://prowlarr:9696" || b.servers[0]["apiKey"] != searchersKey {
			reply(w, 502, m{"error": "fetch prowlarr indexers: HTTP 401"})
			return
		}
		s.found, b.servers[0]["lastSyncAt"] = slices.Clone(s.stored["prowlarr/indexer"]), "2026-12-23T10:00:00Z"
		reply(w, 200, m{"added": len(s.found)})
	default:
		reply(w, 404, nil)
	}
}

// lazyLibrarian writes what it gets in a query in its log, and writes a value for
// writeCFG there even if nobody asked for a long log.
func (s *workshop) lazyLibrarian(t *testing.T) func(http.ResponseWriter, *http.Request, m) {
	return func(w http.ResponseWriter, r *http.Request, _ m) {
		_ = r.ParseForm()
		q := r.URL.Query()
		if strings.Contains(r.URL.RawQuery, loadersKey) || strings.Contains(r.URL.RawQuery, torrentsKey) || q.Get("cmd") == "writeCFG" {
			t.Errorf("LazyLibrarian writes a key in its log: %s", r.URL.Path)
		}
		switch {
		case r.Method+r.URL.Path == "POST/test_sabnzbd":
			f := r.PostForm
			s.lazy["SAB_HOST"], s.lazy["SAB_PORT"], s.lazy["SAB_API"], s.lazy["SAB_CAT"] = f.Get("host"), f.Get("port"), f.Get("api"), f.Get("cat")
			said := "SABnzbd connection successful, version 5.2.0"
			switch {
			case s.lazy["deaf"] != "":
				said = "Unable to talk to SABnzbd, check HOST/PORT/SUBDIR"
			case f.Get("host")+":"+f.Get("port") != "sabnzbd:8080":
				said = "Unable to talk to SABnzbd, check HOST/PORT/SUBDIR"
			case f.Get("api") != loadersKey:
				said = "Unable to talk to SABnzbd, check APIKEY"
			case !slices.Contains(s.categories, f.Get("cat")):
				said = "SABnzbd: Unknown category [" + f.Get("cat") + "]"
			}
			_, _ = io.WriteString(w, said) //nolint:gosec // Only Croft reads this, in a test.
		case r.URL.Path != "/api":
			reply(w, 404, nil)
		case q.Get("apikey") != "lazylibrarian-key":
			reply(w, 200, m{"Success": false, "Error": m{"Code": 400}})
		case q.Get("cmd") == "readCFG" && q.Get("name") == "SAB_API":
			_, _ = io.WriteString(w, "["+s.lazy["SAB_API"]+"]")
		default:
			reply(w, 200, m{"Success": false})
		}
	}
}

// runs makes a plan and carries it out, and looks for keys in what Croft says.
func (s *workshop) runs(t *testing.T, typed map[string]string, old *setup.Stack) (setup.Stack, setup.Work, change.Outcome) {
	t.Helper()
	return s.runsWith(t, workshopApps, typed, old)
}

func (s *workshop) runsWith(t *testing.T, apps string, typed map[string]string, old *setup.Stack) (setup.Stack, setup.Work, change.Outcome) {
	t.Helper()
	stack, work := s.work(t, apps, maps.Clone(typed), old)
	out := s.carry(t, work, maps.Clone(typed))
	said := fmt.Sprintf("%+v %+v %+v", work, out, s.points) + strings.Join(s.told, "\n")
	for id, key := range s.world.files {
		if strings.Contains(said, key) {
			t.Errorf("Croft tells the key of %s", id)
		}
	}
	for _, secret := range []string{secondKey, siteKey, ownerPassword} {
		if strings.Contains(said, secret) {
			t.Errorf("Croft tells %s", secret)
		}
	}
	return stack, work, out
}

// earlier is a stack that is there already.
func earlier(t *testing.T, stack setup.Stack) *setup.Stack {
	t.Helper()
	text, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(text, all)
	if err != nil {
		t.Fatal(err)
	}
	return &old
}

// names lists the entries of one kind.
func names(list []m) []string {
	var found []string
	for _, e := range list {
		found = append(found, fmt.Sprint(e["name"]))
	}
	slices.Sort(found)
	return found
}

func (s *workshop) changed() []string {
	return slices.DeleteFunc(slices.Clone(s.calls), func(call string) bool { return strings.Contains(call, " GET ") })
}

func (s *workshop) ready(t *testing.T, withLogin bool) {
	t.Helper()
	both := []string{"SABnzbd", "qBittorrent"}
	for _, id := range []string{"lidarr", "whisparr", "chaptarr"} {
		if got := names(s.stored[id+"/downloadclient"]); !slices.Equal(got, both) {
			t.Errorf("%s downloads with %q", id, got)
		}
	}
	for id, category := range map[string]string{"whisparr": "tvCategory", "chaptarr": "ebookCategory"} {
		for _, client := range s.stored[id+"/downloadclient"] {
			if field(client, category) != id {
				t.Errorf("%s mixes its downloads with those of others: %v", id, client)
			}
		}
	}
	apps, books := []string{"LazyLibrarian", "Lidarr", "Whisparr"}, []string{"SABnzbd"}
	if withLogin {
		apps, books = []string{"Chaptarr", "LazyLibrarian", "Lidarr", "Whisparr"}, both
	}
	if got := names(s.stored["prowlarr/applications"]); !slices.Equal(got, apps) {
		t.Errorf("Prowlarr passes its sites on to %q, want %q", got, apps)
	}
	if got := names(s.stored["bindery/downloadclient"]); !slices.Equal(got, books) {
		t.Errorf("Bindery downloads with %q, want %q", got, books)
	}
	for _, client := range s.stored["bindery/downloadclient"] {
		if client["category"] != "bindery" || client["categoryAudiobook"] != "bindery" ||
			client["type"] == "sabnzbd" && client["apiKey"] != loadersKey || client["type"] == "qbittorrent" && (client["username"] != ownerName || client["password"] != ownerPassword) {
			t.Errorf("Bindery can't use %v", client)
		}
	}
	if len(s.bookish.servers) != 1 || s.bookish.servers[0]["lastSyncAt"] == nil {
		t.Errorf("Bindery never looked at Prowlarr: %v", s.bookish.servers)
	}
	if want := map[string]string{"SAB_HOST": "sabnzbd", "SAB_PORT": "8080", "SAB_API": loadersKey, "SAB_CAT": "lazylibrarian"}; !maps.Equal(s.lazy, want) {
		t.Errorf("LazyLibrarian has %v", s.lazy)
	}
	if want := []string{"*", "movies", "tv", "audio", "whisparr", "chaptarr", "bindery", "lazylibrarian"}; !slices.Equal(s.categories, want) {
		t.Errorf("SABnzbd has the categories %q", s.categories)
	}
	if len(s.stored["whisparr/rootfolder"]) != 1 || len(s.stored["lidarr/rootfolder"]) != 1 || len(s.stored["chaptarr/rootfolder"]) != 2 || len(s.bookish.roots) != 2 {
		t.Error("an app has no folder")
	}
}

func siteTyped() map[string]string {
	typed := firstTyped()
	typed["usenet-indexer@other.address"], typed["usenet-indexer@other.key"] = "https://indexer.example.test", siteKey
	return typed
}

func TestManagersAreReady(t *testing.T) {
	t.Parallel()
	s := newWorkshop(t, 60)
	stack, work, out := s.runs(t, siteTyped(), nil)
	if out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	s.ready(t, true)
	if len(s.found) != 1 {
		t.Errorf("Bindery has the sites %v", s.found)
	}
	// What is left is what no app can do for a person.
	for _, left := range work.Finish {
		if strings.Contains(left, "Bindery") || strings.Contains(left, "Chaptarr") || strings.Contains(left, "Lidarr") || strings.Contains(left, "Prowlarr at") && strings.Contains(left, "Whisparr") {
			t.Errorf("Croft leaves this to the person: %s", left)
		}
	}
	for _, want := range []string{
		"Whisparr's videos go in /data/library/adult, and anyone who can see your whole library can see that folder.",
		"Open LazyLibrarian at http://localhost:5299 to choose a login. If you download with qBittorrent, add it there too.",
	} {
		if !slices.Contains(work.Finish, want) {
			t.Errorf("%q isn't in %q", want, work.Finish)
		}
	}

	t.Run("a second time", func(t *testing.T) {
		// Bindery doesn't tell whose login it has.
		if out := s.carry(t, work, siteTyped()); out.Result != history.Worked || !slices.Equal(out.Left, []string{"Bindery has a login already, so Croft left it as it is."}) {
			t.Errorf("got %+v", out)
		}
		// Bindery fetches the sites again, because a person typed one.
		if got := s.changed(); !slices.Equal(got, []string{"bindery POST /api/v1/prowlarr/7/sync"}) {
			t.Errorf("Croft did %q", got)
		}
		s.ready(t, true)
	})

	t.Run("without anything new", func(t *testing.T) {
		_, work, out := s.runs(t, nil, earlier(t, stack))
		if out.Result != history.Worked || len(s.changed()) > 0 {
			t.Errorf("Croft did %q for %+v", s.changed(), work.Steps)
		}
	})
}

// Without a login, everything else still works, and the person hears what is left.
func TestManagersWithoutALogin(t *testing.T) {
	t.Parallel()
	s := newWorkshop(t, 61)
	_, work, out := s.runs(t, map[string]string{}, nil)
	if out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	s.ready(t, false)
	for _, want := range []string{
		"Open Bindery at http://localhost:8787 to make your login.",
		"Open Bindery at http://localhost:8787 to add qBittorrent in its settings.",
		"Open Chaptarr at http://localhost:8789 to choose a login first, because that changes its key. Then add Chaptarr to Prowlarr as Readarr.",
		"Open Lidarr at http://localhost:8686 to choose a login.",
	} {
		if !slices.Contains(work.Finish, want) {
			t.Errorf("%q isn't in %q", want, work.Finish)
		}
	}
}

// What a person has set stays, and Croft says so.
func TestManagersKeepWhatIsThere(t *testing.T) {
	t.Parallel()
	s := newWorkshop(t, 62)
	s.lazy["SAB_HOST"], s.lazy["SAB_API"] = "elsewhere", "somebodys-key"
	s.categories = append(s.categories, "whisparr", "bindery")
	mine := m{"id": 1, "name": "Mine", "type": "sabnzbd", "host": "sabnzbd", "port": 8080, "category": "novels", "enabled": true}
	s.stored["bindery/downloadclient"] = []m{mine}
	if _, _, out := s.runs(t, firstTyped(), nil); out.Result != history.Worked {
		t.Fatalf("got %+v", out)
	}
	if s.lazy["SAB_HOST"] != "elsewhere" || s.lazy["SAB_API"] != "somebodys-key" {
		t.Errorf("LazyLibrarian has %v", s.lazy)
	}
	if got := s.stored["bindery/downloadclient"]; len(got) != 2 || got[0]["category"] != "novels" {
		t.Errorf("Bindery has %v", got)
	}
	if slices.Contains(s.calls, "lazylibrarian POST /test_sabnzbd") {
		t.Error("Croft changed the download client of a person")
	}
	if told := strings.Join(s.told, "\n"); strings.Contains(told, "somebodys-key") || !strings.Contains(told, "LazyLibrarian has another") {
		t.Errorf("Croft says %q", told)
	}
}

// An app that says no without an error code still counts as one that said no.
func TestManagersRefuse(t *testing.T) {
	t.Parallel()
	for i, tt := range []struct {
		name   string
		before func(*workshop)
		left   string
	}{
		{"LazyLibrarian can't reach SABnzbd", func(s *workshop) { s.lazy["deaf"] = "yes" }, "couldn't add SABnzbd to LazyLibrarian"},
		{"Bindery can't reach Prowlarr", func(s *workshop) { s.answer["POST /api/v1/prowlarr/7/sync"] = 502 }, "the search sites from Prowlarr to Bindery"},
		{"SABnzbd makes no category", func(s *workshop) { s.answer["POST /api"] = 500 }, "SABnzbd"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newWorkshop(t, 63+i)
			tt.before(s)
			_, _, out := s.runs(t, firstTyped(), nil)
			if !strings.Contains(strings.Join(out.Left, "\n")+out.Say, tt.left) {
				t.Errorf("Croft says nothing about it: %+v", out)
			}
			if s.lazy["deaf"] != "" && s.lazy["SAB_API"] != "" {
				t.Error("LazyLibrarian keeps a client that doesn't work, and the next run would believe it")
			}
		})
	}
}

// Prowlarr wants another name for each site. Two sites can share a host.
func TestTwoSitesOnOneHost(t *testing.T) {
	t.Parallel()
	s := newWorkshop(t, 67)
	typed := map[string]string{
		"usenet-indexer@other.address": "https://indexer.example.test/one", "usenet-indexer@other.key": siteKey,
		"usenet-indexer@other-2.address": "https://indexer.example.test/two", "usenet-indexer@other-2.key": siteKey,
	}
	_, work, out := s.runs(t, typed, nil)
	if out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	want := []string{"https://indexer.example.test/two", "indexer.example.test"}
	if got := names(s.stored["prowlarr/indexer"]); !slices.Equal(got, want) {
		t.Fatalf("Prowlarr has %q, want %q", got, want)
	}
	if out := s.carry(t, work, maps.Clone(typed)); out.Result != history.Worked || len(s.stored["prowlarr/indexer"]) != 2 {
		t.Errorf("the second time: %+v", out)
	}
}

// Whisparr can open what a mount streams, and the managers for books can't.
func TestManagersThatStream(t *testing.T) {
	t.Parallel()
	s := newWorkshop(t, 68)
	_, work, out := s.runsWith(t, "whisparr, chaptarr, bindery, lazylibrarian, prowlarr, infinidysk-v2", map[string]string{}, nil)
	if out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	if want := []any{"audio", "software", "tv", "movies", "whisparr"}; !slices.Equal(s.streams, want) {
		t.Errorf("InfiniDysk has the categories %q", s.streams)
	}
	if got := names(s.stored["whisparr/downloadclient"]); !slices.Equal(got, []string{"InfiniDysk 2.x"}) {
		t.Errorf("Whisparr downloads with %q", got)
	}
	if len(s.stored["chaptarr/downloadclient"])+len(s.stored["bindery/downloadclient"]) != 0 || s.lazy["SAB_HOST"] != "" {
		t.Error("a manager for books got a client whose files it can't open")
	}
	for _, app := range []string{"Chaptarr", "Bindery", "LazyLibrarian"} {
		if want := app + " can't open what InfiniDysk 2.x streams. It gets nothing new before you add an app that saves."; !slices.Contains(work.Finish, want) {
			t.Errorf("Croft doesn't say %q: %q", want, work.Finish)
		}
	}
	if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(s.changed()) > 0 {
		t.Errorf("the second time, Croft did %q", s.changed())
	}
}

// Lidarr tells Plex about new music, once Plex has a library for it. If it hasn't,
// the rest of the stack still works.
func TestLidarrTellsPlex(t *testing.T) {
	t.Parallel()
	for i, music := range []bool{true, false} {
		t.Run(fmt.Sprint("a library for music: ", music), func(t *testing.T) {
			t.Parallel()
			p := newPlexStack(t, 71+2*i)
			p.apps = "sonarr, radarr, seerr, lidarr, prowlarr, sabnzbd, plex"
			s := &workshop{freshStack: p.freshStack, stored: map[string][]m{}, plex: p}
			s.folders, s.world.files["croft-lidarr"] = append(s.folders, "/data/library/music"), "lidarr-key"
			s.start(t, 72+2*i, []pretendApp{{"lidarr", "ghcr.io/linuxserver/lidarr", s.finder("lidarr", "/api/v1/", "musicCategory")}})
			p.build(t)
			if music {
				p.mu.Lock()
				p.sections = append(p.sections, m{"key": "9", "title": "Music", "type": "artist", "Location": []m{{"path": "/data/library/music"}}})
				p.mu.Unlock()
			}
			out := p.signIn(t, map[string]string{engine.OwnerCode: goodCode})
			if out.Result != history.Worked {
				t.Fatalf("got %+v", out)
			}
			told := s.stored["lidarr/notification"]
			if music && (len(told) != 1 || told[0]["onReleaseImport"] != true || len(out.Left) != 0) {
				t.Errorf("Lidarr tells %v, and Croft says %q", told, out.Left)
			}
			if !music && (len(told) != 0 || len(out.Left) != 1 || !strings.Contains(out.Left[0], "couldn't add Plex to Lidarr")) {
				t.Errorf("Lidarr tells %v, and Croft says %q", told, out.Left)
			}
		})
	}
}
