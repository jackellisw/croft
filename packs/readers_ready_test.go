package packs_test

import (
	"encoding/base64"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
)

// These play the apps for books, comics and audiobooks. Each follows the source
// that its pack links, at the commit named there.

// An account is the first one in such an app.
type reader struct {
	name, password string
	// keys are the ones that the app has given out, and token is a sign-in.
	keys  []string
	token string
	// libraries are in the app's own words, and scans the ones that it looked through.
	libraries []m
	scans     []string
	// keeps is false for an app that forgets a library.
	forgets bool
	// The rest is about Calibre-Web.
	calibre calibre
}

type calibre struct {
	auto           bool // It makes its own library.
	library        string
	strong, upload bool
	port           string
	cookie         string
	restarts       int
	role           string
}

const (
	readersKey  = "made-up-key-of-reader"
	readersPass = "made-up-token-of-reader"
)

func (a *reader) knows(name, password any) bool {
	return a.name != "" && strings.EqualFold(fmt.Sprint(name), a.name) && password == a.password
}

func (a *reader) audiobookshelf(w http.ResponseWriter, r *http.Request, body m) {
	call := r.Method + " " + r.URL.Path
	switch call {
	case "GET /status":
		reply(w, 200, m{"app": "audiobookshelf", "isInit": a.name != ""})
		return
	case "POST /init":
		root, _ := body["newRoot"].(m)
		if a.name != "" || root == nil {
			reply(w, 500, nil)
			return
		}
		a.name, a.password = root["username"].(string), root["password"].(string)
		reply(w, 200, nil)
		return
	case "POST /login":
		if !a.knows(body["username"], body["password"]) {
			reply(w, 401, nil)
			return
		}
		a.token = readersPass
		reply(w, 200, m{"user": m{"id": "root-id", "username": a.name, "accessToken": a.token}, "userDefaultLibraryId": nil})
		return
	}
	as := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if as == "" || as != a.token && !slices.Contains(a.keys, as) {
		reply(w, 401, nil)
		return
	}
	switch {
	case call == "POST /api/api-keys":
		if body["name"] != "Croft" || body["userId"] != "root-id" {
			reply(w, 400, nil)
			return
		}
		key := readersKey + strconv.Itoa(len(a.keys))
		if body["isActive"] == true { // The app takes the call without it, and then the key does nothing.
			a.keys = append(a.keys, key)
		}
		reply(w, 200, m{"apiKey": m{"apiKey": key, "id": "k1", "name": "Croft"}})
	case call == "GET /api/libraries":
		reply(w, 200, m{"libraries": append([]m{}, a.libraries...)})
	case call == "POST /api/libraries":
		folders, _ := body["folders"].([]any)
		if body["name"] == "" || len(folders) == 0 || body["mediaType"] != "book" {
			reply(w, 400, nil)
			return
		}
		one := m{"id": "lib-" + strconv.Itoa(len(a.libraries)), "name": body["name"], "folders": folders, "mediaType": body["mediaType"], "lastScan": nil}
		if !a.forgets {
			a.libraries = append(a.libraries, one)
		}
		reply(w, 200, one)
	case strings.HasPrefix(call, "POST /api/libraries/") && strings.HasSuffix(call, "/scan"):
		a.scans = append(a.scans, strings.TrimSuffix(strings.TrimPrefix(call, "POST /api/libraries/"), "/scan"))
		reply(w, 200, nil)
	default:
		reply(w, 404, nil)
	}
}

