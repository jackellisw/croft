package change_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// A newcomer is an app that has just started. It refuses its first calls.
type newcomer struct {
	busy    int
	refuse  bool
	entries []map[string]any
	posts   int
	deleted []string
}

func (n *newcomer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case n.busy > 0:
		n.busy--
		w.WriteHeader(http.StatusServiceUnavailable)
	case r.Method == http.MethodGet:
		if n.entries == nil {
			n.entries = []map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(n.entries)
	case r.Method == http.MethodDelete:
		n.deleted = append(n.deleted, r.URL.Path)
		n.entries = slices.DeleteFunc(n.entries, func(e map[string]any) bool { return fmt.Sprintf("/clients/%v", e["id"]) == r.URL.Path })
	case n.refuse:
		n.posts++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `[{"errorMessage":"fetcher-key is no good"}]`)
	default:
		n.posts++
		var entry map[string]any
		_ = json.NewDecoder(r.Body).Decode(&entry)
		entry["id"] = 1234567 + n.posts
		n.entries = append(n.entries, entry)
		w.WriteHeader(http.StatusCreated)
	}
}

// newStack returns the steps that build a small stack in folder.
func newStack(folder string) ([]engine.Step, engine.Step) {
	uid, gid := os.Getuid(), os.Getgid()
	compose := &docker.Compose{Project: "croft", Dir: folder, Files: []string{folder + "/compose.yaml"}}
	return []engine.Step{
		{Do: engine.MakeFolders, Folders: &engine.Folders{In: folder, Paths: []string{folder + "/data/films", folder + "/settings/fetcher"}, UID: uid, GID: gid}},
		{Do: engine.WriteFile, Container: "fetcher", File: &engine.File{Path: folder + "/settings/fetcher/app.ini", Text: "key={random 9}\nport=1\n", UID: uid, GID: gid, Settings: true}},
		{Do: engine.WriteFile, File: &engine.File{Path: folder + "/compose.yaml", Text: "name: croft\n", UID: uid, GID: gid}},
		{Do: engine.ComposeAll, Compose: compose},
		{Do: engine.Add, Container: "keeper", Entry: &engine.Entry{
			App: "Keeper", What: "Fetcher", Post: "/clients", Body: json.RawMessage(`{"host":"fetcher","key":"{peer.key}"}`), KeyOf: "fetcher",
			List: "/clients", Each: ".", Same: []pack.Test{{At: "host", Is: "fetcher"}},
		}},
	}, engine.Step{Do: engine.ComposeDown, Compose: compose}
}

func (s *stack) build(t *testing.T, folder string, app *newcomer) (change.Outcome, history.Entry) {
	t.Helper()
	server := httptest.NewServer(app)
	t.Cleanup(server.Close)
	s.open = func(_ context.Context, container string) (engine.Door, error) {
		return engine.Door{URL: server.URL, Key: container + "-key"}, nil
	}
	s.again = func(context.Context) (change.Plan, error) {
		steps, back := newStack(folder)
		return change.Build(change.Plan{
			Title: "Build a new stack.", Steps: steps, Back: []engine.Return{{Step: back, From: 4}},
			Undo: "Everything stays.", Done: "Your apps are running.", Undone: "The apps are gone.",
		}), nil
	}
	out, entry, err := s.apply(t, t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out, entry
}

func TestBuild(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "srv", "media")
	app := &newcomer{busy: 2}
	s := &stack{looks: []engine.Report{report(), report(ok("keeper/answers"), broken("keeper/indexers"))}}
	out, entry := s.build(t, folder, app)
	if out.Result != history.Worked || out.Say != "Your apps are running." || len(out.Next) != 1 {
		t.Errorf("got %+v", out)
	}
	if len(app.entries) != 1 || app.entries[0]["key"] != "fetcher-key" {
		t.Errorf("the app has %v", app.entries)
	}
	settings, err := os.ReadFile(folder + "/settings/fetcher/app.ini") //nolint:gosec // The test made it.
	if err != nil || !regexp.MustCompile(`^key=[0-9a-f]{9}\nport=1\n$`).Match(settings) {
		t.Errorf("the settings are %q, %v", settings, err)
	}
	if info, err := os.Stat(folder + "/settings/fetcher/app.ini"); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("others can read the settings: %v %v", info.Mode(), err)
	}
	if saved := string(entry.Plan); strings.Contains(saved, "fetcher-key") || !strings.Contains(saved, "{random 9}") {
		t.Errorf("the history holds a key: %s", saved)
	}
	if want := "compose --project-name croft --project-directory " + folder + " --file " + folder + "/compose.yaml up --detach --no-build --pull missing --remove-orphans"; s.ran[len(s.ran)-1] != want {
		t.Errorf("Croft ran %q, want %q", s.ran, want)
	}

	// The same again changes nothing.
	again := &stack{looks: []engine.Report{report(), report(ok("keeper/answers"))}}
	if out, _ := again.build(t, folder, app); out.Result != history.Worked || app.posts != 1 {
		t.Errorf("the second time: %+v, and %d entries were added", out, app.posts)
	}
	if now, _ := os.ReadFile(folder + "/settings/fetcher/app.ini"); string(now) != string(settings) { //nolint:gosec // The test made it.
		t.Errorf("Croft wrote over the settings: %q", now)
	}

	// Undo takes the containers away and leaves the files.
	undo, err := change.TakeBack([]history.Entry{entry}, time.Now())
	if err != nil || len(undo.Steps) != 1 || undo.Steps[0].Do != engine.ComposeDown || undo.Done != "Undone. The apps are gone." {
		t.Errorf("undo: %+v, %v", undo, err)
	}
}

