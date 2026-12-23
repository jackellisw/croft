package packs_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const (
	plexCode  = "claim-made-up-code-123"
	plexToken = "made-up-plex-token" //nolint:gosec // It is made up.
	copierKey = "made-up-key-of-watchstate"
	trialApps = "prowlarr, sabnzbd, radarr, sonarr, seerr"
)

// A side is one of the two pretend media servers. It says yes to every key that
// it gave out. calls has all that isn't a GET.
type side struct {
	id             string
	up, set        bool // up is false before its container starts.
	name, password string
	keys           []string
	libraries      []string
	scanned        bool
	people         []string
	calls          []string
	// copies is how often somebody wrote watch history to it.
	copies int
}

// A copier is a pretend WatchState. Its rules follow the sources that the pack links.
type copier struct {
	up      bool
	login   bool
	servers []m
	env     map[string]any
	// read counts the imports, and faults has what must never happen.
	read   int
	faults []string
}

// A trialStack is a stack with one media server, and another one that comes. All
// steps really happen, apart from those of Docker.
type trialStack struct {
	t        *testing.T
	mu       sync.Mutex
	dir      string
	of, with *side
	copier   *copier
	tells    map[string][]m
	world    world
	look     engine.Config
	stack    setup.Stack
	known    []pack.Pack
	// answer replaces what an app says to a call such as "watchstate POST /v1/api/backends".
	answer map[string]int
	calls  []string
	said   []string
	// late is a code that Plex doesn't take.
	late, plays bool
	wiped       []string
}

// newTrial builds the stack with the first server. n makes its addresses its own.
func newTrial(t *testing.T, n int, of, with string) *trialStack {
	t.Helper()
	s := &trialStack{
		t: t, dir: t.TempDir(), plays: true, tells: map[string][]m{}, answer: map[string]int{},
		of:     &side{id: of, up: true, set: true, name: "sam", keys: []string{"made-up-key-of-" + of}, scanned: true, people: []string{"sam", "Robin"}},
		with:   &side{id: with},
		copier: &copier{env: map[string]any{}},
	}
	s.world = world{ports: map[string]int{}, keys: map[string]string{}, files: map[string]string{
		"croft-radarr": "radarr-key", "croft-sonarr": "sonarr-key", "croft-seerr": "seerr-key", "croft-prowlarr": "prowlarr-key", "croft-sabnzbd": "sabnzbd-key", "croft-watchstate": copierKey,
	}}
	if of == "plex" {
		s.world.files["croft-plex"] = s.of.keys[0]
	} else { // Somebody typed it.
		s.world.keys["croft-"+of] = s.of.keys[0]
	}
	for i, id := range []string{of, with, "watchstate", "radarr", "sonarr"} {
		ip := fmt.Sprintf("127.45.%d.%d", n, i+1)
		s.world.ports[id] = fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) { s.serve(id, w, r) })
		c := box("croft-"+id, "ghcr.io/x/"+id+":1", "media", ip)
		c["Mounts"] = []m{{"Source": "/nowhere/croft-" + id, "Destination": "/config"}}
		s.world.boxes = append(s.world.boxes, c)
	}
	s.look = s.world.config(t)
	s.look.ReadKey = locked(&s.mu, s.look.ReadKey)

	var err error
	if s.known, err = packs.All(); err != nil {
		t.Fatal(err)
	}
	stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s, %s]\n", s.dir+"/media", os.Getuid(), os.Getgid(), trialApps, of), s.known)
	if err != nil {
		t.Fatal(err)
	}
	if of != "plex" { // Somebody signed in to that one by hand.
		if err := stack.Take(firstTyped(), nil); err != nil {
			t.Fatal(err)
		}
	}
	stack.Settle(nil, setup.Now{})
	file, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stack.Folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stack.File(), file, 0o600); err != nil {
		t.Fatal(err)
	}
	s.reload()
	return s
}

// locked keeps the race detector happy: the pretend apps make keys while Croft looks for them.
func locked[T any](mu *sync.Mutex, read func(context.Context, string, string, pack.KeySource) (string, T)) func(context.Context, string, string, pack.KeySource) (string, T) {
	return func(ctx context.Context, root, file string, source pack.KeySource) (string, T) {
		mu.Lock()
		defer mu.Unlock()
		return read(ctx, root, file, source)
	}
}

// reload reads the stack back from its Compose file, as Croft does.
func (s *trialStack) reload() {
	s.t.Helper()
	text, err := os.ReadFile(s.dir + "/media/compose.yaml")
	if err != nil {
		s.t.Fatal(err)
	}
	if s.stack, err = setup.Written(text, s.known); err != nil {
		s.t.Fatal(err)
	}
}

func (s *trialStack) serve(id string, w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	call := r.Method + " " + r.URL.Path
	s.calls = append(s.calls, id+" "+call)
	for _, secret := range []string{ownerPassword, plexCode, "made-up-key"} {
		if strings.Contains(r.URL.RawQuery, secret) {
			s.t.Errorf("%s has a secret in its address", call)
		}
	}
	data, _ := io.ReadAll(r.Body)
	if status := s.answer[id+" "+call]; status != 0 {
		reply(w, status, m{"message": "no, " + string(data)}) // The worst that an app can quote.
		return
	}
	switch id {
	case "watchstate":
		s.copier.serve(s, w, r, data)
	case s.of.id:
		s.of.serve(w, r, data)
	case s.with.id:
		s.with.serve(w, r, data)
	default:
		s.manager(id, w, r, data)
	}
}

func (s *trialStack) manager(id string, w http.ResponseWriter, r *http.Request, data []byte) {
	var body m
	_ = json.Unmarshal(data, &body)
	path, number, one := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/v3/notification"), "/")
	switch {
	case r.Header.Get("X-Api-Key") != id+"-key":
		reply(w, 401, nil)
	case path != "" || !strings.HasPrefix(r.URL.Path, "/api/v3/notification"):
		reply(w, 404, nil)
	case r.Method == http.MethodGet:
		reply(w, 200, append([]m{}, s.tells[id]...))
	case r.Method == http.MethodDelete && one:
		s.tells[id] = slices.DeleteFunc(s.tells[id], func(n m) bool { return strconv.Itoa(n["id"].(int)) == number })
		reply(w, 200, nil)
	case r.Method == http.MethodPost:
		body["id"] = len(s.tells[id]) + 7
		s.tells[id] = append(s.tells[id], body)
		reply(w, 201, body)
	}
}

