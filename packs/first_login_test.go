package packs_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/internal/signin"
	"github.com/jackellisw/croft/packs"
)

// What the person typed, and what an app may never tell anyone else.
const (
	ownerName, ownerPassword = "sam", "made-up-password-1"
	croftsKey                = "made-up-key-of-croft"
	seerrsKey                = "made-up-key-of-seerr"
	aToken                   = "made-up-token-"
)

// A freshStack is a new stack whose apps wait for their first login. They follow
// the sources that the packs link, at the commits named there.
type freshStack struct {
	mu    sync.Mutex
	world world
	look  engine.Config
	// The media server. It has a user without a password from the first call on.
	hasUser, complete bool
	name, password    string
	tokens            []string
	keys              []m
	libraries         []m
	signedIn          int
	// The request manager. owner is the login that came first.
	owner, server string
	port          any
	known         []m
	initialized   bool
	managers      map[string][]m
	// profiles are the quality profiles of the film and series managers, and delay
	// how many minutes each waits before it downloads something.
	profiles map[string][]string
	delay    map[string]int
	// The film and series managers.
	roots, tells, loads map[string][]any
	// folders are the ones that the apps can see.
	folders []string
	// answer replaces what an app says to a call such as "POST /Startup/User".
	answer map[string]int
	// hosts are the settings of the managers that have the login.
	hosts  map[string]m
	calls  []string
	told   []string
	points []change.Point
}

// A pretendApp is one of the apps in a freshStack.
type pretendApp struct {
	id, image string
	serve     func(http.ResponseWriter, *http.Request, m)
}

// newFresh starts the apps. n makes the addresses differ from those of other tests.
func newFresh(t *testing.T, n int) *freshStack {
	t.Helper()
	s := emptyFresh()
	s.start(t, n, []pretendApp{
		{"jellyfin", "ghcr.io/linuxserver/jellyfin", s.jellyfin},
		{"seerr", "ghcr.io/seerr-team/seerr", s.seerr},
		{"radarr", "ghcr.io/linuxserver/radarr", s.manager("radarr")},
		{"sonarr", "ghcr.io/linuxserver/sonarr", s.manager("sonarr")},
	})
	return s
}

func emptyFresh() *freshStack {
	s := &freshStack{
		managers: map[string][]m{"radarr": {}, "sonarr": {}}, roots: map[string][]any{}, tells: map[string][]any{}, loads: map[string][]any{}, answer: map[string]int{}, hosts: map[string]m{},
		folders:  []string{"/data/library/films", "/data/library/tv", "/data/library/music"},
		profiles: map[string][]string{"radarr": {"Any", "SD", "HD-720p", "HD-1080p"}, "sonarr": {"Any", "SD", "HD-720p", "HD-1080p"}}, delay: map[string]int{},
	}
	s.world = world{ports: map[string]int{}, files: map[string]string{"croft-seerr": "seerr-key", "croft-radarr": "radarr-key", "croft-sonarr": "sonarr-key"}, keys: map[string]string{}}
	return s
}

func (s *freshStack) start(t *testing.T, n int, apps []pretendApp) {
	t.Helper()
	s.startAt(t, n, 1, apps)
}

// startAt starts apps next to the ones that run. The first gets this address.
func (s *freshStack) startAt(t *testing.T, n, first int, apps []pretendApp) {
	t.Helper()
	for i, app := range apps {
		ip := fmt.Sprintf("127.44.%d.%d", n, first+i)
		s.world.ports[app.id] = fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			call := r.Method + " " + r.URL.Path
			s.calls = append(s.calls, app.id+" "+call)
			if strings.Contains(r.URL.RawQuery, ownerPassword) || strings.Contains(r.URL.RawQuery, "made-up") {
				t.Errorf("%s has a secret in its address", call)
			}
			var body m
			sent, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(sent, &body)
			r.Body = io.NopCloser(bytes.NewReader(sent)) // Some apps take a form.
			if status := s.answer[call]; status != 0 {
				reply(w, status, m{"message": fmt.Sprint("no, ", body["Password"], body["password"])}) // The worst that an app can quote.
				return
			}
			app.serve(w, r, body)
		})
		c := box("croft-"+app.id, app.image+":1", "media", ip)
		c["Mounts"] = []m{{"Source": "/nowhere/croft-" + app.id, "Destination": cmp.Or(map[string]string{"seerr": "/app/config", "decypharr": "/app"}[app.id], "/config")}}
		s.world.boxes = append(s.world.boxes, c)
	}
	s.look = s.world.config(t)
}