func TestBuildFails(t *testing.T) {
	t.Run("the apps don't start", func(t *testing.T) {
		s := &stack{looks: []engine.Report{report()}, fail: errors.New("port 80 is taken"), failAt: " up "}
		out, _ := s.build(t, filepath.Join(t.TempDir(), "media"), &newcomer{})
		if out.Result != history.Undone || !strings.Contains(out.Say, "port 80 is taken") || !strings.HasSuffix(s.ran[len(s.ran)-1], " down") {
			t.Errorf("got %+v after %q", out, s.ran)
		}
	})
	t.Run("an app refuses an entry", func(t *testing.T) {
		s := &stack{looks: []engine.Report{report()}}
		out, entry := s.build(t, filepath.Join(t.TempDir(), "media"), &newcomer{refuse: true})
		if out.Result != history.Failed || !strings.Contains(out.Say, `"(hidden) is no good"`) || !strings.Contains(out.Say, "croft undo") || strings.HasSuffix(s.ran[len(s.ran)-1], " down") {
			t.Errorf("got %+v after %q", out, s.ran)
		}
		if undo, err := change.TakeBack([]history.Entry{entry}, time.Now()); err != nil || undo.Steps[0].Do != engine.ComposeDown {
			t.Errorf("undo: %+v, %v", undo, err)
		}
	})
	t.Run("somebody else's file is in the way", func(t *testing.T) {
		folder := t.TempDir()
		if err := os.WriteFile(folder+"/compose.yaml", []byte("mine"), 0o600); err != nil {
			t.Fatal(err)
		}
		s := &stack{looks: []engine.Report{report()}}
		out, _ := s.build(t, folder, &newcomer{})
		if out.Result != history.Failed || !strings.Contains(out.Say, "there is another file") {
			t.Errorf("got %+v", out)
		}
		if text, _ := os.ReadFile(folder + "/compose.yaml"); string(text) != "mine" { //nolint:gosec // The test made it.
			t.Errorf("Croft wrote over it: %q", text)
		}
	})
	t.Run("a link leads out of the folder", func(t *testing.T) {
		folder, outside := t.TempDir(), t.TempDir()
		if err := os.Symlink(outside, folder+"/data"); err != nil {
			t.Fatal(err)
		}
		s := &stack{looks: []engine.Report{report()}}
		out, _ := s.build(t, folder, &newcomer{})
		if made, _ := os.ReadDir(outside); out.Result != history.Failed || len(made) != 0 {
			t.Errorf("got %+v, and Croft made %v", out, made)
		}
	})
}