func (a *reader) kavita(w http.ResponseWriter, r *http.Request, body m) {
	call := r.Method + " " + r.URL.Path
	switch call {
	case "GET /api/admin/exists":
		reply(w, 200, a.name != "")
		return
	case "POST /api/account/register":
		name, _ := body["username"].(string)
		if a.name != "" || name == "" || strings.ContainsAny(name, " '") {
			reply(w, 400, "denied")
			return
		}
		a.name, a.password, a.keys = name, body["password"].(string), []string{readersKey}
		reply(w, 200, m{"username": name, "token": readersPass})
		return
	case "POST /api/account/login":
		if !a.knows(body["username"], body["password"]) {
			reply(w, 401, "bad-credentials")
			return
		}
		reply(w, 200, m{"username": a.name, "token": readersPass})
		return
	}
	if !slices.Contains(a.keys, r.Header.Get("X-Api-Key")) {
		reply(w, 401, nil)
		return
	}
	switch call {
	case "GET /api/library/libraries":
		reply(w, 200, append([]m{}, a.libraries...))
	case "POST /api/library/create":
		// https://github.com/Kareadita/Kavita/blob/4eac603f61e17a9813dd26f0b5bdd5f519a1bd52/Kavita.API/Services/Plus/KavitaPlusConfiguration.cs
		providers := map[any][]any{0.0: {3.0}, 1.0: {4.0, 2.0}, 2.0: {2.0, 3.0}}
		for _, field := range []string{"name", "folders", "fileGroupTypes", "excludePatterns", "folderWatchMode", "includeInDashboard", "includeInSearch", "manageCollections", "manageReadingLists", "allowScrobbling", "allowMetadataMatching", "enableMetadata", "removePrefixForSortName", "inheritWebLinksFromFirstChapter", "defaultLanguage"} {
			if _, ok := body[field]; !ok {
				reply(w, 400, m{"message": field + " is required"})
				return
			}
		}
		if !slices.Contains(providers[body["type"]], body["metadataProvider"]) || slices.ContainsFunc(a.libraries, func(l m) bool { return l["name"] == body["name"] }) {
			reply(w, 400, nil)
			return
		}
		a.libraries = append(a.libraries, m{"id": len(a.libraries) + 1, "name": body["name"], "type": body["type"], "folders": body["folders"]})
		a.scans = append(a.scans, body["name"].(string)) // It starts by itself.
		reply(w, 200, nil)
	default:
		reply(w, 404, nil)
	}
}

func (a *reader) komga(w http.ResponseWriter, r *http.Request, body m) {
	call := r.Method + " " + r.URL.Path
	switch call {
	case "GET /api/v1/claim":
		reply(w, 200, m{"isClaimed": a.name != ""})
		return
	case "POST /api/v1/claim":
		email := latin(r.Header.Get("X-Komga-Email"))
		if a.name != "" || !strings.Contains(email, "@") || strings.ContainsAny(email, " '") {
			reply(w, 400, nil)
			return
		}
		a.name, a.password = email, latin(r.Header.Get("X-Komga-Password"))
		reply(w, 200, m{"id": "1", "email": email, "roles": []string{"ADMIN"}})
		return
	}
	name, password, basic := r.BasicAuth()
	if (!basic || !a.knows(name, password)) && !slices.Contains(a.keys, r.Header.Get("X-Api-Key")) {
		reply(w, 401, nil)
		return
	}
	switch call {
	case "GET /api/v2/users/me":
		reply(w, 200, m{"id": "1", "email": a.name})
	case "POST /api/v2/users/me/api-keys":
		if comment, _ := body["comment"].(string); !strings.HasPrefix(comment, "Croft ") || strings.Contains(comment, "{") {
			reply(w, 400, nil)
			return
		}
		a.keys = append(a.keys, readersKey+strconv.Itoa(len(a.keys)))
		reply(w, 200, m{"id": "k1", "key": a.keys[len(a.keys)-1], "comment": body["comment"]})
	case "GET /api/v1/libraries":
		reply(w, 200, append([]m{}, a.libraries...))
	case "POST /api/v1/libraries":
		one := m{"id": strconv.Itoa(len(a.libraries)), "name": body["name"], "root": body["root"], "unavailable": false}
		a.libraries = append(a.libraries, one)
		a.scans = append(a.scans, body["name"].(string)) // It starts by itself.
		reply(w, 200, one)
	default:
		reply(w, 404, nil)
	}
}

// latin reads a header as Komga's server does, with one character for each byte.
func latin(text string) string {
	var runes []rune
	for _, b := range []byte(text) {
		runes = append(runes, rune(b))
	}
	return string(runes)
}