// has reports whether an app is in the pretend stack.
func (s *freshStack) has(container string) bool {
	return s.world.ports[strings.TrimPrefix(container, "croft-")] != 0
}

func reply(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	if body != nil {
		_ = json.NewEncoder(w).Encode(body)
	}
}

// lets reports whether a token or key opens the media server.
func (s *freshStack) lets(token string) bool {
	return slices.Contains(s.tokens, token) || slices.ContainsFunc(s.keys, func(k m) bool { return k["AccessToken"] == token })
}

func (s *freshStack) jellyfin(w http.ResponseWriter, r *http.Request, body m) {
	header := r.Header.Get("Authorization")
	_, token, _ := strings.Cut(header, `Token="`)
	token = strings.TrimSuffix(token, `"`)
	call := r.Method + " " + r.URL.Path
	switch call {
	case "GET /System/Info/Public":
		reply(w, 200, m{"ProductName": "Jellyfin Server", "StartupWizardCompleted": s.complete})
		return
	case "POST /Users/AuthenticateByName":
		for _, part := range []string{"Client=", "Device=", "DeviceId=", "Version="} {
			if !strings.Contains(header, part) {
				reply(w, 400, nil)
				return
			}
		}
		if s.password == "" || body["Username"] != s.name || body["Pw"] != s.password {
			reply(w, 401, nil)
			return
		}
		s.signedIn++
		s.tokens = append(s.tokens, aToken+strconv.Itoa(s.signedIn))
		reply(w, 200, m{"AccessToken": s.tokens[len(s.tokens)-1]})
		return
	}
	// A key that isn't right closes even what is open to all.
	if token != "" && !s.lets(token) || token == "" && (s.complete || strings.HasPrefix(r.URL.Path, "/Auth/") || r.URL.Path == "/System/Configuration") {
		reply(w, 401, nil)
		return
	}
	switch call {
	case "GET /Startup/User":
		s.hasUser = true
		reply(w, 200, m{"Name": "root"})
	case "POST /Startup/User":
		switch {
		case !s.hasUser:
			reply(w, 404, nil)
		case s.password != "":
			reply(w, 403, nil)
		default:
			s.name, s.password = body["Name"].(string), body["Password"].(string)
			reply(w, 204, nil)
		}
	case "POST /Startup/Complete":
		s.complete = true
		reply(w, 204, nil)
	case "GET /Auth/Keys":
		reply(w, 200, m{"Items": append([]m{}, s.keys...)})
	case "POST /Auth/Keys":
		s.keys = append(s.keys, m{"AppName": r.URL.Query().Get("app"), "AccessToken": croftsKey})
		reply(w, 204, nil)
	case "POST /Sessions/Logout":
		s.tokens = slices.DeleteFunc(s.tokens, func(t string) bool { return t == token })
		reply(w, 204, nil)
	case "GET /System/Configuration":
		reply(w, 200, m{})
	case "GET /Library/VirtualFolders":
		reply(w, 200, append([]m{}, s.libraries...))
	case "POST /Library/VirtualFolders":
		q := r.URL.Query()
		if !slices.Contains(s.folders, q.Get("paths")) {
			reply(w, 400, nil)
			return
		}
		s.libraries = append(s.libraries, m{
			"ItemId": strconv.Itoa(len(s.libraries)), "Name": q.Get("name"), "CollectionType": q.Get("collectionType"), "Locations": []string{q.Get("paths")},
			"LibraryOptions": body["LibraryOptions"], "scan": q.Get("refreshLibrary"),
		})
		reply(w, 204, nil)
	default:
		reply(w, 404, nil)
	}
}