// Another app takes the place of the fetcher, and then Croft takes that back.
func TestChangeAStack(t *testing.T) {
	folder := t.TempDir()
	file := folder + "/compose.yaml"
	text := func() string {
		data, err := os.ReadFile(file) //nolint:gosec // The test made it.
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	client := func(name string) *engine.Entry {
		return &engine.Entry{
			App: "Keeper", What: name, Post: "/clients", Delete: "/clients/{id}", Body: json.RawMessage(`{"host":"` + name + `"}`),
			List: "/clients", Each: ".", Same: []pack.Test{{At: "host", Is: name}},
		}
	}
	compose := &docker.Compose{Project: "croft", Dir: folder, Files: []string{file}}
	write := func(old, text string) engine.Step {
		return engine.Step{Do: engine.WriteFile, File: &engine.File{Path: file, Old: old, Text: text}}
	}
	up := engine.Step{Do: engine.ComposeAll, Compose: compose}
	plan := change.Build(change.Plan{
		Title: "Swap them.", Done: "Your apps are running.", Undone: "It is as it was.",
		Steps: []engine.Step{
			{Do: engine.Remove, Container: "keeper", Entry: client("fetcher")}, write("one\n", "two\n"), up,
			{Do: engine.Add, Container: "keeper", Entry: client("loader")},
		},
		Back: []engine.Return{
			{Step: engine.Step{Do: engine.Remove, Container: "keeper", Entry: client("loader")}, From: 4},
			{Step: write("two\n", "one\n"), From: 2}, {Step: up, From: 2},
			{Step: engine.Step{Do: engine.Add, Container: "keeper", Entry: client("fetcher")}, From: 1},
		},
	})
	run := func(t *testing.T, app *newcomer, plan change.Plan, fail error) (change.Outcome, history.Entry) {
		t.Helper()
		server := httptest.NewServer(app)
		t.Cleanup(server.Close)
		s := &stack{looks: []engine.Report{report(), report(ok("keeper/answers"))}, fail: fail, failAt: " up "}
		s.open = func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil }
		s.again = func(context.Context) (change.Plan, error) { return plan, nil }
		out, entry, err := s.apply(t, t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return out, entry
	}
	start := func(t *testing.T, was string) *newcomer {
		t.Helper()
		if err := os.WriteFile(file, []byte(was), 0o600); err != nil {
			t.Fatal(err)
		}
		return &newcomer{entries: []map[string]any{{"id": 1234567, "host": "fetcher"}, {"id": 2, "host": "mine"}}}
	}
	hosts := func(app *newcomer) string {
		var list []string
		for _, e := range app.entries {
			list = append(list, fmt.Sprint(e["host"]))
		}
		return strings.Join(list, " ")
	}

	t.Run("there and back", func(t *testing.T) {
		app := start(t, "one\n")
		out, entry := run(t, app, plan, nil)
		if out.Result != history.Worked || text() != "two\n" || hosts(app) != "mine loader" || app.deleted[0] != "/clients/1234567" {
			t.Errorf("got %+v, %q, and the app has %s after %q", out, text(), hosts(app), app.deleted)
		}
		undo, err := change.TakeBack([]history.Entry{entry}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := run(t, app, undo, nil); out.Say != "Undone. It is as it was." || text() != "one\n" || hosts(app) != "mine fetcher" {
			t.Errorf("got %+v, %q, and the app has %s", out, text(), hosts(app))
		}
	})
	t.Run("the new app doesn't start", func(t *testing.T) {
		app := start(t, "one\n")
		if out, _ := run(t, app, plan, errors.New("no")); out.Result == history.Worked || text() != "one\n" {
			t.Errorf("got %+v and %q", out, text())
		}
	})
	t.Run("someone changed the file in the meantime", func(t *testing.T) {
		app := start(t, "mine\n")
		if out, _ := run(t, app, plan, nil); out.Result != history.Undone || text() != "mine\n" || hosts(app) != "mine fetcher" || !strings.Contains(out.Say, "someone changed") {
			t.Errorf("got %+v and %q, and the app has %s", out, text(), hosts(app))
		}
	})
}