// token finds the key in a call to any of the three.
func token(r *http.Request) string {
	if _, key, ok := strings.Cut(r.Header.Get("Authorization"), `Token="`); ok {
		return strings.TrimSuffix(key, `"`)
	}
	return cmp.Or(r.Header.Get("X-Emby-Token"), r.Header.Get("X-Plex-Token"))
}

func (d *side) serve(w http.ResponseWriter, r *http.Request, data []byte) {
	if !d.up {
		reply(w, 503, nil)
		return
	}
	if r.Method != http.MethodGet {
		d.calls = append(d.calls, r.Method+" "+r.URL.Path)
	}
	var body m
	_ = json.Unmarshal(data, &body)
	signed := slices.Contains(d.keys, token(r))
	if d.id == "plex" {
		d.plex(w, r, signed)
		return
	}
	emby := d.id == "emby"
	call := r.Method + " " + r.URL.Path
	switch {
	case call == "GET /System/Info/Public":
		reply(w, 200, m{"ProductName": "Jellyfin Server", "StartupWizardCompleted": d.set, "Id": "x"})
	case call == "POST /Users/AuthenticateByName":
		if d.password == "" || body["Username"] != d.name || body["Pw"] != d.password {
			reply(w, 401, nil)
			return
		}
		d.keys = append(d.keys, "made-up-key-of-a-session")
		reply(w, 200, m{"AccessToken": "made-up-key-of-a-session"}) //nolint:gosec // It is made up.
	case strings.HasPrefix(r.URL.Path, "/Startup/") && d.set:
		reply(w, 401, nil)
	case call == "POST /Startup/User":
		d.name, d.password = fmt.Sprint(body["Name"]), fmt.Sprint(body["Password"])
		reply(w, 204, nil)
	case call == "POST /Startup/Complete":
		d.set, d.people = true, []string{d.name}
		reply(w, 204, nil)
	case strings.HasPrefix(r.URL.Path, "/Startup/"):
		reply(w, 200, m{"Name": "root"})
	case !signed:
		reply(w, 401, nil)
	case call == "GET /Auth/Keys":
		keys := []m{}
		for _, k := range d.keys {
			if k != "made-up-key-of-a-session" {
				keys = append(keys, m{"AppName": "Croft", "AccessToken": k})
			}
		}
		reply(w, 200, m{"Items": keys})
	case call == "POST /Auth/Keys":
		d.keys = append(d.keys, "made-up-key-of-"+d.id)
		reply(w, 204, nil)
	case call == "POST /Sessions/Logout":
		d.keys = slices.DeleteFunc(d.keys, func(k string) bool { return k == "made-up-key-of-a-session" })
		reply(w, 204, nil)
	case call == "GET /Library/VirtualFolders", call == "GET /Library/VirtualFolders/Query":
		list := []m{}
		for _, at := range d.libraries {
			list = append(list, m{"Name": at, "Locations": []string{at}})
		}
		if emby {
			reply(w, 200, m{"Items": list})
			return
		}
		reply(w, 200, list)
	case call == "POST /Library/VirtualFolders":
		at := r.URL.Query().Get("paths")
		if emby {
			at = body["LibraryOptions"].(m)["PathInfos"].([]any)[0].(m)["Path"].(string)
		}
		d.libraries = append(d.libraries, at)
		reply(w, 204, nil)
	case call == "POST /Library/Refresh":
		d.scanned = true
		reply(w, 204, nil)
	case call == "GET /ScheduledTasks":
		job := m{"Key": "RefreshLibrary", "State": "Idle"}
		if d.scanned {
			job["LastExecutionResult"] = m{"Status": "Completed"}
		}
		reply(w, 200, []m{job})
	case call == "GET /Users", call == "GET /Users/Query":
		list := []m{}
		for i, name := range d.people {
			list = append(list, m{"Name": name, "Id": strconv.Itoa(i), "Policy": m{"IsAdministrator": i == 0, "IsDisabled": false}})
		}
		if emby {
			reply(w, 200, m{"Items": list})
			return
		}
		reply(w, 200, list)
	case call == "GET /Items":
		list := []m{}
		if d.scanned {
			list = append(list, m{"Name": "Sintel"}, m{"Name": "Big Buck Bunny"})
		}
		reply(w, 200, m{"Items": list})
	default:
		reply(w, 404, nil)
	}
}

func (d *side) plex(w http.ResponseWriter, r *http.Request, signed bool) {
	call := r.Method + " " + r.URL.Path
	if call == "GET /identity" {
		reply(w, 200, m{"MediaContainer": m{"machineIdentifier": "x"}})
		return
	}
	if !signed {
		reply(w, 401, nil)
		return
	}
	switch call {
	case "GET /library/sections/all":
		list := []m{}
		for _, at := range d.libraries {
			list = append(list, m{"title": at, "refreshing": false, "Location": []m{{"path": at}}})
		}
		reply(w, 200, m{"MediaContainer": m{"size": len(list), "Directory": list}})
	case "POST /library/sections":
		d.libraries = append(d.libraries, r.URL.Query().Get("location"))
		d.scanned = true // It begins by itself.
		reply(w, 201, m{})
	case "GET /accounts":
		reply(w, 200, m{"MediaContainer": m{"Account": []m{{"id": 0, "name": ""}, {"id": 1, "name": "sam"}}}})
	case "GET /library/all":
		reply(w, 200, m{"MediaContainer": m{"size": 1, "Metadata": []m{{"title": "Sintel"}}}})
	default:
		reply(w, 404, nil)
	}
}

func (c *copier) server(name string) m {
	i := slices.IndexFunc(c.servers, func(s m) bool { return s["name"] == name })
	if i < 0 {
		return nil
	}
	return c.servers[i]
}

func allows(server m, way string) bool { return server[way].(m)["enabled"] == true }