func (s *freshStack) seerr(w http.ResponseWriter, r *http.Request, body m) {
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1")
	switch call {
	case "GET /settings/public":
		reply(w, 200, m{"initialized": s.initialized})
		return
	case "POST /auth/jellyfin":
		host, _ := body["hostname"].(string)
		switch {
		case s.server != "" && host != "":
			reply(w, 500, m{"error": "Jellyfin hostname already configured"})
		case s.server == "" && host == "":
			reply(w, 500, m{"error": "No hostname provided."})
		case body["username"] != s.name || body["password"] != s.password || s.password == "":
			reply(w, 401, m{"message": "INVALID_CREDENTIALS"})
		case s.owner == "" && body["serverType"] != 2.0:
			reply(w, 500, m{"message": "NO_ADMIN_USER"})
		default:
			if s.owner == "" {
				s.owner, s.server, s.port = s.name, host, body["port"]
				s.keys = append(s.keys, m{"AppName": "Seerr", "AccessToken": seerrsKey})
			}
			reply(w, 200, m{"id": 1})
		}
		return
	}
	if r.Header.Get("X-Api-Key") != "seerr-key" || s.owner == "" {
		reply(w, 403, m{"error": "You do not have permission to access this endpoint"})
		return
	}
	app, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v1/settings/"), "/")
	switch {
	case call == "POST /settings/initialize":
		s.initialized = true
		reply(w, 200, m{})
	case call == "GET /settings/jellyfin":
		reply(w, 200, m{"ip": s.server, "port": s.port, "apiKey": seerrsKey, "libraries": append([]m{}, s.known...)})
	case call == "POST /settings/jellyfin/library/sync":
		for _, l := range s.libraries {
			kind := map[any]string{"movies": "movie", "tvshows": "show"}[l["CollectionType"]]
			if kind != "" && !slices.ContainsFunc(s.known, func(k m) bool { return k["id"] == l["ItemId"] }) {
				s.known = append(s.known, m{"id": l["ItemId"], "name": l["Name"], "type": kind, "enabled": false})
			}
		}
		if len(s.known) == 0 {
			reply(w, 404, m{"message": "SYNC_ERROR_NO_LIBRARIES"})
			return
		}
		reply(w, 200, s.known)
	case strings.HasPrefix(call, "PUT /settings/jellyfin/library/"):
		for _, k := range s.known {
			if k["id"] == strings.TrimPrefix(rest, "library/") {
				k["enabled"] = body["enabled"]
			}
		}
		reply(w, 200, m{})
	case s.managers[app] == nil:
		reply(w, 404, nil)
	case r.Method == http.MethodGet:
		reply(w, 200, s.managers[app])
	case rest == "test":
		if body["hostname"] != app || body["apiKey"] != app+"-key" || body["port"] != map[string]any{"radarr": 7878.0, "sonarr": 8989.0}[app] {
			reply(w, 500, m{"message": "Failed to connect to " + app})
			return
		}
		reply(w, 200, m{"profiles": s.hasProfiles(app)})
	case r.Method == http.MethodPost:
		s.managers[app] = append(s.managers[app], body)
		reply(w, 201, body)
	}
}

func (s *freshStack) hasProfiles(id string) []m {
	list := []m{}
	for i, name := range s.profiles[id] {
		list = append(list, m{"id": i + 1, "name": name})
	}
	return list
}

