package change_test

import (
	"bytes"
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
	puts    int
	deleted []string
}

// taken reports whether the app has an entry with that name. The real ones refuse a second one.
func (n *newcomer) taken(r *http.Request) bool {
	var entry map[string]any
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	_ = json.Unmarshal(body, &entry)
	return entry["name"] != nil && slices.ContainsFunc(n.entries, func(e map[string]any) bool { return e["name"] == entry["name"] })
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
	case r.Method == http.MethodPut:
		n.puts++
		var entry map[string]any
		_ = json.NewDecoder(r.Body).Decode(&entry)
		for i := range n.entries {
			if fmt.Sprintf("/clients/%v", n.entries[i]["id"]) == r.URL.Path {
				n.entries[i] = entry
			}
		}
	case r.Method == http.MethodDelete:
		n.deleted = append(n.deleted, r.URL.Path)
		n.entries = slices.DeleteFunc(n.entries, func(e map[string]any) bool { return fmt.Sprintf("/clients/%v", e["id"]) == r.URL.Path })
	case n.refuse || n.taken(r):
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
		{Do: engine.MakeFolders, Folders: &engine.Folders{In: folder, Paths: []string{folder + "/data/films", folder + "/settings/fetcher"}, Private: []string{folder + "/settings"}, UID: uid, GID: gid}},
		{Do: engine.WriteFile, Container: "fetcher", File: &engine.File{Path: folder + "/settings/fetcher/app.ini", Text: "key={random 9}\nport=1\none={random 8 apps}\nother={random 8 apps}\nthird={random 8}\n", UID: uid, GID: gid, Settings: true}},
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
			Undo: "Everything stays.", Done: "Your apps are running.", Undone: "The apps are gone.", Costs: "Some films stop playing.",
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
	found := regexp.MustCompile(`^key=[0-9a-f]{9}\nport=1\none=([0-9a-f]{8})\nother=([0-9a-f]{8})\nthird=([0-9a-f]{8})\n$`).FindStringSubmatch(string(settings))
	if err != nil || found == nil || found[1] != found[2] || found[1] == found[3] {
		t.Errorf("the settings are %q, %v", settings, err)
	}
	for name, want := range map[string]os.FileMode{"": 0o755, "/data": 0o755, "/settings": 0o700, "/settings/fetcher": 0o755} {
		if info, err := os.Stat(folder + name); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s has %v, %v", name, info.Mode(), err)
		}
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
	if undo.Say != "Some films stop playing." {
		t.Errorf("undo doesn't say what it costs: %q", undo.Say)
	}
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
		return engine.Step{Do: engine.WriteFile, File: &engine.File{Path: file, Old: old, Text: text, UID: os.Getuid(), GID: os.Getgid()}}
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
	run := func(t *testing.T, app http.Handler, plan change.Plan, fail error) (change.Outcome, history.Entry) {
		t.Helper()
		server := httptest.NewServer(app)
		defer server.Close() // The test looks at the app next, so its last answer must be over.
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
	t.Run("a change that needed two runs is undone as a whole", func(t *testing.T) {
		app := start(t, "one\n")
		app.refuse = true
		first := plan
		first.Steps = append(slices.Clone(plan.Steps), engine.Step{Do: engine.Add, Container: "keeper", Entry: client("player")})
		first.Back = append([]engine.Return{{Step: engine.Step{Do: engine.Remove, Container: "keeper", Entry: client("player")}, From: 5}}, plan.Back...)
		out, failed := run(t, app, change.Build(first), nil)
		if out.Result != history.Failed || !strings.Contains(out.Say, "Step 4 of 5") {
			t.Fatalf("got %+v", out)
		}
		app.refuse = false
		second := change.Build(change.Plan{Title: "Make sure of it.", Steps: append([]engine.Step{write("two\n", "two\n")}, first.Steps[2:]...)})
		_, finished := run(t, app, second, nil)
		if hosts(app) != "mine loader player" {
			t.Fatalf("the app has %s", hosts(app))
		}
		failed.ID, finished.ID = 1, 2
		undo, err := change.TakeBack([]history.Entry{finished, failed}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := run(t, app, undo, nil); out.Say != "Undone. It is as it was." || text() != "one\n" || hosts(app) != "mine fetcher" {
			t.Errorf("got %+v, %q, and the app has %s", out, text(), hosts(app))
		}
		// Without the second run, there is nothing more to take back than what the first one began.
		if undo, err := change.TakeBack([]history.Entry{failed}, time.Now()); err != nil || len(undo.Steps) != 4 {
			t.Errorf("Croft would do %d steps, %v", len(undo.Steps), err)
		}
		// A try that never got to the Compose file has nothing to take back, whatever came later.
		failed.Step = 0
		if undo, err := change.TakeBack([]history.Entry{finished, failed}, time.Now()); err != nil || len(undo.Steps) != 1 {
			t.Errorf("Croft would do %d steps, %v", len(undo.Steps), err)
		}
	})
	t.Run("the new app doesn't start", func(t *testing.T) {
		app := start(t, "one\n")
		if out, _ := run(t, app, plan, errors.New("no")); out.Result == history.Worked || text() != "one\n" {
			t.Errorf("got %+v and %q", out, text())
		}
	})
	t.Run("the app answers in a folder below its address", func(t *testing.T) {
		app := start(t, "one\n")
		below := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rest, ok := strings.CutPrefix(r.URL.Path, "/keeper")
			if !ok {
				w.Header().Set("Location", "/keeper"+r.URL.Path)
				w.WriteHeader(http.StatusTemporaryRedirect)
				return
			}
			r.URL.Path = rest
			app.ServeHTTP(w, r)
		})
		if out, _ := run(t, below, plan, nil); out.Result != history.Worked || hosts(app) != "mine loader" {
			t.Errorf("got %+v, and the app has %s", out, hosts(app))
		}
	})
	t.Run("someone changes the file before the undo", func(t *testing.T) {
		app := start(t, "one\n")
		_, entry := run(t, app, plan, nil)
		undo, err := change.TakeBack([]history.Entry{entry}, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := undo.Ready(); err != nil {
			t.Errorf("nobody changed it yet: %v", err)
		}
		start(t, "two, and mine\n")
		var no engine.Refusal
		if err := undo.Ready(); !errors.As(err, &no) || !strings.Contains(err.Error(), "Someone has changed "+file) {
			t.Errorf("got %v", err)
		}
	})
	t.Run("someone changed the file in the meantime", func(t *testing.T) {
		app := start(t, "mine\n")
		if out, _ := run(t, app, plan, nil); out.Result != history.Undone || text() != "mine\n" || hosts(app) != "mine fetcher" || !strings.Contains(out.Say, "someone changed") {
			t.Errorf("got %+v and %q, and the app has %s", out, text(), hosts(app))
		}
	})
}

// An entry that gets another address keeps what the user changed about it.
func TestMove(t *testing.T) {
	app := &newcomer{entries: []map[string]any{{"id": 7, "host": "sharer", "category": "mine"}}}
	server := httptest.NewServer(app)
	t.Cleanup(server.Close)
	move := engine.Entry{
		App: "Keeper", What: "Sharer", List: "/clients", Each: ".", Put: "/clients/{id}",
		Same: []pack.Test{{At: "host", Is: "sharer"}}, To: []pack.Test{{At: "host", Is: "tunnel"}},
	}
	for _, tt := range []struct {
		entry engine.Entry
		host  string
		puts  int
	}{{move, "tunnel", 1}, {move, "tunnel", 1}, {move.Back(), "sharer", 2}} {
		s := &stack{looks: []engine.Report{report()}}
		s.open = func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil }
		s.again = func(context.Context) (change.Plan, error) {
			return change.Build(change.Plan{Steps: []engine.Step{{Do: engine.Move, Container: "keeper", Entry: &tt.entry}}}), nil
		}
		out, _, err := s.apply(t, t.Context())
		if e := app.entries[0]; err != nil || out.Result != history.Worked || e["host"] != tt.host || e["category"] != "mine" || app.puts != tt.puts {
			t.Errorf("%+v %v, and the app has %v after %d changes", out, err, e, app.puts)
		}
	}
}