func (c *copier) fault(say string, args ...any) {
	c.faults = append(c.faults, fmt.Sprintf(say, args...))
}

func (c *copier) serve(s *trialStack, w http.ResponseWriter, r *http.Request, data []byte) {
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/v1/api")
	if !c.up {
		reply(w, 503, nil)
		return
	}
	switch call {
	case "GET /system/healthcheck":
		reply(w, 200, m{"status": "ok"})
		return
	case "GET /system/auth/has_user":
		if !c.login {
			w.WriteHeader(204)
			return
		}
		reply(w, 200, m{"oidc_available": false})
		return
	case "POST /system/auth/signup":
		if c.login {
			reply(w, 403, nil)
			return
		}
		c.login = true
		reply(w, 201, nil)
		return
	}
	if r.Header.Get("X-APIKEY") != copierKey {
		reply(w, 401, nil)
		return
	}
	var body m
	_ = json.Unmarshal(data, &body)
	reach := func(address, key any) *side {
		for _, d := range []*side{s.of, s.with} {
			if strings.HasPrefix(fmt.Sprint(address), "http://"+d.id+":") && d.up && slices.Contains(d.keys, fmt.Sprint(key)) {
				return d
			}
		}
		return nil
	}
	switch {
	case call == "GET /backends":
		reply(w, 200, append([]m{}, c.servers...))
	case strings.HasPrefix(call, "POST /backends/users/"):
		if d := reach(body["url"], body["token"]); d == nil {
			reply(w, 500, m{"error": "no"})
			return
		}
		reply(w, 200, []m{{"id": 1, "name": "sam", "admin": true, "disabled": false}, {"id": 2, "name": "Robin", "admin": false, "disabled": false}})
	case call == "POST /backends":
		if c.server(fmt.Sprint(body["name"])) != nil || body["user"] == nil {
			reply(w, 409, nil)
			return
		}
		for _, way := range []string{"import", "export"} {
			body[way].(m)["lastSync"] = nil
		}
		c.servers = append(c.servers, body)
		reply(w, 201, body)
	case strings.HasPrefix(call, "PATCH /backend/"):
		server := c.server(strings.TrimPrefix(call, "PATCH /backend/"))
		var items []m
		if err := json.Unmarshal(data, &items); err != nil || server == nil {
			reply(w, 400, nil)
			return
		}
		for _, item := range items {
			way, _, _ := strings.Cut(fmt.Sprint(item["key"]), ".")
			server[way].(m)["enabled"] = item["value"]
		}
		reply(w, 200, server)
	case strings.HasPrefix(call, "POST /system/env/"):
		c.env[strings.TrimPrefix(call, "POST /system/env/")] = body["value"]
		reply(w, 200, m{})
	case strings.HasPrefix(call, "DELETE /system/env/"):
		delete(c.env, strings.TrimPrefix(call, "DELETE /system/env/"))
		reply(w, 200, m{})
	case call == "POST /tasks/import/queue":
		c.imports(reach)
		reply(w, 202, m{})
	case call == "POST /tasks/export/queue":
		c.exports(s, reach)
		reply(w, 202, m{})
	default:
		reply(w, 404, nil)
	}
}

func (c *copier) imports(reach func(any, any) *side) {
	for _, server := range c.servers {
		if allows(server, "import") && reach(server["url"], server["token"]) != nil {
			c.read++
			server["import"].(m)["lastSync"] = "2026-12-23T10:00:00+00:00"
		}
	}
}

// exports writes to the servers that the arguments name, or to all with export on.
func (c *copier) exports(s *trialStack, reach func(any, any) *side) {
	args, _ := c.env["WS_CRON_EXPORT_ARGS"].(string)
	_, aim, aimed := strings.Cut(args, "-s ")
	if c.read == 0 {
		c.fault("it copied before it had read anything")
	}
	for _, server := range c.servers {
		if aimed && server["name"] != aim || !aimed && !allows(server, "export") {
			continue
		}
		d := reach(server["url"], server["token"])
		if d == nil {
			continue
		}
		forced := strings.Contains(args, "-f") && strings.Contains(args, "-i")
		switch {
		case d == s.of && !s.isMain():
			c.fault("it wrote to %s during the trial", d.id)
		case !d.scanned:
			c.fault("it copied before %s knew its films", d.id)
		case d == s.with && server["export"].(m)["lastSync"] == nil && !forced: // It thinks that a new server's "not watched" is newer.
			c.fault("the first copy to %s skips everything", d.id)
		}
		d.copies++
		server["export"].(m)["lastSync"] = "2026-12-23T10:00:00+00:00"
	}
}

func (s *trialStack) isMain() bool { t := s.stack.Trial(); return t != nil && t.Main }

// hour is what WatchState does by itself every hour, whatever Croft is doing.
func (s *trialStack) hour() {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.copier
	reach := func(address, _ any) *side {
		for _, d := range []*side{s.of, s.with} {
			if strings.HasPrefix(fmt.Sprint(address), "http://"+d.id+":") && d.up {
				return d
			}
		}
		return nil
	}
	if c.up && c.env["WS_CRON_IMPORT"] == true {
		c.imports(reach)
	}
	if c.up && c.env["WS_CRON_EXPORT"] == true {
		c.exports(s, reach)
	}
}

// docker pretends that the apps in the Compose file run now, and no others.
func (s *trialStack) docker(_ context.Context, args ...string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	line := strings.Join(args, " ")
	if i := strings.Index(line, "source="); strings.Contains(line, "-delete") && i >= 0 {
		folder, _, _ := strings.Cut(line[i+len("source="):], ",")
		s.wiped = append(s.wiped, folder)
		if strings.Contains(folder, "/watchstate/") {
			*s.copier = copier{env: map[string]any{}, faults: s.copier.faults}
		}
		if err := os.RemoveAll(folder); err != nil {
			return "", err
		}
		return "", os.MkdirAll(folder, 0o700)
	}
	if !strings.Contains(line, " up ") {
		return "", nil
	}
	text, err := os.ReadFile(s.dir + "/media/compose.yaml")
	if err != nil {
		return "", err
	}
	s.copier.up = strings.Contains(string(text), "croft-watchstate")
	s.with.up = strings.Contains(string(text), "croft-"+s.with.id)
	if s.with.id == "plex" && s.with.up && !s.late && len(s.with.keys) == 0 {
		if code, err := os.ReadFile(s.dir + "/media/settings/plex/config/croft-claim"); err == nil && string(code) == plexCode {
			s.with.keys, s.with.set, s.world.files["croft-plex"] = []string{plexToken}, true, plexToken
		}
	}
	return "", nil
}