func (s *freshStack) manager(id string) func(http.ResponseWriter, *http.Request, m) {
	host := m{"id": 1, "authenticationMethod": "none", "authenticationRequired": "enabled", "username": "", "password": "", "branch": "main"}
	s.hosts[id] = host
	return func(w http.ResponseWriter, r *http.Request, body m) {
		if r.URL.Path == "/" {
			if host["authenticationMethod"] == "none" {
				reply(w, 200, nil)
				return
			}
			w.Header().Set("Location", "/login?returnUrl=%2F")
			reply(w, 302, nil)
			return
		}
		lists := map[string]map[string][]any{"/api/v3/rootfolder": s.roots, "/api/v3/notification": s.tells, "/api/v3/downloadclient": s.loads}
		list := lists[r.URL.Path]
		switch {
		case r.Header.Get("X-Api-Key") != id+"-key":
			reply(w, 401, nil)
		case r.Method+r.URL.Path == "GET/api/v3/config/host":
			reply(w, 200, host)
		case r.Method+r.URL.Path == "PUT/api/v3/config/host/1":
			if body["password"] != body["passwordConfirmation"] || body["branch"] != "main" || body["authenticationRequired"] != "enabled" {
				reply(w, 400, []m{{"errorMessage": "Must match"}})
				return
			}
			maps.Copy(host, body)
			reply(w, 202, m{"id": 1})
		case r.Method+r.URL.Path == "GET/api/v3/qualityprofile":
			reply(w, 200, s.hasProfiles(id))
		case r.Method+r.URL.Path == "GET/api/v3/delayprofile":
			reply(w, 200, []m{{"id": 2, "usenetDelay": 5, "torrentDelay": 5, "tags": []int{1}}, {"id": 1, "usenetDelay": s.delay[id], "torrentDelay": s.delay[id], "tags": []int{}}})
		case list == nil:
			reply(w, 404, nil)
		case r.Method == http.MethodGet:
			reply(w, 200, append([]any{}, list[id]...))
		case strings.HasSuffix(r.URL.Path, "notification") && !s.lets(field(body, "apiKey")):
			reply(w, 400, []m{{"errorMessage": "API Key is invalid"}})
		case strings.HasSuffix(r.URL.Path, "rootfolder") && !slices.Contains(s.folders, body["path"].(string)):
			reply(w, 400, []m{{"errorMessage": "Folder does not exist"}})
		default:
			list[id] = append(list[id], body)
			reply(w, 201, body)
		}
	}
}

// field is a setting of a connection in a film or series manager.
func field(body m, name string) string {
	fields, _ := body["fields"].([]any)
	for _, f := range fields {
		if f := f.(m); f["name"] == name {
			return fmt.Sprint(f["value"])
		}
	}
	return ""
}

// firstTyped is what a person types for the first login.
func firstTyped() map[string]string {
	return map[string]string{"login.name": ownerName, "login.password": ownerPassword}
}

// work is the whole plan for a new stack with these apps.
func (s *freshStack) work(t *testing.T, apps string, typed map[string]string, old *setup.Stack) (setup.Stack, setup.Work) {
	t.Helper()
	stack, err := zurgStack(t, apps)
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	there := map[string]bool{}
	if old != nil {
		for _, name := range old.Containers() {
			there[name] = true
		}
	}
	work, err := stack.Work(old, setup.Now{
		Containers: there, Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false },
		SignIns: engine.SignIns{Folder: signin.Folder(t.TempDir()), Typed: typed},
	})
	if err != nil {
		t.Fatal(err)
	}
	return stack, work
}

// carry does the steps that are about the apps. Docker is only pretend.
func (s *freshStack) carry(t *testing.T, work setup.Work, typed map[string]string) change.Outcome {
	t.Helper()
	work.Steps = slices.DeleteFunc(slices.Clone(work.Steps), func(step engine.Step) bool {
		return step.Do != engine.WaitFor && step.Do != engine.MakeInMount && (step.Do != engine.Add && step.Do != engine.ShareQuality || !s.has(step.Container) || step.Entry.KeyOf != "" && !s.has(step.Entry.KeyOf))
	})
	return s.carryAll(t, work, typed)
}