// Somebody deleted the entry or changed its address. Both ways of the move still work.
func TestMoveWhatSomebodyChanged(t *testing.T) {
	host := func(name string) []pack.Test { return []pack.Test{{At: "host", Is: name}} }
	entry := engine.Entry{
		App: "Keeper", What: "Sharer", List: "/clients", Each: ".", Post: "/clients", Put: "/clients/{id}", Body: json.RawMessage(`{"name":"Sharer","host":"tunnel"}`),
		Same: host("tunnel"), Named: &pack.Test{At: "name", Is: "Sharer"}, Again: true,
	}
	move := entry
	move.Same, move.To = host("sharer"), host("tunnel")
	for name, tt := range map[string]struct {
		has               []map[string]any
		after, back, says string
	}{
		"deleted": {nil, "tunnel", "sharer", "Keeper has nothing for Sharer at sharer any more."},
		"changed": {[]map[string]any{{"id": 7, "name": "Sharer", "host": "192.0.2.1"}}, "192.0.2.1", "192.0.2.1", "Keeper has another address for Sharer. Croft leaves it as it is."},
	} {
		t.Run(name, func(t *testing.T) {
			app := &newcomer{entries: tt.has}
			server := httptest.NewServer(app)
			t.Cleanup(server.Close)
			var told []string
			run := func(steps ...engine.Step) string {
				out, _ := carry(t, t.Context(), change.Build(change.Plan{Steps: steps}), change.Changer{
					Look: inTurn(report()), Tell: func(say string) { told = append(told, say) },
					Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil },
				})
				if out.Result != history.Worked || len(app.entries) != 1 {
					t.Fatalf("got %+v, and the app has %v", out, app.entries)
				}
				return fmt.Sprint(app.entries[0]["host"])
			}
			if got := run(engine.Step{Do: engine.Move, Container: "keeper", Entry: &move}, engine.Step{Do: engine.Add, Container: "keeper", Entry: &entry}); got != tt.after {
				t.Errorf("there: %s", got)
			}
			if !slices.Contains(told, tt.says) {
				t.Errorf("Croft says only %q", told)
			}
			if got := run(engine.Step{Do: engine.Move, Container: "keeper", Entry: new(move.Back())}); got != tt.back {
				t.Errorf("back: %s", got)
			}
		})
	}
}

