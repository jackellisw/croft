package change_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

const chosen = "a-made-up-password"

// A gated app is one whose login is one of its settings. Without one, it lets
// everybody in.
type gated struct {
	mu        sync.Mutex
	name, key string
	// refuses is its answer to a new login, and newKeys means that it makes
	// itself another key with one. deaf means that it says yes and does nothing.
	refuses int
	newKeys bool
	deaf    bool
	// wide means that it lets a stranger in, even with a login.
	wide bool
	// silent means that nobody can ask it whether it has a login.
	silent bool
	sent   []map[string]any
}

func (h *gated) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	in := r.Header.Get("X-Key") == h.key
	switch r.Method + " " + r.URL.Path {
	case "GET /":
		if h.name != "" && !h.wide {
			http.Redirect(w, r, "/login?back=%2F", http.StatusFound)
		}
	case "GET /host":
		if !in {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		method := "none"
		if h.name != "" {
			method = "forms"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": 1, "method": method, "name": h.name, "branch": "main", "size": 12345678901})
	case "PUT /host", "POST /owner":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case !in && r.Method == http.MethodPut:
			w.WriteHeader(http.StatusUnauthorized)
		case h.refuses != 0:
			w.WriteHeader(h.refuses)
			_, _ = io.WriteString(w, `{"message":"no, `+body["password"].(string)+`"}`)
		case h.silent && h.name != "":
			w.WriteHeader(http.StatusForbidden)
		default:
			h.sent = append(h.sent, body)
			if h.deaf {
				return
			}
			h.name, _ = body["name"].(string)
			if h.newKeys {
				h.key = "second-key"
			}
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// A street is a stack of such apps, with a Compose file that keeps them closed.
type street struct {
	t      *testing.T
	folder string
	apps   map[string]*gated
	urls   map[string]string
	typed  map[string]string
	// ups has the Compose file at each start of the stack.
	ups []string
	// during runs at each start. An error stops Croft there.
	during func(n int) error
	told   []string
}

func newStreet(t *testing.T, apps map[string]*gated) *street {
	t.Helper()
	s := &street{t: t, folder: t.TempDir(), apps: apps, urls: map[string]string{}, typed: map[string]string{"login.password": chosen}}
	for name, app := range apps {
		app.key = name + "-key"
		server := httptest.NewServer(app)
		t.Cleanup(server.Close)
		s.urls[name] = server.URL
	}
	return s
}

func (s *street) file() string { return filepath.Join(s.folder, "compose.yaml") }

func port(name string) string { return map[string]string{"films": "80:80", "shows": "81:81"}[name] }

// text is the Compose file, with every app closed.
func (s *street) text() string {
	text := ""
	for _, name := range []string{"films", "shows"} {
		text += name + ":\n  - \"127.0.0.1:" + port(name) + "\"\n"
	}
	return string(engine.Seal([]byte(text)))
}

func (s *street) steps(write bool, logins ...string) []engine.Step {
	uid, gid := os.Getuid(), os.Getgid()
	up := engine.Step{Do: engine.ComposeAll, Compose: &docker.Compose{Project: "croft", Dir: s.folder, Files: []string{s.file()}}}
	var steps []engine.Step
	if write {
		steps = []engine.Step{{Do: engine.WriteFile, File: &engine.File{Path: s.file(), Text: s.text(), UID: uid, GID: gid}}, up}
	}
	has := func(name string) engine.Entry {
		e := engine.Entry{App: name, List: "/host", Each: ".", Same: []pack.Test{{At: "method", NotIn: []any{"none"}}}, Login: &engine.Login{}}
		if s.apps[name].silent {
			e.List = ""
		}
		return e
	}
	for _, name := range logins {
		e := has(name)
		e.What, e.Asked, e.Body = "your login", true, json.RawMessage(`{"method":"forms","name":"sam","password":"{typed login.password}"}`)
		e.Login = &engine.Login{Header: "X-Key", Now: []pack.Test{{At: "name", Is: "sam"}}, Else: "Choose a login in " + name + "."}
		e.Post, e.Set = "/host", true
		if s.apps[name].silent {
			e.Set, e.Post, e.Login.Taken, e.Login.Now = false, "/owner", 403, nil
		}
		steps = append(steps, engine.Step{Do: engine.Add, Container: name, Entry: &e})
	}
	o := engine.Opening{Path: s.file(), UID: uid, GID: gid}
	for _, name := range []string{"films", "shows"} {
		if s.apps[name] != nil {
			o.Gates = append(o.Gates, engine.Gate{App: name, Container: name, Ports: []string{port(name)}, Has: has(name), Try: "/", To: "/login"})
		}
	}
	return append(steps, engine.Step{Do: engine.OpenUp, Opening: &o}, up)
}

func (s *street) carry(steps []engine.Step, whole bool) (change.Outcome, []history.Entry) {
	s.t.Helper()
	s.ups, s.told = nil, nil
	ctx, stop := context.WithCancel(s.t.Context())
	defer stop()
	plan := change.Build(change.Plan{Title: "Build it.", Done: "Your apps are running.", Undo: "x", Steps: steps, Whole: whole})
	out, kept := carry(s.t, ctx, plan, change.Changer{
		Look: inTurn(report()), Typed: s.typed, Tell: func(say string) { s.told = append(s.told, say) },
		Open: func(_ context.Context, name string) (engine.Door, error) {
			s.apps[name].mu.Lock()
			defer s.apps[name].mu.Unlock()
			return engine.Door{URL: s.urls[name], Header: "X-Key", Value: s.apps[name].key}, nil
		},
		Docker: func(_ context.Context, args ...string) (string, error) {
			if !slices.Contains(args, "up") {
				return "", nil
			}
			now, err := os.ReadFile(s.file())
			if err != nil {
				return "", err
			}
			s.ups = append(s.ups, string(now))
			s.safe(string(now))
			if s.during != nil {
				return "", s.during(len(s.ups))
			}
			return "", nil
		},
	})
	for _, text := range append(slices.Clone(s.told), out.Say, strings.Join(out.Left, "\n"), string(kept[0].Plan)) {
		if strings.Contains(text, chosen) {
			s.t.Errorf("Croft wrote down the password: %s", text)
		}
	}
	return out, kept
}

func (s *street) open(file, name string) bool {
	return strings.Contains(file, `- "`+port(name)+`"`)
}

// safe fails if the stack starts with an app open that lets strangers in.
func (s *street) safe(file string) {
	s.t.Helper()
	for name, app := range s.apps {
		app.mu.Lock()
		if s.open(file, name) && (app.name == "" || app.wide) {
			s.t.Errorf("%s is open to the network, and lets everybody in", name)
		}
		app.mu.Unlock()
	}
}

func (s *street) now() string {
	s.t.Helper()
	now, err := os.ReadFile(s.file())
	if err != nil {
		s.t.Fatal(err)
	}
	return string(now)
}

// An app never answers on the network before it asks for its login.
func TestOpenAfterTheLogin(t *testing.T) {
	for name, tt := range map[string]struct {
		app *gated
		// open is whether the network can reach it in the end, and name whose login it has.
		open bool
		name string
		left string
		told string
	}{
		"a new app":                   {app: &gated{}, open: true, name: "sam"},
		"an app that makes a key":     {app: &gated{newKeys: true}, open: true, name: "sam"},
		"it refuses the login":        {app: &gated{refuses: 400}, left: "didn't accept your login"},
		"it only says yes":            {app: &gated{deaf: true}, left: "it doesn't have one now"},
		"it lets strangers in":        {app: &gated{wide: true}, name: "sam", left: "isn't sure that it would ask for a login"},
		"it has the same name":        {app: &gated{name: "sam"}, open: true, name: "sam", told: "left its password as it is"},
		"it has another login":        {app: &gated{name: "kim"}, open: true, name: "kim", left: "has a login already"},
		"new, and nobody can ask":     {app: &gated{silent: true}, open: true, name: "sam"},
		"a login, and nobody can ask": {app: &gated{silent: true, name: "kim"}, open: true, name: "kim", left: "has a login already"},
	} {
		t.Run(name, func(t *testing.T) {
			app := tt.app
			s := newStreet(t, map[string]*gated{"films": app, "shows": {}})
			out, _ := s.carry(s.steps(true, "films", "shows"), false)
			if out.Result != history.Worked || len(s.ups) != 2 {
				t.Fatalf("got %+v, after %d starts", out, len(s.ups))
			}
			if s.open(s.ups[0], "films") || s.open(s.ups[0], "shows") {
				t.Error("an app is open before it has a login")
			}
			if got := s.open(s.now(), "films"); got != tt.open {
				t.Errorf("films is open: %v", got)
			}
			if !s.open(s.now(), "shows") {
				t.Error("one app that stays closed keeps the other closed too")
			}
			if app.name != tt.name {
				t.Errorf("its login is %q", app.name)
			}
			if left := strings.Join(out.Left, "\n"); (left == "") != (tt.left == "") || !strings.Contains(left, tt.left) {
				t.Errorf("Croft leaves %q", left)
			}
			if !strings.Contains(strings.Join(s.told, "\n"), tt.told) {
				t.Errorf("Croft says %q", s.told)
			}
			if !engine.Sealed([]byte(s.now())) {
				t.Error("Croft wouldn't know its own file again")
			}
		})
	}
}

// The rest of an app's settings go back as they were.
func TestLoginKeepsTheOtherSettings(t *testing.T) {
	s := newStreet(t, map[string]*gated{"films": {}})
	s.carry(s.steps(true, "films"), false)
	sent := s.apps["films"].sent
	if len(sent) != 1 || sent[0]["branch"] != "main" || sent[0]["size"] != 12345678901.0 || sent[0]["password"] != chosen {
		t.Errorf("Croft sent %v", sent)
	}
}

// Croft can stop at any moment. Whatever it left, no app is open without a
// login, and the same steps again finish the work.
func TestOpenAfterACrash(t *testing.T) {
	for name, at := range map[string]int{"at the first start": 1, "at the second start": 2} {
		t.Run(name, func(t *testing.T) {
			s := newStreet(t, map[string]*gated{"films": {}, "shows": {}})
			s.during = func(n int) error {
				if n == at {
					return context.Canceled
				}
				return nil
			}
			if out, _ := s.carry(s.steps(true, "films", "shows"), false); out.Result == history.Worked {
				t.Fatalf("got %+v", out)
			}
			s.safe(s.now())
			s.during = nil
			out, _ := s.carry(s.steps(false, "films", "shows"), false)
			if out.Result != history.Worked || len(out.Left) > 0 || !s.open(s.now(), "films") || !s.open(s.now(), "shows") {
				t.Errorf("the second time: %+v, with\n%s", out, s.now())
			}
		})
	}
	// The login is there, and Croft was cut off before it opened the app. Croft
	// doesn't have the password any more, and doesn't need it.
	s := newStreet(t, map[string]*gated{"films": {name: "sam"}, "shows": {}})
	s.typed = nil
	if err := os.WriteFile(s.file(), []byte(s.text()), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _ := s.carry(s.steps(false), false)
	if !s.open(s.now(), "films") || s.open(s.now(), "shows") || len(out.Left) != 1 || !strings.HasPrefix(out.Left[0], "shows still opens only on the server itself") {
		t.Errorf("without the password: %+v, with\n%s", out, s.now())
	}
}

// Nobody can ask such an app whether it has a login, so only Croft's own try tells.
func TestSilentAppStaysClosed(t *testing.T) {
	s := newStreet(t, map[string]*gated{"films": {silent: true, name: "sam"}})
	if err := os.WriteFile(s.file(), []byte(s.text()), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.carry(s.steps(false), false); s.open(s.now(), "films") || len(out.Left) != 1 {
		t.Errorf("got %+v, with\n%s", out, s.now())
	}
}

func TestOpenAnEditedFile(t *testing.T) {
	s := newStreet(t, map[string]*gated{"films": {name: "sam"}})
	edited := s.text() + "x: 1\n"
	if err := os.WriteFile(s.file(), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.carry(s.steps(false), false); out.Result == history.Worked || s.now() != edited {
		t.Errorf("got %+v, with\n%s", out, s.now())
	}
}

// Undo closes what Croft opened, whichever apps that were.
func TestUndoOpening(t *testing.T) {
	s := newStreet(t, map[string]*gated{"films": {}, "shows": {refuses: 400}})
	if err := os.WriteFile(s.file(), []byte(s.text()), 0o600); err != nil {
		t.Fatal(err)
	}
	steps := s.steps(false, "films", "shows")
	up := steps[len(steps)-1]
	back := engine.Step{Do: engine.WriteFile, File: &engine.File{Path: s.file(), Old: s.text(), Text: s.text(), UID: os.Getuid(), GID: os.Getgid(), Ports: []string{port("films"), port("shows")}}}
	at := len(steps) - 1
	plan := change.Build(change.Plan{Title: "Open them.", Done: "Open.", Undo: "x", New: true, Steps: steps, Back: []engine.Return{{Step: back, From: at}, {Step: up, From: at}}})
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := s.carry(steps, false); out.Result != history.Worked || !s.open(s.now(), "films") {
		t.Fatalf("got %+v", out)
	}
	undo, err := change.TakeBack([]history.Entry{{ID: 1, Plan: data, Result: history.Worked, Step: len(steps), Started: time.Now()}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := undo.Ready(); err != nil {
		t.Fatal(err)
	}
	if out, _ := s.carry(undo.Steps, false); out.Result != history.Worked || s.now() != s.text() {
		t.Errorf("got %+v, with\n%s", out, s.now())
	}
	if s.apps["films"].name != "sam" {
		t.Error("undo took the login away")
	}
}