// carryAll does every step, for a test that has only the ones it wants.
func (s *freshStack) carryAll(t *testing.T, work setup.Work, typed map[string]string) change.Outcome {
	t.Helper()
	plan := change.Build(change.Plan{Title: "Build a new stack.", Done: "Your apps are running.", Steps: work.Steps})
	for _, step := range plan.Steps {
		if strings.Contains(step.Say()+step.Command(), ownerPassword) {
			t.Errorf("the plan shows the password: %s", step.Command())
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "password.json")
	approvaltest.Save(t, file, "a good one")
	yes, err := approval.Give(file, "a good one", plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s.calls, s.told, s.points = nil, nil, nil
	out, err := change.Changer{
		Look: func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
		Docker: func(_ context.Context, args ...string) (string, error) {
			if _, folder, made := strings.Cut(args[len(args)-1], "zurg/"); made {
				s.folders = append(s.folders, "/data/streams/zurg/"+folder)
			}
			return "", nil
		},
		Open: func(ctx context.Context, container string) (engine.Door, error) {
			return engine.Open(ctx, s.look, container)
		},
		Keep:  func(container, key string) error { s.world.keys[container] = key; return nil },
		Ready: func(context.Context, string) (bool, error) { return true, nil }, Forget: func() { clear(typed) },
		Reach: func(p change.Point) { s.points = append(s.points, p) }, Tell: func(say string) { s.told = append(s.told, say) },
		Typed: typed, Log: log, Settle: time.Second, Pause: time.Millisecond, Down: time.Hour, Longest: time.Minute, Between: time.Millisecond,
	}.Apply(t.Context(), plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	s.quiet(t, dir, work, out)
	return out
}

// quiet fails if a secret got into anything that Croft says or writes.
func (s *freshStack) quiet(t *testing.T, dir string, work setup.Work, out change.Outcome) {
	t.Helper()
	said := fmt.Sprintf("%+v %+v %+v", work, out, s.points) + strings.Join(s.told, "\n")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(dir, f.Name())) //nolint:gosec // The test made this folder.
		if err != nil {
			t.Fatal(err)
		}
		said += string(data)
	}
	for _, secret := range []string{ownerPassword, croftsKey, seerrsKey, aToken, "radarr-key", goodCode, serversKey} {
		if strings.Contains(said, secret) {
			t.Errorf("Croft wrote down %s", secret)
		}
	}
}

const firstApps = "seerr, sonarr, radarr, prowlarr, lidarr, sabnzbd, jellyfin"

func TestFirstLogin(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 1)
	typed := firstTyped()
	stack, work := s.work(t, firstApps, typed, nil)
	// Whoever is first gets such an app, so nothing comes between the start and the login.
	up := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Do == engine.ComposeAll })
	if next := work.Steps[up+1 : up+3]; next[0].Container != "croft-jellyfin" || next[1].Container != "croft-seerr" || next[0].Entry.Login == nil || next[1].Entry.Login == nil {
		t.Errorf("after the start come %+v", next)
	}
	if left := strings.Join(work.Finish, "\n"); strings.Contains(left, "Jellyfin") || strings.Contains(left, "Seerr") {
		t.Errorf("Croft leaves this to the person: %s", left)
	}
	if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}

	if s.name != ownerName || s.password != ownerPassword || !s.complete || s.world.keys["croft-jellyfin"] != croftsKey || len(s.tokens) != 0 {
		t.Errorf("Jellyfin has the login %q, is set up %t, Croft has the key %q, and %d sessions are open", s.name, s.complete, s.world.keys["croft-jellyfin"], len(s.tokens))
	}
	got := map[string]string{}
	for _, l := range s.libraries {
		got[l["Name"].(string)] = fmt.Sprint(l["CollectionType"], l["Locations"], l["LibraryOptions"], l["scan"])
	}
	// A folder on a disk is watched, and Croft never starts a scan.
	options := " map[EnableChapterImageExtraction:false EnableRealtimeMonitor:true EnableTrickplayImageExtraction:false]false"
	for name, want := range map[string]string{
		"Films": "movies [/data/library/films]" + options, "Shows": "tvshows [/data/library/tv]" + options,
		"Music": "music [/data/library/music] map[EnableRealtimeMonitor:true]false",
	} {
		if strings.ReplaceAll(got[name], " ", "") != strings.ReplaceAll(want, " ", "") {
			t.Errorf("%s is %s, want %s", name, got[name], want)
		}
	}

	if s.owner != ownerName || s.server != "jellyfin" || s.port != 8096.0 || !s.initialized {
		t.Errorf("Seerr belongs to %q, uses %s:%v, and is set up %t", s.owner, s.server, s.port, s.initialized)
	}
	if len(s.known) != 2 || s.known[0]["enabled"] != true || s.known[1]["enabled"] != true {
		t.Errorf("Seerr looks at %v", s.known)
	}
	for id, folder := range map[string]string{"radarr": "/data/library/films", "sonarr": "/data/library/tv"} {
		if len(s.managers[id]) != 1 {
			t.Fatalf("Seerr has %v", s.managers[id])
		}
		b := s.managers[id][0]
		if b["activeProfileId"] != 4.0 || b["activeProfileName"] != "HD-1080p" || b["activeDirectory"] != folder || b["isDefault"] != true || b["is4k"] != false || b["apiKey"] != id+"-key" || b["hostname"] != id {
			t.Errorf("Seerr has %v", b)
		}
		if len(s.tells[id]) != 0 {
			t.Errorf("%s tells Jellyfin about files that it sees by itself", id)
		}
	}

	t.Run("a second time", func(t *testing.T) {
		typed := firstTyped()
		if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 {
			t.Fatalf("got %+v", out)
		}
		for _, call := range s.calls {
			if !strings.Contains(call, " GET ") && call != "seerr POST /api/v1/auth/jellyfin" {
				t.Errorf("Croft did %s again", call)
			}
		}
		if len(s.libraries) != 3 || len(s.keys) != 2 || len(s.managers["radarr"]) != 1 {
			t.Errorf("there are %d libraries, %d keys and %d Radarrs", len(s.libraries), len(s.keys), len(s.managers["radarr"]))
		}
	})

	t.Run("a later plan", func(t *testing.T) {
		text, err := stack.Compose()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), ownerPassword) || strings.Contains(string(text), ownerName) {
			t.Error("the Compose file has the login in it")
		}
		all, err := packs.All()
		if err != nil {
			t.Fatal(err)
		}
		old, err := setup.Written(text, all)
		if err != nil {
			t.Fatal(err)
		}
		// Nobody types the login again.
		_, work := s.work(t, firstApps+", bazarr", nil, &old)
		if left := strings.Join(work.Finish, "\n"); strings.Contains(left, "Jellyfin at") || strings.Contains(left, "Seerr") {
			t.Errorf("Croft leaves this to the person: %s", left)
		}
		for _, step := range work.Steps {
			if step.Entry != nil && (step.Entry.Login != nil || step.Do == engine.Remove) {
				t.Errorf("Croft would %s", step.Say())
			}
		}
	})
}