// now is what Croft finds on this machine.
func (s *trialStack) now(unfinished bool) setup.Now {
	running := map[string]bool{}
	for _, name := range s.stack.Containers() {
		running[name] = true
	}
	return setup.Now{
		Containers: running, Unfinished: unfinished, Has: func(string) bool { return true },
		Used: func(folder string) bool { inside, _ := os.ReadDir(folder); return len(inside) > 0 },
		Read: func(file string) ([]byte, error) {
			text, err := os.ReadFile(file) //nolint:gosec // The test made this file.
			if errors.Is(err, fs.ErrNotExist) {
				return nil, nil
			}
			return text, err
		},
	}
}

func (s *trialStack) unfinished() bool {
	entries, _, err := history.Read(s.t.Context(), s.dir)
	if err != nil {
		s.t.Fatal(err)
	}
	return change.Unfinished(entries, s.stack.File())
}

// answers is what a person types to approve the trial.
func (s *trialStack) answers() map[string]string {
	return map[string]string{"login.name": ownerName, "login.password": ownerPassword, "code": plexCode}
}

func (s *trialStack) try(t *testing.T) (change.Plan, map[string]string) {
	t.Helper()
	next, err := s.stack.Try(s.with.id, s.known)
	if err != nil {
		t.Fatal(err)
	}
	now := s.now(s.unfinished())
	next.Settle(&s.stack, now)
	work, err := next.Work(&s.stack, now)
	if err != nil {
		t.Fatal(err)
	}
	typed, err := next.Answers(s.answers())
	if err != nil {
		t.Fatal(err)
	}
	if parts := next.TryParts(work.Steps); len(parts) != len(work.Steps) || slices.Contains(parts, "") {
		t.Errorf("the lines are %q", parts)
	}
	// Clearing old settings has to come in the middle of the start. Nothing else may split a line.
	lines := slices.DeleteFunc(next.TryParts(work.Steps), func(part string) bool { return strings.HasPrefix(part, "Clear the settings") })
	lines = slices.Compact(lines)
	for i, line := range lines {
		if slices.Contains(lines[:i], line) {
			t.Errorf("a person reads %q twice", line)
		}
	}
	return planOf(work), typed
}

func planOf(work setup.Work, more ...engine.Step) change.Plan {
	return change.Build(change.Plan{Title: work.Title, Whole: work.Whole, Steps: append(work.Steps, more...), Back: work.Back, Undo: work.Undo, Done: work.Done, Undone: work.Undone})
}

func (s *trialStack) stop(t *testing.T, wipe bool) change.Plan {
	t.Helper()
	next, err := s.stack.Stop(s.known)
	if err != nil {
		t.Fatal(err)
	}
	now := s.now(s.unfinished())
	next.Settle(&s.stack, now)
	work, err := next.Work(&s.stack, now)
	if err != nil {
		t.Fatal(err)
	}
	var more []engine.Step
	if wipe {
		more = s.stack.Wipe()
	}
	if parts := s.stack.StopParts(append(slices.Clone(work.Steps), more...)); slices.Contains(parts, "") {
		t.Errorf("the lines are %q", parts)
	}
	return planOf(work, more...)
}

// changer is what carries out a plan here. It stops dead before the step with
// the number cut, as if somebody pulled the plug.
func (s *trialStack) changer(log *history.Log, typed map[string]string, cut int) change.Changer {
	return change.Changer{
		Look:   func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
		Docker: s.docker,
		Open: func(ctx context.Context, container string) (engine.Door, error) {
			return engine.Open(ctx, s.look, container)
		},
		Plays: func(context.Context, string) error {
			if !s.plays {
				return errors.New("it can't read the file")
			}
			return nil
		},
		Keep: func(container, key string) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.world.keys[container] = key
			return nil
		},
		Ready:  func(ctx context.Context, container string) (bool, error) { return engine.Ready(ctx, s.look, container) },
		Forget: func() { clear(typed) }, Tell: func(say string) { s.said = append(s.said, say) },
		Reach: func(p change.Point) {
			if cut >= 0 && p.Step == cut && (p.Stage == change.Doing || p.Stage == change.Waiting) {
				panic(pulled{})
			}
		},
		Typed: typed, Log: log, Files: s.dir + "/files",
		Settle: 300 * time.Millisecond, Pause: time.Millisecond, Down: time.Hour, Longest: 300 * time.Millisecond, Between: time.Millisecond,
	}
}

type pulled struct{}