// calibreWeb is Calibre-Web, and Calibre-Web Automated if it makes its own library.
// It has only pages, and takes no form without the word from the page before it.
func (a *reader) calibreWeb(w http.ResponseWriter, r *http.Request, _ m) {
	c := &a.calibre
	sent, _ := url.ParseQuery(readAll(r))
	away := func(to string) { w.Header().Set("Location", to); w.WriteHeader(http.StatusFound) }
	page := func(form string) {
		_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><body><form action="/search" method="GET"><input name="query"></form><form method="POST"><input type="hidden" name="csrf_token" value="a word">%s</form></body></html>`, form)
	}
	cookie, _ := r.Cookie("session")
	in := cookie != nil && c.cookie != "" && cookie.Value == c.cookie
	open := []string{"/login", "/admin/dbconfig", "/admin/ajaxdbconfig"}
	if c.library == "" && !slices.Contains(open, r.URL.Path) {
		away("/admin/dbconfig")
		return
	}
	if r.Method == http.MethodPost && (cookie == nil || sent.Get("csrf_token") != "a word") {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	box := func(name string, on bool) string {
		return fmt.Sprintf(`<input type="checkbox" name="%s" %s>`, name, map[bool]string{true: "checked"}[on])
	}
	switch call := r.Method + " " + r.URL.Path; {
	case call == "GET /opds":
		name, password, ok := r.BasicAuth()
		if !ok || !a.knows(name, password) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`<?xml version="1.0"?><feed></feed>`))
	case call == "GET /login":
		if cookie == nil {
			w.Header().Set("Set-Cookie", "session=nobody; HttpOnly; Path=/")
		}
		page(`<input name="username"><input type="password" name="password">`)
	case call == "POST /login":
		if !a.knows(sent.Get("username"), sent.Get("password")) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		c.cookie = "somebody"
		w.Header().Set("Set-Cookie", "session="+c.cookie+"; HttpOnly; Path=/")
		away("/")
	case !in:
		away("/login?next=" + url.QueryEscape(r.URL.Path))
	case call == "GET /admin/dbconfig":
		page(fmt.Sprintf(`<input name="config_calibre_dir" value="%s">`, html.EscapeString(c.library)) + box("config_use_google_drive", false))
	case call == "POST /admin/ajaxdbconfig":
		c.library = sent.Get("config_calibre_dir")
		reply(w, 200, []m{{"type": "success"}})
	case call == "GET /admin/config":
		page(fmt.Sprintf(`<input name="config_port" value="%s"><input name="config_certfile" value=""><input name="config_keyfile" value="">`, c.port) + box("config_password_policy", c.strong) + box("config_uploading", c.upload))
	case call == "POST /admin/ajaxconfig":
		if sent.Has("config_certfile") || sent.Has("config_keyfile") {
			c.restarts++ // An empty name isn't the same as none.
		}
		c.port, c.strong, c.upload = sent.Get("config_port"), sent.Get("config_password_policy") == "on", sent.Get("config_uploading") == "on"
		reply(w, 200, m{"reboot": false})
	case call == "GET /admin/user/1":
		page(fmt.Sprintf(`<input name="name" value="%s"><input type="email" name="email" value="admin@example.org"><input type="password" name="password" value="">`, html.EscapeString(a.name)) + box("admin_role", true) + box("download_role", true))
	case call == "POST /admin/user/1":
		if c.strong && !strings.ContainsAny(sent.Get("password"), "ABCDEFGHIJKLMNOPQRSTUVWXYZ") || sent.Get("email") == "" || sent.Get("admin_role") != "on" {
			page("Password doesn't comply with password validation rules") // It says so only in words.
			return
		}
		a.name, a.password, c.role = sent.Get("name"), sent.Get("password"), sent.Get("download_role")
		page("Saved")
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func readAll(r *http.Request) string {
	var text strings.Builder
	buffer := make([]byte, 4096)
	for {
		n, err := r.Body.Read(buffer)
		text.Write(buffer[:n])
		if err != nil {
			return text.String()
		}
	}
}

// aReader is one of the apps, and what a new stack has to leave in it.
type aReader struct {
	id, name, image string
	fresh           func() *reader
	serve           func(*reader) func(http.ResponseWriter, *http.Request, m)
	// libraries are the kind and the folder of each. scans is how many it looks through.
	libraries []string
	scans     int
	// as is the name to sign in with.
	as string
	// left and unlogged are what the person does, with the login and without.
	left, unlogged string
	// other is the login of somebody who was faster.
	other func(*reader)
	// again are the calls of a second run that aren't only a look.
	again []string
}

func someoneElse(a *reader) { a.name, a.password = "eve@example.test", "not-the-one-typed" }

func calibreReader(id, name string, auto bool) aReader {
	library := ""
	if auto {
		library = "/calibre-library"
	}
	image := map[bool]string{true: "crocodilestick/calibre-web-automated", false: "ghcr.io/linuxserver/calibre-web"}[auto]
	return aReader{
		id: id, name: name, image: image, as: ownerName,
		fresh: func() *reader {
			return &reader{name: "admin", password: "admin123", calibre: calibre{auto: auto, library: library, strong: true, port: "8083"}}
		},
		serve:    func(a *reader) func(http.ResponseWriter, *http.Request, m) { return a.calibreWeb },
		unlogged: "Open " + name + " at http://localhost:8083 to sign in as admin with the password admin123.",
		other:    func(a *reader) { someoneElse(a); a.calibre.library = "/books" },
	}
}

func readers() []aReader {
	plain := func() *reader { return &reader{} }
	return []aReader{
		{
			id: "audiobookshelf", name: "Audiobookshelf", image: "ghcr.io/advplyr/audiobookshelf", fresh: plain,
			serve:     func(a *reader) func(http.ResponseWriter, *http.Request, m) { return a.audiobookshelf },
			libraries: []string{"book /data/library/audiobooks"}, scans: 1, as: ownerName, other: someoneElse,
			unlogged: "Open Audiobookshelf at http://localhost:13378 to make your account.",
		},
		{
			id: "kavita", name: "Kavita", image: "ghcr.io/linuxserver/kavita", fresh: plain,
			serve:     func(a *reader) func(http.ResponseWriter, *http.Request, m) { return a.kavita },
			libraries: []string{"2 /data/library/books", "1 /data/library/comics"}, scans: 2, as: ownerName, other: someoneElse,
			unlogged: "Open Kavita at http://localhost:5000 to make your account.", again: []string{"kavita POST /api/account/login"},
		},
		{
			id: "komga", name: "Komga", image: "ghcr.io/gotson/komga", fresh: plain,
			serve:     func(a *reader) func(http.ResponseWriter, *http.Request, m) { return a.komga },
			libraries: []string{"<nil> /data/library/comics"}, scans: 1, as: ownerName + "@croft.invalid", other: someoneElse,
			left:     "Open Komga at http://localhost:25600 to sign in as " + ownerName + "@croft.invalid. Use the password that you chose.",
			unlogged: "Open Komga at http://localhost:25600 to make your account.",
		},
		calibreReader("calibre-web", "Calibre-Web", false),
		calibreReader("calibre-web-automated", "Calibre-Web Automated", true),
	}
}

func (how aReader) start(t *testing.T, n int) (*freshStack, *reader) {
	t.Helper()
	s, a := emptyFresh(), how.fresh()
	s.start(t, n, []pretendApp{{how.id, how.image, how.serve(a)}})
	if how.id == "kavita" {
		s.world.files["croft-kavita"] = readersKey // It is in the app's own database.
	}
	return s, a
}

func (a *reader) shelves() []string {
	var list []string
	for _, l := range a.libraries {
		folder := l["root"]
		if folders, ok := l["folders"].([]any); ok {
			if folder = folders[0]; fmt.Sprintf("%T", folder) != "string" {
				folder = folder.(m)["fullPath"]
			}
		}
		kind := l["type"]
		if l["mediaType"] != nil {
			kind = l["mediaType"]
		}
		list = append(list, fmt.Sprint(kind, " ", folder))
	}
	return list
}

// about are the lines of what is left that name the app.
func about(finish []string, name string) string {
	var lines []string
	for _, line := range finish {
		if strings.Contains(line, name) {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// writes are the calls that weren't only a look.
func (s *freshStack) writes() []string {
	return slices.DeleteFunc(slices.Clone(s.calls), func(call string) bool { return strings.Contains(call, " GET ") })
}

func silent(t *testing.T, s *freshStack, work setup.Work, out any) {
	t.Helper()
	said := fmt.Sprintf("%+v %+v %+v", work, out, s.told)
	basic := base64.StdEncoding.EncodeToString([]byte(ownerName + ":" + ownerPassword))
	for _, secret := range []string{readersKey, readersPass, basic} {
		if strings.Contains(said, secret) {
			t.Errorf("Croft wrote down %s", secret)
		}
	}
}

// After setup, a person signs in to each app and finds their libraries.
func TestReadersAreReady(t *testing.T) {
	t.Parallel()
	for i, how := range readers() {
		t.Run(how.id, func(t *testing.T) {
			t.Parallel()
			s, a := how.start(t, 100+i)
			typed := firstTyped()
			_, work := s.work(t, "jellyfin, "+how.id, typed, nil)
			if left := about(work.Finish, how.name); left != how.left {
				t.Errorf("Croft leaves %q, want %q", left, how.left)
			}
			out := s.carry(t, work, typed)
			if out.Result != history.Worked || len(out.Left) > 0 {
				t.Fatalf("got %+v, after\n%s", out, strings.Join(s.calls, "\n"))
			}
			if a.name != how.as || a.password != ownerPassword {
				t.Errorf("the login is %q with %q", a.name, a.password)
			}
			if got := a.shelves(); !slices.Equal(got, how.libraries) || len(a.scans) != how.scans {
				t.Errorf("it has the libraries %q and looked through %q", got, a.scans)
			}
			if c := a.calibre; how.libraries == nil && (c.library == "" || !c.strong || c.restarts > 0 || c.port != "8083" || c.role != "on" || c.upload == c.auto) {
				t.Errorf("its settings are now %+v", c)
			}
			silent(t, s, work, out)

			keys := len(a.keys)
			typed = firstTyped()
			if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 {
				t.Fatalf("a second run: %+v", out)
			}
			if got := s.writes(); !slices.Equal(got, how.again) || len(a.keys) != keys || len(a.scans) != how.scans {
				t.Errorf("a second run did %q", got)
			}
		})
	}
}

// Somebody else's login stays, and so do their libraries.
func TestReadersOfSomebodyElse(t *testing.T) {
	t.Parallel()
	for i, how := range readers() {
		t.Run(how.id, func(t *testing.T) {
			t.Parallel()
			s, a := how.start(t, 110+i)
			how.other(a)
			typed := firstTyped()
			_, work := s.work(t, "jellyfin, "+how.id, typed, nil)
			out := s.carry(t, work, typed)
			left := fmt.Sprintf("%+v %+v", out.Left, s.points)
			if out.Result != history.Worked || !strings.Contains(left, how.name+" has another login already") || !strings.Contains(left, how.unlogged) {
				t.Errorf("got %+v", out)
			}
			if a.password != "not-the-one-typed" || len(a.libraries) > 0 || len(a.keys) > 0 {
				t.Errorf("Croft changed something: %+v", a)
			}
			silent(t, s, work, out)
		})
	}
}

// Without a login, Croft leaves the app alone and says what is left.
func TestReadersWithoutALogin(t *testing.T) {
	t.Parallel()
	for i, how := range readers() {
		t.Run(how.id, func(t *testing.T) {
			t.Parallel()
			s, _ := how.start(t, 120+i)
			_, work := s.work(t, "jellyfin, "+how.id, nil, nil)
			if left := about(work.Finish, how.name); !strings.HasPrefix(left, how.unlogged) {
				t.Errorf("Croft leaves %q, want %q", left, how.unlogged)
			}
			if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(out.Left) > 0 || len(s.calls) > 0 {
				t.Errorf("got %+v, after %q", out, s.calls)
			}
		})
	}
}

// An app can refuse a name or a password. Croft then says so, and leaves the app closed.
func TestReadersRefuse(t *testing.T) {
	t.Parallel()
	all := map[string]aReader{}
	for _, how := range readers() {
		all[how.id] = how
	}
	for i, tt := range []struct {
		name, id, as, password string
		change                 func(*freshStack, *reader)
		want                   string
	}{
		{name: "a space in the name", id: "kavita", as: "sam smith", want: "Kavita didn't accept your login, and answered with HTTP status 400"},
		{name: "a password that no header holds", id: "komga", password: "пароль-пароль", want: "Komga can't take a login with these characters."}, //nolint:gosec // The password is made up.
		{name: "a library that isn't kept", id: "audiobookshelf", change: func(_ *freshStack, a *reader) { a.forgets = true }, want: "it doesn't have your library of audiobooks now"},
		{name: "no key", id: "audiobookshelf", change: func(s *freshStack, _ *reader) { s.answer["POST /api/api-keys"] = 403 }, want: "Audiobookshelf made no key for Croft"},
		{name: "no scan", id: "audiobookshelf", change: func(s *freshStack, _ *reader) { s.answer["POST /api/libraries/lib-0/scan"] = 500 }, want: "but hasn't looked through it yet"},
		{name: "the known password stays", id: "calibre-web", change: func(s *freshStack, _ *reader) { s.answer["POST /admin/user/1"] = 200 }, want: "Calibre-Web didn't take your login"},
		{name: "the known login is the typed one", id: "calibre-web-automated", as: "admin", password: "admin123", want: "Calibre-Web Automated took your login, but it isn't set up now"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s, a := all[tt.id].start(t, 130+i)
			if tt.change != nil {
				tt.change(s, a)
			}
			typed := firstTyped()
			if tt.as != "" {
				typed["login.name"] = tt.as
			}
			if tt.password != "" {
				typed["login.password"] = tt.password
			}
			_, work := s.work(t, "jellyfin, "+tt.id, typed, nil)
			out := s.carry(t, work, typed)
			if left := fmt.Sprintf("%+v", out.Left); out.Result != history.Worked || !strings.Contains(left, tt.want) {
				t.Errorf("got %+v\nafter %s", out, strings.Join(s.calls, "\n"))
			}
			silent(t, s, work, out)
		})
	}
}

// Letters such as é work in Komga, whose server reads a header in its own way.
func TestKomgaReadsTheHeader(t *testing.T) {
	t.Parallel()
	how := readers()[2]
	s, a := how.start(t, 140)
	typed := map[string]string{"login.name": "Zoë O'Neil", "login.password": "café-au-lait"} //nolint:gosec // The password is made up.
	_, work := s.work(t, "jellyfin, komga", typed, nil)
	if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 || a.password != "café-au-lait" || a.name != "zo.o.neil@croft.invalid" {
		t.Errorf("got %+v, and the login %q with %q", out, a.name, a.password)
	}
	if left := about(work.Finish, "Komga"); !strings.Contains(left, " as zo.o.neil@croft.invalid.") {
		t.Errorf("Croft says %q", left)
	}
}

// A media server gets a library of music if an app in the stack makes the folder,
// and only one, whichever apps those are.
func TestMusicLibrary(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		apps string
		want int
	}{
		{"jellyfin", 0},
		{"jellyfin, navidrome", 1},
		{"jellyfin, prowlarr, sabnzbd, lidarr", 1},
		{"jellyfin, prowlarr, sabnzbd, lidarr, navidrome", 1},
		{"emby", 0},
		{"emby, navidrome", 1},
	} {
		s := emptyFresh()
		s.look = s.world.config(t)
		_, work := s.work(t, tt.apps, firstTyped(), nil)
		var got []engine.Step
		for _, step := range work.Steps {
			if step.Entry != nil && step.Entry.What == "your library of music" {
				got = append(got, step)
			}
		}
		if len(got) != tt.want {
			t.Errorf("%s: Croft adds %d libraries of music, want %d", tt.apps, len(got), tt.want)
		}
		if len(got) > 0 && !strings.Contains(got[0].Command(), "/data/library/music") && !strings.Contains(got[0].Command(), "%2Fdata%2Flibrary%2Fmusic") {
			t.Errorf("%s: Croft sends %s", tt.apps, got[0].Command())
		}
	}
}