// Without the login, all of it stays with the person, and Croft calls neither app.
func TestNoFirstLogin(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 2)
	_, work := s.work(t, firstApps, nil, nil)
	left := strings.Join(work.Finish, "\n")
	for _, want := range []string{
		"Open Jellyfin at http://localhost:8096 to make your account. Add /data/library/films as a library of films, and /data/library/tv as one of shows.",
		"Open Seerr at http://localhost:5055 to connect it to your media server, Sonarr and Radarr.",
	} {
		if !strings.Contains(left, want) {
			t.Errorf("Croft doesn't say %q:\n%s", want, left)
		}
	}
	if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(out.Left) > 0 {
		t.Errorf("got %+v", out)
	}
	for _, call := range s.calls {
		if strings.HasPrefix(call, "jellyfin") || strings.HasPrefix(call, "seerr") {
			t.Errorf("Croft did %s", call)
		}
	}
}

// The library comes with a mount, so the media server gets it after the wait.
// It can't watch such a folder, and hears about new files from the others.
func TestFirstLoginInAMount(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 3)
	typed := firstTyped()
	for name, value := range map[string]string{"debrid.service": "torbox", "debrid.token": "t", "dmm.key": "k", "sign-in-zurg.name": "sam", "sign-in-zurg.token": "t"} {
		typed[name] = value
	}
	_, work := s.work(t, "seerr, sonarr, radarr, prowlarr, zurg, jellyfin", typed, nil)
	wait := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Do == engine.WaitFor })
	for i, step := range work.Steps {
		if step.Entry == nil {
			continue
		}
		if step.Entry.Login != nil && i > wait {
			t.Error("Croft would keep the password during the wait")
		}
		if strings.Contains(step.Command(), "/data/streams/") && i < wait && step.Entry.App == "Jellyfin" {
			t.Errorf("Croft would do this too early: %s", step.Command())
		}
	}
	if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 || len(typed) > 0 {
		t.Fatalf("got %+v, and Croft still has %v", out, typed)
	}
	if len(s.libraries) != 2 || len(s.known) != 2 || !s.initialized {
		t.Fatalf("Jellyfin has %v, and Seerr %v", s.libraries, s.known)
	}
	for _, l := range s.libraries {
		if !strings.Contains(fmt.Sprint(l["Locations"]), "/data/streams/zurg/__magic__/") || l["LibraryOptions"].(m)["EnableRealtimeMonitor"] != false {
			t.Errorf("Jellyfin has %v", l)
		}
	}
	for _, id := range []string{"radarr", "sonarr"} {
		if len(s.tells[id]) != 1 {
			t.Fatalf("%s tells %v", id, s.tells[id])
		}
		b := s.tells[id][0].(m)
		if field(b, "host") != "jellyfin" || field(b, "port") != "8096" || field(b, "apiKey") != croftsKey || b["onDownload"] != true || field(b, "updateLibrary") != "true" {
			t.Errorf("%s tells %v", id, b)
		}
	}
}