// An entry with a tag that nothing else has gets no new downloads, but the app still follows it.
func TestHold(t *testing.T) {
	entry := engine.Entry{
		App: "Keeper", What: "Loader", List: "/clients", Each: ".", Put: "/clients/{id}",
		Same: []pack.Test{{At: "host", Is: "loader"}}, Named: &pack.Test{At: "name", Is: "Loader"},
		Hold: &engine.Label{At: "tags", ID: "id", Entry: engine.Entry{
			App: "Keeper", What: "the tag wait", Post: "/tags", Body: json.RawMessage(`{"label":"wait"}`), List: "/tags", Each: ".", Same: []pack.Test{{At: "label", Is: "wait"}},
		}},
	}
	for name, tt := range map[string]struct {
		clients []map[string]any
		tags    []map[string]any
		do      []engine.Action
		want    string
		puts    int
	}{
		"hold":                       {[]map[string]any{{"id": 7, "host": "loader", "tags": []int{3}}}, nil, []engine.Action{engine.Hold}, "[1234568]", 1},
		"hold twice":                 {[]map[string]any{{"id": 7, "host": "loader", "tags": []int{}}}, nil, []engine.Action{engine.Hold, engine.Hold}, "[1234568]", 1},
		"the tag is there":           {[]map[string]any{{"id": 7, "host": "loader", "tags": []int{}}}, []map[string]any{{"id": 2, "label": "wait"}}, []engine.Action{engine.Hold}, "[2]", 1},
		"somebody changed the entry": {[]map[string]any{{"id": 7, "name": "Loader", "host": "192.0.2.1", "tags": []int{}}}, nil, []engine.Action{engine.Hold}, "[1234568]", 1},
		"there and back":             {[]map[string]any{{"id": 7, "host": "loader", "tags": []int{}}}, nil, []engine.Action{engine.Hold, engine.Release}, "[]", 2},
		"release leaves other tags":  {[]map[string]any{{"id": 7, "host": "loader", "tags": []int{2, 3}}}, []map[string]any{{"id": 2, "label": "wait"}}, []engine.Action{engine.Release}, "[3]", 1},
		"release without the tag":    {[]map[string]any{{"id": 7, "host": "loader", "tags": []int{3}}}, nil, []engine.Action{engine.Release}, "[3]", 0},
		"the entry is gone":          {nil, nil, []engine.Action{engine.Hold, engine.Release}, "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			clients, tags := &newcomer{entries: tt.clients}, &newcomer{entries: tt.tags}
			mux := http.NewServeMux()
			mux.Handle("/clients", clients)
			mux.Handle("/clients/", clients)
			mux.Handle("/tags", tags)
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)
			var steps []engine.Step
			for _, do := range tt.do {
				steps = append(steps, engine.Step{Do: do, Container: "keeper", Entry: &entry})
			}
			out, _ := carry(t, t.Context(), change.Build(change.Plan{Steps: steps}), change.Changer{
				Look: inTurn(report()),
				Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil },
			})
			got := ""
			if len(clients.entries) > 0 {
				text, _ := json.Marshal(clients.entries[0]["tags"])
				got = string(text)
			}
			if out.Result != history.Worked || got != tt.want || clients.puts != tt.puts {
				t.Errorf("got %+v, and the tags %s after %d changes, want %s after %d", out, got, clients.puts, tt.want, tt.puts)
			}
		})
	}
}