// carry approves a plan and does it. A cut plan has no outcome.
func (s *trialStack) carry(t *testing.T, plan change.Plan, typed map[string]string, cut int) (out change.Outcome) {
	t.Helper()
	secret := filepath.Join(s.dir, "password.json")
	if _, err := os.Stat(secret); err != nil {
		approvaltest.Save(t, secret, "a good one")
	}
	yes, err := approval.Give(secret, "a good one", plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	log, err := history.Open(t.Context(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.quiet(t, plan)
	defer s.reload()
	defer func() { _ = log.Close() }()
	defer func() {
		if at := recover(); at != nil && at != (any)(pulled{}) {
			panic(at)
		}
	}()
	out, err = s.changer(log, typed, cut).Apply(t.Context(), plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// restart is Croft that starts again after it was cut off.
func (s *trialStack) restart(t *testing.T) change.Outcome {
	t.Helper()
	log, err := history.Open(t.Context(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.reload()
	defer func() { _ = log.Close() }()
	out, _, err := s.changer(log, nil, -1).FinishMove(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// quiet fails if a secret got into anything but the settings of the app that it is for.
func (s *trialStack) quiet(t *testing.T, plan change.Plan) {
	t.Helper()
	text, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	said := string(text) + strings.Join(s.said, "\n")
	for _, step := range plan.Steps {
		said += step.Say() + step.Command()
	}
	err = filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, "/croft-claim") {
			return err
		}
		data, err := os.ReadFile(path) //nolint:gosec // The test made this folder.
		said += string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{ownerPassword, plexCode, plexToken, "made-up-key", "radarr-key"} {
		if strings.Contains(said, secret) {
			t.Errorf("Croft wrote down %s", secret)
		}
	}
}

// safe fails if anything happened to the first server that it must be safe from.
func (s *trialStack) safe(t *testing.T) {
	t.Helper()
	s.hour()
	if len(s.of.calls) > 0 || s.of.copies > 0 {
		t.Errorf("%s got %q, and %d copies", s.of.id, s.of.calls, s.of.copies)
	}
	if len(s.copier.faults) > 0 {
		t.Errorf("WatchState did wrong: %q", s.copier.faults)
	}
}

// complete fails if the trial isn't all there.
func (s *trialStack) complete(t *testing.T) {
	t.Helper()
	if s.with.copies == 0 || len(s.with.libraries) != 2 || !s.with.set {
		t.Errorf("%s got %d copies, the libraries %q, and is set up %t", s.with.id, s.with.copies, s.with.libraries, s.with.set)
	}
	of, with := s.copier.server(s.of.id), s.copier.server(s.with.id)
	if of == nil || with == nil || !allows(of, "import") || allows(of, "export") || allows(with, "import") || !allows(with, "export") {
		t.Errorf("WatchState has %v", s.copier.servers)
	}
	if s.copier.env["WS_CRON_IMPORT"] != true || s.copier.env["WS_CRON_EXPORT"] != true || s.copier.env["WS_CRON_EXPORT_ARGS"] != nil {
		t.Errorf("WatchState runs with %v", s.copier.env)
	}
	for _, id := range []string{"radarr", "sonarr"} {
		if len(s.tells[id]) != 1 || !strings.Contains(fmt.Sprint(s.tells[id][0]), s.with.id) {
			t.Errorf("%s tells %v", id, s.tells[id])
		}
	}
	if trial := s.stack.Trial(); trial == nil || trial.Main || s.unfinished() {
		t.Errorf("the stack says %+v, and is unfinished %t", trial, s.unfinished())
	}
}

// directions are all the ways to go from one server to another.
func directions(t *testing.T, run func(t *testing.T, n int, of, with string)) {
	t.Helper()
	ids := []string{"jellyfin", "emby", "plex"}
	for i, of := range ids {
		for j, with := range ids {
			if of != with {
				t.Run(of+" to "+with, func(t *testing.T) {
					t.Parallel()
					run(t, i*3+j, of, with)
				})
			}
		}
	}
}

// The whole way: try, make it the main one, go back, and stop.
func TestTrial(t *testing.T) {
	directions(t, func(t *testing.T, n int, of, with string) {
		s := newTrial(t, n, of, with)
		before := s.stack.Text()
		plan, typed := s.try(t)
		if len(plan.Back) == 0 || !plan.Whole {
			t.Fatalf("the plan is %+v", plan)
		}
		for _, step := range plan.Steps {
			if step.Container == "croft-"+of || step.Do == engine.Remove || step.Entry != nil && step.Entry.App == "Prowlarr" {
				t.Errorf("a trial would %s", step.Say())
			}
		}
		if out := s.carry(t, plan, typed, -1); out.Result != history.Worked || len(out.Left) > 0 || len(typed) > 0 {
			t.Fatalf("got %+v, and Croft still has %d typed values", out, len(typed))
		}
		s.complete(t)
		s.safe(t)
		compose := s.stack.Text()
		if !strings.Contains(compose, s.dir+"/media/data/library:/data/library:ro") || strings.Count(compose, "/data/library:ro") != 2 {
			t.Errorf("the library isn't read-only for both:\n%s", compose)
		}

		change := func(main bool) {
			t.Helper()
			work, err := s.stack.Switch(main, s.now(false))
			if err != nil {
				t.Fatal(err)
			}
			if out := s.carry(t, planOf(work), nil, -1); out.Result != history.Worked {
				t.Fatalf("got %+v", out)
			}
		}
		change(true)
		if !allows(s.copier.server(of), "export") || !allows(s.copier.server(with), "import") || s.stack.Main() != "croft-"+with {
			t.Errorf("after the switch, WatchState has %v, and the main one is %s", s.copier.servers, s.stack.Main())
		}
		s.hour()
		if s.of.copies != 1 {
			t.Errorf("the first server got %d copies", s.of.copies)
		}
		change(false)
		if allows(s.copier.server(of), "export") || allows(s.copier.server(with), "import") || s.stack.Main() != "croft-"+of {
			t.Errorf("after going back, WatchState has %v, and the main one is %s", s.copier.servers, s.stack.Main())
		}
		s.hour()
		if s.of.copies != 1 || len(s.of.calls) > 0 || len(s.copier.faults) > 0 {
			t.Errorf("the first server got %q and %d copies, and %q went wrong", s.of.calls, s.of.copies, s.copier.faults)
		}

		stop := s.stop(t, true)
		for _, step := range stop.Steps {
			if step.Container == "croft-"+of || step.Do == engine.Add {
				t.Errorf("stopping would %s", step.Say())
			}
		}
		if out := s.carry(t, stop, nil, -1); out.Result != history.Worked {
			t.Fatalf("got %+v", out)
		}
		if s.stack.Text() != before || s.with.up || s.copier.up || len(s.tells["radarr"])+len(s.tells["sonarr"]) > 0 {
			t.Errorf("after stopping, the others tell %v, and the stack is\n%s", s.tells, s.stack.Text())
		}
		if want := []string{s.dir + "/media/settings/" + with + "/config", s.dir + "/media/settings/watchstate/config"}; !slices.Equal(s.wiped, want) {
			t.Errorf("Croft deleted %q, want %q", s.wiped, want)
		}
		if len(s.of.calls) > 0 {
			t.Errorf("%s got %q", of, s.of.calls)
		}
	})
}

// Croft can lose its power before any step. The first server never notices, and
// a second try gets there.
func TestTrialCutOff(t *testing.T) {
	probe := newTrial(t, 20, "jellyfin", "plex")
	plan, _ := probe.try(t)
	for cut := range plan.Steps {
		t.Run(strconv.Itoa(cut+1), func(t *testing.T) {
			t.Parallel()
			s := newTrial(t, 100+cut, "jellyfin", "plex")
			before := s.stack.Text()
			plan, typed := s.try(t)
			s.carry(t, plan, typed, cut)
			s.safe(t)
			out := s.restart(t)
			s.safe(t)
			if cut < plan.Late() && (s.stack.Text() != before || out.Result != history.Undone && out.Result != history.Failed) {
				t.Errorf("Croft started again, and got %+v with\n%s", out, s.stack.Text())
			}
			if cut >= plan.Late() && s.stack.Trial() == nil {
				t.Error("the trial is gone, and only its last steps were left")
			}
			plan, typed = s.try(t)
			if out := s.carry(t, plan, typed, -1); out.Result != history.Worked {
				t.Fatalf("the second time: %+v", out)
			}
			s.complete(t)
			s.safe(t)
		})
	}
}

// Whatever answers wrong, Croft goes back, or says what is left. Then the same
// thing again works.
func TestTrialGoesWrong(t *testing.T) {
	for i, tt := range []struct {
		of, with, call string
		status         int
		says           string
		left           bool
	}{
		{"jellyfin", "emby", "emby POST /Startup/User", 400, "Emby didn't accept your login", false},
		{"jellyfin", "emby", "emby POST /Auth/Keys", 500, "Emby answered with HTTP status 500", false},
		{"emby", "jellyfin", "jellyfin POST /Library/VirtualFolders", 500, "croft couldn't add your library of films to Jellyfin", false},
		{"jellyfin", "plex", "plex POST /library/sections", 400, "Plex didn't accept it", false},
		{"jellyfin", "plex", "radarr POST /api/v3/notification", 400, "Radarr didn't accept it", false},
		{"plex", "jellyfin", "watchstate POST /v1/api/system/auth/signup", 400, "WatchState didn't accept your login", false},
		{"plex", "jellyfin", "watchstate POST /v1/api/backends/users/plex", 500, "WatchState answered with HTTP status 500", false},
		{"jellyfin", "plex", "watchstate POST /v1/api/backends", 500, "WatchState didn't accept it", false},
		{"jellyfin", "plex", "watchstate POST /v1/api/tasks/import/queue", 500, "WatchState answered with HTTP status 500", false},
		{"jellyfin", "plex", "watchstate POST /v1/api/tasks/import/queue", 202, "WatchState didn't finish it in time", false},
		{"jellyfin", "emby", "emby POST /Library/Refresh", 500, "Emby answered with HTTP status 500", false},
		{"jellyfin", "plex", "plex GET /library/sections/all", 500, "", false},
		{"jellyfin", "plex", "watchstate POST /v1/api/system/env/WS_CRON_EXPORT_ARGS", 500, "WatchState answered with HTTP status 500", true},
		{"jellyfin", "plex", "watchstate POST /v1/api/tasks/export/queue", 202, "WatchState didn't finish it in time", true},
		{"jellyfin", "plex", "watchstate DELETE /v1/api/system/env/WS_CRON_EXPORT_ARGS", 500, "WatchState answered with HTTP status 500", true},
		{"jellyfin", "plex", "watchstate POST /v1/api/system/env/WS_CRON_EXPORT", 500, "WatchState answered with HTTP status 500", true},
	} {
		t.Run(fmt.Sprint(tt.call, " ", tt.status), func(t *testing.T) {
			t.Parallel()
			s := newTrial(t, 30+i, tt.of, tt.with)
			before := s.stack.Text()
			s.answer[tt.call] = tt.status
			plan, typed := s.try(t)
			out := s.carry(t, plan, typed, -1)
			switch {
			case !strings.Contains(strings.ToLower(out.Say), strings.ToLower(tt.says)):
				t.Errorf("Croft says %q", out.Say)
			case tt.left && (out.Result != history.Unfinished || s.stack.Trial() == nil):
				t.Errorf("got %+v", out)
			case !tt.left && (out.Result != history.Undone || s.stack.Text() != before || len(s.tells["radarr"]) > 0):
				t.Errorf("got %+v, and Radarr tells %v, with\n%s", out, s.tells["radarr"], s.stack.Text())
			}
			s.safe(t)
			clear(s.answer)
			plan, typed = s.try(t)
			if out := s.carry(t, plan, typed, -1); out.Result != history.Worked {
				t.Fatalf("the second time: %+v", out)
			}
			s.complete(t)
			s.safe(t)
		})
	}
}

// A code from Plex works for four minutes, and somebody can be too slow.
func TestTrialWithALateCode(t *testing.T) {
	t.Parallel()
	s := newTrial(t, 60, "jellyfin", "plex")
	s.late = true
	before := s.stack.Text()
	plan, typed := s.try(t)
	out := s.carry(t, plan, typed, -1)
	if out.Result != history.Undone || !strings.Contains(out.Say, "Plex didn't take the code. It works for only 4 minutes") || s.stack.Text() != before {
		t.Errorf("got %+v", out)
	}
	s.safe(t)
	s.late = false
	plan, typed = s.try(t)
	if out := s.carry(t, plan, typed, -1); out.Result != history.Worked {
		t.Fatalf("with a new code: %+v", out)
	}
	s.complete(t)
}

// WatchState can have settings from an earlier trial, in which it wrote to both
// servers. It starts from nothing the next time.
func TestTrialAfterATrial(t *testing.T) {
	t.Parallel()
	s := newTrial(t, 61, "jellyfin", "emby")
	plan, typed := s.try(t)
	s.carry(t, plan, typed, -1)
	work, err := s.stack.Switch(true, s.now(false))
	if err != nil {
		t.Fatal(err)
	}
	s.carry(t, planOf(work), nil, -1)
	if err := os.WriteFile(s.dir+"/media/settings/watchstate/config/servers.yaml", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.carry(t, s.stop(t, false), nil, -1)
	if len(s.wiped) > 0 || !allows(s.copier.server("jellyfin"), "export") {
		t.Fatalf("Croft deleted %q, and WatchState has %v", s.wiped, s.copier.servers)
	}
	copies := s.of.copies
	plan, typed = s.try(t)
	for i := range plan.Steps { // It would write in the first hour, if it could.
		if plan.Steps[i].Do == engine.ComposeAll && !slices.ContainsFunc(plan.Steps[:i], func(step engine.Step) bool { return step.Do == engine.Wipe }) {
			t.Error("WatchState starts with its settings from before")
		}
	}
	if out := s.carry(t, plan, typed, -1); out.Result != history.Worked {
		t.Fatalf("got %+v", out)
	}
	s.hour()
	if s.of.copies != copies || len(s.of.calls) > 0 || len(s.copier.faults) > 0 {
		t.Errorf("the first server got %q and %d copies, and %q went wrong", s.of.calls, s.of.copies-copies, s.copier.faults)
	}
}

// Somebody can turn on a copy to the first server by hand. Croft then starts none.
func TestTrialWithACopyTheOtherWay(t *testing.T) {
	t.Parallel()
	s := newTrial(t, 62, "jellyfin", "plex")
	plan, typed := s.try(t)
	s.answer["watchstate POST /v1/api/tasks/export/queue"] = 500
	s.carry(t, plan, typed, -1)
	clear(s.answer)
	plan, _ = s.try(t)
	at := slices.IndexFunc(plan.Steps, func(step engine.Step) bool { return step.Round != nil && len(step.Round.Others) > 0 })
	s.copier.server("jellyfin")["export"].(m)["enabled"] = true
	one := change.Build(change.Plan{Title: "Copy", Steps: plan.Steps[at : at+1]})
	if out := s.carry(t, one, nil, -1); !strings.Contains(out.Say, `WatchState may also write to "jellyfin"`) {
		t.Errorf("got %+v", out)
	}
	if s.with.copies > 0 || s.of.copies > 0 {
		t.Error("WatchState copied")
	}
	// The whole plan first puts the direction right.
	if out := s.carry(t, plan, nil, -1); out.Result != history.Worked {
		t.Errorf("got %+v", out)
	}
	s.complete(t)
	s.safe(t)
}

// The old server is the last that WatchState may write to, and the first that it
// may not, also when Croft takes a switch back. A cut in between is then harmless.
func TestSwitchGuardsTheFirstServer(t *testing.T) {
	s := newTrial(t, 66, "jellyfin", "emby")
	plan, typed := s.try(t)
	if out := s.carry(t, plan, typed, -1); out.Result != history.Worked {
		t.Fatalf("got %+v", out)
	}
	about := func(steps []engine.Step) (list []string) {
		for _, step := range steps {
			if step.Do == engine.Send {
				list = append(list, step.Round.About)
			}
		}
		return list
	}
	opens, closes := []string{"Emby", "Jellyfin"}, []string{"Jellyfin", "Emby"}
	for _, main := range []bool{true, false} {
		work, err := s.stack.Switch(main, s.now(false))
		if err != nil {
			t.Fatal(err)
		}
		plan := planOf(work)
		var back []engine.Step
		for _, step := range plan.Back {
			back = append(back, step.Step)
		}
		there, away := opens, closes
		if !main {
			there, away = closes, opens
		}
		if got := about(plan.Steps); !slices.Equal(got, there) {
			t.Errorf("main %t: Croft changes %q, want %q", main, got, there)
		}
		if got := about(back); !slices.Equal(got, away) {
			t.Errorf("main %t: going back changes %q, want %q", main, got, away)
		}
		if out := s.carry(t, plan, nil, -1); out.Result != history.Worked {
			t.Fatalf("got %+v", out)
		}
	}
}

func TestSwitchOnlyIfItPlays(t *testing.T) {
	t.Parallel()
	s := newTrial(t, 63, "jellyfin", "plex")
	plan, typed := s.try(t)
	s.carry(t, plan, typed, -1)
	s.plays = false
	work, err := s.stack.Switch(true, s.now(false))
	if err != nil {
		t.Fatal(err)
	}
	if out := s.carry(t, planOf(work), nil, -1); out.Result != history.Failed || !strings.Contains(out.Say, "couldn't play a film with Plex") || s.isMain() {
		t.Errorf("got %+v", out)
	}
	s.safe(t)
	// It plays, but WatchState doesn't take the second direction.
	s.plays = true
	s.answer["watchstate PATCH /v1/api/backend/plex"] = 500
	if out := s.carry(t, planOf(work), nil, -1); out.Result != history.Undone && out.Result != history.Failed || s.isMain() {
		t.Errorf("got %+v", out)
	}
	if allows(s.copier.server("jellyfin"), "export") {
		t.Error("WatchState still writes to the first server")
	}
}

func TestTrialRefusals(t *testing.T) {
	t.Parallel()
	s := newTrial(t, 64, "jellyfin", "plex")
	read := func(apps, more string) setup.Stack {
		stack, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Etc/UTC\napps: ["+apps+"]\n"+more), s.known)
		if err != nil {
			t.Fatal(err)
		}
		return stack
	}
	for _, tt := range []struct{ apps, with, want string }{
		{"jellyfin, plex", "emby", "you have two media servers already"},
		{"jellyfin, watchstate", "emby", "you have WatchState already"},
		{"jellyfin", "jellyfin", "can't set up"},
		{"jellyfin", "radarr", "can't set up"},
		{"jellyfin", "nothing", "can't set up"},
		{"prowlarr", "plex", "there is no media server"},
	} {
		if _, err := read(tt.apps, "").Try(tt.with, s.known); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s next to %s: %v", tt.with, tt.apps, err)
		}
	}
	for _, more := range []string{
		"trial: {of: jellyfin, with: jellyfin, helper: watchstate}\n", "trial: {of: jellyfin, with: plex, helper: prowlarr}\n", "trial: {of: jellyfin, with: emby, helper: watchstate}\n",
	} {
		if _, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Etc/UTC\napps: [jellyfin, plex, watchstate, prowlarr]\n"+more), s.known); err == nil || !strings.Contains(err.Error(), "trial") {
			t.Errorf("%s: %v", more, err)
		}
	}
	// Nobody typed a login, so a file alone can't start one.
	if _, err := read("jellyfin, plex, watchstate", "trial: {of: jellyfin, with: plex, helper: watchstate}\n").Work(nil, s.now(false)); err == nil || !strings.Contains(err.Error(), "only from its page") {
		t.Errorf("a trial from a file: %v", err)
	}

	next, err := s.stack.Try("plex", s.known)
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ field, text, want string }{
		{"login.name", "Sam", "small letters"}, {"login.name", "", "small letters"}, {"login.password", "short", "at least 8"},
		{"code", "claim", "isn't a code from Plex"}, {"code", "claim-x$(id)-made-up", "isn't a code from Plex"},
	} {
		typed := s.answers()
		typed[tt.field] = tt.text
		if _, err := next.Answers(typed); err == nil || !strings.Contains(err.Error(), tt.want) || tt.text != "" && tt.text != "claim" && strings.Contains(err.Error(), tt.text) {
			t.Errorf("%s %q: %v", tt.field, tt.text, err)
		}
	}
	plan, typed := s.try(t)
	s.carry(t, plan, typed, -1)
	for _, name := range []string{"croft-jellyfin", "croft-plex", "croft-watchstate"} {
		if _, _, err := s.stack.Without(name, true, s.known); err == nil || !strings.Contains(err.Error(), "Stop trying it first") {
			t.Errorf("without %s: %v", name, err)
		}
	}
	if _, err := s.stack.Try("emby", s.known); err == nil || !strings.Contains(err.Error(), "trying Plex already") {
		t.Errorf("a third server: %v", err)
	}
	again, err := s.stack.Try("plex", s.known) // Nothing is left to do, and a second first copy would replace what is newer.
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Work(&s.stack, s.now(false)); err == nil || !strings.Contains(err.Error(), "trying Plex already") {
		t.Errorf("the same again: %v", err)
	}
	stopped := s.now(true)
	clear(stopped.Containers)
	stopped.Containers["croft-radarr"] = false
	work, err := again.Work(&s.stack, stopped)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range work.Steps {
		if step.Entry != nil && (step.Container == "croft-jellyfin" || step.Entry.App == "Prowlarr") {
			t.Errorf("going on would %s", step.Say())
		}
	}
	if _, err := s.stack.Switch(false, s.now(false)); err == nil {
		t.Error("the first one was the main one already")
	}
}

// An ordinary undo ends a trial too. It leaves the first server alone.
func TestUndoATrial(t *testing.T) {
	t.Parallel()
	s := newTrial(t, 65, "emby", "jellyfin")
	before := s.stack.Text()
	plan, typed := s.try(t)
	s.carry(t, plan, typed, -1)
	take := func() (change.Plan, error) {
		entries, _, err := history.Read(t.Context(), s.dir)
		if err != nil {
			t.Fatal(err)
		}
		return change.TakeBack(entries, time.Now())
	}
	back, err := take()
	if err != nil {
		t.Fatal(err)
	}
	if out := s.carry(t, back, nil, -1); out.Result != history.Worked || s.stack.Text() != before || s.with.up || s.copier.up || len(s.tells["radarr"]) > 0 {
		t.Errorf("got %+v, and Radarr tells %v, with\n%s", out, s.tells["radarr"], s.stack.Text())
	}
	s.safe(t)

	// Nothing brings back settings that a person had Croft delete.
	plan, typed = s.try(t)
	s.carry(t, plan, typed, -1)
	s.carry(t, s.stop(t, true), nil, -1)
	if _, err := take(); err == nil || !strings.Contains(err.Error(), "deleted settings") {
		t.Errorf("an undo of the end: %v", err)
	}
}

// With a debrid service, the mount is there already. A trial must neither wait
// for it nor make anything in it, and the new server gets the same folders.
func TestTrialNextToAMount(t *testing.T) {
	t.Parallel()
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	stack, err := zurgStack(t, "radarr, sonarr, prowlarr, zurg, jellyfin")
	if err != nil {
		t.Fatal(err)
	}
	typed := firstTyped()
	for name, value := range map[string]string{"debrid.service": "torbox", "debrid.token": "t", "dmm.key": "k", "sign-in-zurg.name": "sam", "sign-in-zurg.token": "t"} {
		typed[name] = value
	}
	if err := stack.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	stack.Settle(nil, setup.Now{})
	file, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if stack, err = setup.Written(file, known); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{
		Containers: map[string]bool{}, Has: func(string) bool { return true }, Used: func(string) bool { return true },
		Read: func(file string) ([]byte, error) {
			if strings.HasSuffix(file, "/croft.yaml") {
				return nil, nil
			}
			return []byte("its settings"), nil
		},
	}
	for _, name := range stack.Containers() {
		now.Containers[name] = true
	}
	for _, with := range []string{"plex", "emby"} {
		next, err := stack.Try(with, known)
		if err != nil {
			t.Fatal(err)
		}
		next.Settle(&stack, now)
		work, err := next.Work(&stack, now)
		if err != nil {
			t.Fatal(err)
		}
		libraries, waits := 0, 0
		for _, step := range work.Steps {
			switch {
			case step.Do == engine.MakeInMount, step.Do == engine.Remove, step.Container == "croft-zurg", step.Container == "croft-jellyfin":
				t.Errorf("next to a mount, a trial of %s would %s", with, step.Say())
			case step.Do == engine.WaitFor:
				waits++
			case step.Container == "croft-"+with && step.Entry != nil && strings.Contains(step.Entry.What, "your library"):
				libraries++
				if !strings.Contains(step.Command(), "__magic__") {
					t.Errorf("%s looks elsewhere than Jellyfin: %s", with, step.Command())
				}
			}
		}
		if libraries != 2 || waits != 1 {
			t.Errorf("%s gets %d libraries, and Croft waits %d times", with, libraries, waits)
		}
		compose, err := next.Compose()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(compose), "/data/streams:ro") < 2 {
			t.Errorf("%s doesn't get the streams as Jellyfin has them:\n%s", with, compose)
		}
	}
}