// Whatever goes wrong, the apps stay, nobody's login is replaced, and Croft says
// what is left.
func TestFirstLoginGoesWrong(t *testing.T) {
	const open, connect = "Open Jellyfin at http://localhost:8096 to make your account.", "Open Seerr at http://localhost:5055 to connect it"
	faster := func(s *freshStack) { s.hasUser, s.complete, s.name, s.password = true, true, "alex", "somebody-else" }
	n := 100 // Each has addresses of its own.
	for name, tt := range map[string]struct {
		spoil func(s *freshStack)
		says  string
		todo  []string
	}{
		"somebody was faster":           {faster, "Jellyfin has another login already, so Croft left it as it is.", []string{open, connect}},
		"somebody is just making one":   {func(s *freshStack) { faster(s); s.complete = false }, "Jellyfin has another login already, so Croft left it as it is.", []string{open, connect}},
		"Jellyfin refuses the login":    {no("POST /Startup/User", 400), `Jellyfin didn't accept your login, and answered with HTTP status 400 and "no, (hidden)<nil>".`, []string{open, connect}},
		"Jellyfin is too slow":          {no("GET /System/Info/Public", 503), "Croft couldn't add your login to Jellyfin: Jellyfin answered with HTTP status 503.", []string{open, connect}},
		"Jellyfin never gets ready":     {no("GET /Startup/User", 503), "Croft couldn't add your login to Jellyfin: Jellyfin answered with HTTP status 503", []string{open, connect}},
		"the setup doesn't close":       {no("POST /Startup/Complete", 500), "Croft couldn't add your login to Jellyfin: Jellyfin answered with HTTP status 500", []string{open, connect}},
		"the login doesn't work":        {no("POST /Users/AuthenticateByName", 500), "Croft couldn't add your login to Jellyfin: Jellyfin answered with HTTP status 500", []string{open, connect}},
		"there is no token":             {no("POST /Users/AuthenticateByName", 200), "Croft couldn't add your login to Jellyfin: croft doesn't understand the answer.", []string{open, connect}},
		"it gives no key":               {no("POST /Auth/Keys", 500), "Croft couldn't add your login to Jellyfin: Jellyfin answered with HTTP status 500", []string{open, connect}},
		"it makes a key and loses it":   {no("POST /Auth/Keys", 204), "Croft couldn't add your login to Jellyfin: Jellyfin made no key for Croft.", []string{open, connect}},
		"a library isn't accepted":      {no("POST /Library/VirtualFolders", 400), "Croft couldn't add your library of films to Jellyfin:", nil},
		"Seerr refuses the login":       {no("POST /api/v1/auth/jellyfin", 403), "Seerr didn't accept your login, and answered with HTTP status 403", []string{connect}},
		"Seerr doesn't reach Jellyfin":  {no("POST /api/v1/auth/jellyfin", 500), "Croft couldn't add your login to Seerr: Seerr answered with HTTP status 500", []string{connect}},
		"Seerr stays on its first page": {no("POST /api/v1/settings/initialize", 500), "Croft couldn't add your login to Seerr: Seerr answered with HTTP status 500", []string{connect}},
		"Seerr finds no libraries":      {no("POST /api/v1/settings/jellyfin/library/sync", 404), "Croft couldn't add your library of films to Seerr:", nil},
		"Seerr can't use Radarr":        {no("POST /api/v1/settings/radarr/test", 500), "Croft couldn't add Radarr to Seerr: Seerr answered with HTTP status 500", nil},
		"Seerr's answer makes no sense": {no("POST /api/v1/settings/radarr/test", 200), "Croft couldn't add Radarr to Seerr:", nil},
	} {
		n++
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newFresh(t, n)
			tt.spoil(s)
			was := s.name + s.password
			typed := firstTyped()
			_, work := s.work(t, firstApps, typed, nil)
			out := s.carry(t, work, typed)
			left := strings.Join(out.Left, "\n")
			if out.Result != history.Worked || !strings.Contains(left, tt.says) {
				t.Errorf("got %s, %q, and left is\n%s", out.Result, out.Say, left)
			}
			var todo []string
			for _, p := range s.points {
				if p.Missed && p.Say != "" {
					todo = append(todo, p.Say)
				}
			}
			if !slices.EqualFunc(todo, tt.todo, strings.HasPrefix) {
				t.Errorf("the person has to do %q", todo)
			}
			if was != "" && s.name+s.password != was {
				t.Error("Croft replaced somebody's login")
			}
			// The rest of the stack doesn't need the login.
			if len(s.roots["radarr"]) != 1 || len(s.roots["sonarr"]) != 1 {
				t.Errorf("the others got %v", s.roots)
			}
		})
	}
}