func TestWhatCroftSaysAfterwards(t *testing.T) {
	up := engine.Step{Do: engine.ComposeAll, Compose: &docker.Compose{Project: "croft", Dir: "/srv", Files: []string{"/srv/compose.yaml"}}}
	plan := change.Build(change.Plan{Title: "Change it.", Done: "Your apps are running.", Steps: []engine.Step{up}, Back: []engine.Return{{Step: up, From: 1}}})
	apply := func(t *testing.T, s *stack) change.Outcome {
		t.Helper()
		s.again = func(context.Context) (change.Plan, error) { return plan, nil }
		out, _, err := s.apply(t, t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Run("an app takes long to start again", func(t *testing.T) {
		looks := []engine.Report{report(ok("player/answers"))}
		for range 60 {
			looks = append(looks, report(broken("player/answers")))
		}
		out := apply(t, &stack{looks: append(looks, report(ok("player/answers"))), settle: time.Minute, down: 10 * time.Millisecond})
		if out.Result != history.Worked {
			t.Errorf("Croft gave up too early: %+v", out)
		}
	})
	// The first look after a change can find an app that Compose has just replaced.
	t.Run("an app that worked is still starting", func(t *testing.T) {
		looks := []engine.Report{report(ok("player/answers"), ok("player/films"))}
		for range 60 {
			looks = append(looks, report(starting("player/answers"), starting("player/films")))
		}
		out := apply(t, &stack{looks: append(looks, report(ok("player/answers"), ok("player/films"), broken("player/links"))), settle: time.Minute, down: 10 * time.Millisecond})
		if out.Result != history.Worked || len(out.Unsure) != 0 || len(out.Next) != 1 {
			t.Errorf("Croft didn't wait for it: %+v", out)
		}
	})
	t.Run("an app doesn't run", func(t *testing.T) {
		out := apply(t, &stack{looks: []engine.Report{report(), report(ok("player/running"), broken("keeper/running"))}, settle: time.Minute, down: 10 * time.Millisecond})
		if out.Say != "Croft did every step, but not every app is running." || len(out.Next) != 1 {
			t.Errorf("got %+v", out)
		}
	})
	t.Run("Croft can't check a new app", func(t *testing.T) {
		out := apply(t, &stack{looks: []engine.Report{report(), report(ok("player/running"), starting("player/answers"))}, settle: time.Minute, down: 10 * time.Millisecond})
		if len(out.Untold) != 1 || out.Untold[0].ID != "player/answers" {
			t.Errorf("Croft keeps it to itself: %+v", out)
		}
	})
}

// A newer update deleted the copy that the older one needs. What came before
// expects a stack that Croft can no longer put back.
func TestUndoStopsAtALostCopy(t *testing.T) {
	entry := func(id int64, p change.Plan) history.Entry {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return history.Entry{ID: id, Plan: data, Result: history.Worked}
	}
	update := func(n, forget string) change.Plan {
		folder := engine.Folder{Path: "/copies/" + n}
		return change.Update(engine.Update{
			Container: "keeper", App: "Keeper",
			Steps: []engine.Step{{Do: engine.Copy, To: folder}, {Do: engine.Forget, To: engine.Folder{Path: "/copies/" + forget}}, {Do: engine.ComposeUp}},
			Back:  []engine.Return{{Step: engine.Step{Do: engine.Empty, From: folder}, From: 3}},
		}, false)
	}
	built := change.Build(change.Plan{Title: "Build it.", Steps: []engine.Step{{Do: engine.ComposeAll}}, Back: []engine.Return{{Step: engine.Step{Do: engine.ComposeDown}, From: 1}}})
	entries := []history.Entry{entry(4, change.Plan{Undoes: 3}), entry(3, update("2", "1")), entry(2, update("1", "0")), entry(1, built)}
	var no engine.Refusal
	if undo, err := change.TakeBack(entries, time.Now()); !errors.As(err, &no) || !strings.Contains(err.Error(), "an update of keeper") {
		t.Errorf("Croft would %q: %v", undo.Title, err)
	}
	// Without the updates in between, it can.
	if undo, err := change.TakeBack(entries[3:], time.Now()); err != nil || len(undo.Steps) != 1 {
		t.Errorf("got %+v, %v", undo, err)
	}
}

// Somebody removes an app, and adds it again with a newer Croft. The app then
// changes its settings for good, so its old version can't come back.
func TestUndoStopsAtANewerVersion(t *testing.T) {
	// The file names an app, and the history of an update its container.
	for _, container := range []string{"keeper", "croft-keeper"} {
		t.Run(container, func(t *testing.T) { undoStopsAtANewerVersion(t, container) })
	}
}

func undoStopsAtANewerVersion(t *testing.T, container string) {
	t.Helper()
	entry := func(id int64, p change.Plan) history.Entry {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return history.Entry{ID: id, Plan: data, Result: history.Worked, Step: len(p.Steps)}
	}
	file := func(version string) string {
		text := "services:\n  other:\n    image: example.org/other:1\n"
		if version != "" {
			text += "  keeper:\n    image: example.org/keeper:" + version + "\n    container_name: " + container + "\n"
		}
		return text
	}
	from := func(old, next string) change.Plan {
		write := func(old, text string) engine.Step {
			return engine.Step{Do: engine.WriteFile, File: &engine.File{Path: "/srv/compose.yaml", Old: old, Text: text}}
		}
		return change.Build(change.Plan{
			Steps: []engine.Step{write(file(old), file(next)), {Do: engine.ComposeAll}},
			Back:  []engine.Return{{Step: write(file(next), file(old)), From: 1}, {Step: engine.Step{Do: engine.ComposeAll}, From: 1}},
		})
	}
	update := change.Update(engine.Update{
		Container: container, App: "Keeper", Steps: []engine.Step{{Do: engine.ComposeUp}}, Back: []engine.Return{{Step: engine.Step{Do: engine.ComposeUp}, From: 1}},
	}, false)
	undoes := func(id int64, app string) change.Plan { return change.Plan{Undoes: id, App: app, New: app == ""} }
	tests := []struct {
		name string
		// done is the history with the oldest first.
		done []change.Plan
		want int64
	}{
		{"removed, and added again as it was", []change.Plan{from("1", ""), from("", "1"), undoes(2, "")}, 1},
		{"removed, and added again with a newer version", []change.Plan{from("1", ""), from("", "2"), undoes(2, "")}, 0},
		{"the newer version is the one that comes back", []change.Plan{from("2", ""), from("", "2"), undoes(2, "")}, 1},
		{"the undo of an update put the old data back", []change.Plan{from("", "1"), update, from("2", ""), undoes(3, ""), undoes(2, container)}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var entries []history.Entry
			for i, p := range tt.done {
				entries = slices.Insert(entries, 0, entry(int64(i+1), p))
			}
			undo, err := change.TakeBack(entries, time.Now())
			var no engine.Refusal
			if undo.Undoes != tt.want || (tt.want == 0) != errors.As(err, &no) {
				t.Errorf("Croft would undo %d, %v. Want %d", undo.Undoes, err, tt.want)
			}
		})
	}
}