func no(call string, status int) func(*freshStack) {
	return func(s *freshStack) { s.answer[call] = status }
}

// Croft can be cut off anywhere, and goes on with the same login later.
func TestFirstLoginHalfway(t *testing.T) {
	for i, call := range []string{"POST /Startup/Complete", "POST /Auth/Keys", "POST /Library/VirtualFolders", "POST /api/v1/settings/initialize", "POST /api/v1/settings/radarr"} {
		t.Run(call, func(t *testing.T) {
			t.Parallel()
			s := newFresh(t, 50+i)
			s.answer[call] = 500
			typed := firstTyped()
			_, work := s.work(t, firstApps, typed, nil)
			if out := s.carry(t, work, typed); len(out.Left) == 0 {
				t.Errorf("nothing is left: %+v", out)
			}
			clear(s.answer)
			if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 {
				t.Errorf("got %+v", out)
			}
			if !s.complete || !s.initialized || len(s.libraries) != 3 || len(s.keys) != 2 || len(s.managers["radarr"]) != 1 {
				t.Errorf("%d libraries, %d keys, %d Radarrs", len(s.libraries), len(s.keys), len(s.managers["radarr"]))
			}
		})
	}
}

// Croft's key can be from a server that is gone.
func TestFirstLoginWithAnOldKey(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 6)
	s.world.keys["croft-jellyfin"] = "from-another-time"
	typed := firstTyped()
	_, work := s.work(t, firstApps, typed, nil)
	if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 || s.world.keys["croft-jellyfin"] != croftsKey {
		t.Errorf("got %+v, and Croft has the key %q", out, s.world.keys["croft-jellyfin"])
	}
}
