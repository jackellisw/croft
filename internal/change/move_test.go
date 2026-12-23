package change_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// A house is a made-up Docker with an old container in it, and room for a new stack.
type house struct {
	t        *testing.T
	old, new bool
	// fail is what a command has in it when it doesn't work, and half means that
	// it does its work and then says that it didn't.
	fail string
	half bool
	id   string
	ran  []string
}

func (h *house) docker(_ context.Context, args ...string) (string, error) {
	line := strings.Join(args, " ")
	if strings.HasPrefix(line, "container inspect") {
		if strings.Contains(line, ".Id") {
			return h.id + "\n", nil
		}
		return fmt.Sprintf("%t false\n", h.old), nil
	}
	h.ran = append(h.ran, line)
	bad := h.fail != "" && strings.Contains(line, h.fail)
	if bad && !h.half {
		return "", errors.New("docker said no")
	}
	switch {
	case strings.HasPrefix(line, "stop "):
		h.old = false
	case strings.HasPrefix(line, "start "):
		h.old = true
	case strings.Contains(line, " up "):
		h.new = true
	case strings.HasSuffix(line, " down"):
		h.new = false
	case strings.Contains(line, "/croft/from") && h.old:
		h.t.Error("Croft copied the settings while the old one ran")
	}
	if h.old && h.new {
		h.t.Errorf("both ran together after %s", line)
	}
	if bad {
		return "", errors.New("docker said no")
	}
	return "10\t/croft/1\n20\t/croft/2\n", nil
}

// moveIn returns the plan of a small move to a folder.
func moveIn(folder string) change.Plan {
	steps, down := newStack(folder)
	copying := engine.Step{Do: engine.Copy, Image: "x", From: engine.Folder{Path: "/srv/old/fetcher"}, To: engine.Folder{Path: folder + "/settings/fetcher"}}
	old := engine.Step{Do: engine.StopOld, Container: "media", ID: "abc"}
	all := []engine.Step{
		{Do: engine.Pull, Image: "x"}, steps[0], {Do: engine.Measure, Image: "x", From: copying.From, Also: []engine.Folder{{Path: "/b"}}, To: engine.Folder{Path: folder}},
		old, copying, {Do: engine.GiveOwner, Image: "x", Folders: &engine.Folders{In: folder + "/settings/fetcher", UID: 1, GID: 1}},
		steps[2], steps[3],
		{Do: engine.Move, Container: "keeper", Entry: &engine.Entry{
			App: "Keeper", What: "Fetcher", List: "/clients", Each: ".", Put: "/clients/{id}",
			Same: []pack.Test{{At: "host", Is: "localhost"}}, To: []pack.Test{{At: "host", Is: "fetcher"}},
		}},
	}
	old.Do = engine.StartOld
	return change.MoveOver(change.Plan{
		Title: "Move.", Steps: all, Back: []engine.Return{{Step: down, From: 8}, {Step: old, From: 4}}, Done: "Moved.", Undone: "The old one runs again.",
	}, "media")
}

// move approves the plan and carries it out.
func (h *house) move(folder string, app *newcomer, after ...engine.Result) (change.Outcome, history.Entry) {
	h.t.Helper()
	server := httptest.NewServer(app)
	h.t.Cleanup(server.Close)
	s := &stack{run: h.docker, looks: []engine.Report{report(), report(after...)}, open: func(context.Context, string) (engine.Door, error) {
		return engine.Door{URL: server.URL}, nil
	}}
	s.again = func(context.Context) (change.Plan, error) { return moveIn(folder), nil }
	out, entry, err := s.apply(h.t, h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	return out, entry
}

func keeper() *newcomer {
	return &newcomer{entries: []map[string]any{{"id": 1, "name": "Mine", "host": "localhost", "tag": "kept"}}}
}

func TestMoveOver(t *testing.T) {
	h, app := &house{t: t, old: true, id: "abc"}, keeper()
	out, entry := h.move(filepath.Join(t.TempDir(), "croft"), app, ok("keeper/answers"))
	if out.Result != history.Worked || out.Say != "Moved." || h.old || !h.new {
		t.Fatalf("got %+v, and the old one runs: %t, the new ones: %t", out, h.old, h.new)
	}
	if e := app.entries[0]; e["host"] != "fetcher" || e["tag"] != "kept" || app.posts != 0 {
		t.Errorf("the entry is %v", e)
	}
	entry.ID, entry.Result = 7, history.Worked
	id, plan, moved := change.Moved([]history.Entry{entry})
	if !moved || id != 7 || plan.Moves != "media" {
		t.Errorf("the history says %d %t %+v", id, moved, plan)
	}
}

// Whatever goes wrong, and wherever, the old one runs again and the new ones don't.
func TestMoveOverFails(t *testing.T) {
	for _, tt := range []struct {
		name, fail string
		half       bool
		// stopped is false if the old one never stopped.
		stopped bool
	}{
		{name: "no download", fail: "pull"},
		{name: "no measure", fail: "du"},
		{name: "it doesn't stop", fail: "stop --time", stopped: true},
		{name: "it stops and says that it didn't", fail: "stop --time", half: true, stopped: true},
		{name: "no copy", fail: "--entrypoint cp", stopped: true},
		{name: "no owner", fail: "chown", stopped: true},
		{name: "no start", fail: " up ", stopped: true},
		{name: "half a start", fail: " up ", half: true, stopped: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h, app := &house{t: t, old: true, id: "abc", fail: tt.fail, half: tt.half}, keeper()
			out, _ := h.move(filepath.Join(t.TempDir(), "croft"), app)
			if !h.old || h.new || out.Result == history.Worked {
				t.Errorf("the old one runs: %t, the new ones: %t, and Croft says %+v", h.old, h.new, out)
			}
			if started := slices.Contains(h.ran, "start media"); started != tt.stopped {
				t.Errorf("Croft ran %q", h.ran)
			}
		})
	}
	t.Run("an app doesn't take its new address", func(t *testing.T) {
		h := &house{t: t, old: true, id: "abc"}
		if out, _ := h.move(filepath.Join(t.TempDir(), "croft"), &newcomer{busy: 1 << 30}); out.Result != history.Undone || !h.old || h.new {
			t.Errorf("got %+v, %t, %t", out, h.old, h.new)
		}
	})
	t.Run("a file in the way", func(t *testing.T) {
		h := &house{t: t, old: true, id: "abc"}
		folder := t.TempDir()
		if err := os.WriteFile(filepath.Join(folder, "compose.yaml"), []byte("name: other\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, _ := h.move(folder, keeper()); out.Result != history.Undone || !h.old || h.new {
			t.Errorf("got %+v, %t, %t", out, h.old, h.new)
		}
	})
	t.Run("another container has the name now", func(t *testing.T) {
		h := &house{t: t, old: true, id: "other"}
		if out, _ := h.move(filepath.Join(t.TempDir(), "croft"), keeper()); out.Result != history.Failed || !h.old || slices.Contains(h.ran, "stop --time 120 media") {
			t.Errorf("got %+v after %q", out, h.ran)
		}
	})
	for _, topic := range []pack.Topic{pack.Running, pack.Connections, pack.Storage, pack.Accounts} {
		t.Run("broken afterwards: "+string(topic), func(t *testing.T) {
			h, bad := &house{t: t, old: true, id: "abc"}, broken("keeper/x")
			bad.Topic = topic
			out, _ := h.move(filepath.Join(t.TempDir(), "croft"), keeper(), bad)
			if back := topic != pack.Accounts; h.old != back || h.new == back || (out.Result == history.Undone) != back {
				t.Errorf("got %+v, %t, %t", out, h.old, h.new)
			}
			if topic == pack.Accounts && len(out.Next) != 1 {
				t.Errorf("Croft doesn't say what is broken: %+v", out)
			}
		})
	}
}

// Croft can be cut off anywhere. The next one starts the old container again.
func TestMoveOverCutOff(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "croft")
	plan := moveIn(folder)
	resume := func(t *testing.T, plan change.Plan, step int, h *house) (change.Outcome, bool, []history.Entry) {
		t.Helper()
		log, err := history.Open(t.Context(), t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = log.Close() }()
		id, err := log.Begin(t.Context(), plan.Title, plan)
		if err == nil {
			err = log.Did(t.Context(), id, step)
		}
		if err != nil {
			t.Fatal(err)
		}
		s := &stack{looks: []engine.Report{report()}}
		c := change.Changer{Look: s.look, Docker: h.docker, Log: log, Tell: func(string) {}, Settle: 20 * time.Millisecond, Pause: time.Millisecond, Down: time.Hour}
		out, done, err := c.FinishMove(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		entries, err := log.Entries(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return out, done, entries
	}
	for step := range len(plan.Steps) + 1 {
		// In step 4 the old one stops, and in step 8 the new ones start.
		h := &house{t: t, old: step < 4, new: step >= 8, id: "abc"}
		out, done, entries := resume(t, plan, step, h)
		if !done || !h.old || h.new || entries[0].Result == history.Running {
			t.Errorf("cut off after step %d: %+v, %t, %t, %s", step, out, h.old, h.new, entries[0].Result)
		}
	}
	back, err := change.GoBack(1, plan, engine.Step{Do: engine.ComposeDown, Compose: &docker.Compose{}}, engine.Step{Do: engine.ComposeAll, Compose: &docker.Compose{}})
	if err != nil {
		t.Fatal(err)
	}
	for step := range 3 {
		h := &house{t: t, old: step == 2, new: step == 0, id: "abc"}
		if out, done, _ := resume(t, back, step, h); !done || out.Result != history.Worked || !h.old || h.new {
			t.Errorf("going back was cut off after step %d: %+v, %t, %t", step, out, h.old, h.new)
		}
	}
	h := &house{t: t, old: true, id: "abc"}
	if out, done, entries := resume(t, change.Build(change.Plan{Title: "Something else"}), 0, h); done || len(h.ran) > 0 || entries[0].Result != history.Running {
		t.Errorf("another change: %+v, %t, %q", out, done, h.ran)
	}
}

func TestGoBack(t *testing.T) {
	move := moveIn("/srv/croft")
	_, down := newStack("/srv/croft")
	up := down
	up.Do = engine.ComposeAll
	plan, err := change.GoBack(3, move, down, up)
	if err != nil {
		t.Fatal(err)
	}
	do := func(h *house) (change.Outcome, history.Entry) {
		s := &stack{run: h.docker, looks: []engine.Report{report(ok("keeper/answers")), report()}, again: func(context.Context) (change.Plan, error) { return plan, nil }}
		out, entry, err := s.apply(t, t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return out, entry
	}
	h := &house{t: t, new: true, id: "abc"}
	out, went := do(h)
	if out.Result != history.Worked || out.Say != "The old one runs again." || !h.old || h.new {
		t.Errorf("got %+v, %t, %t", out, h.old, h.new)
	}
	// If the old one doesn't start, the new ones come back.
	h = &house{t: t, new: true, id: "abc", fail: "start media"}
	if out, _ := do(h); out.Result == history.Worked || h.old || !h.new {
		t.Errorf("got %+v, %t, %t", out, h.old, h.new)
	}

	entryOf := func(id int64, p change.Plan) history.Entry {
		text, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return history.Entry{ID: id, Plan: text, Result: history.Worked, Step: len(p.Steps), Started: time.Now()}
	}
	steps, _ := newStack("/srv/croft")
	added := entryOf(4, change.Build(change.Plan{Title: "Add an app", Steps: steps, Back: []engine.Return{{Step: up, From: 1}}}))
	before := entryOf(2, change.Plan{Title: "An older one", Undone: "x", Steps: []engine.Step{start}, Back: []engine.Return{{Step: start, From: 1}}})
	went.ID = 5
	moved := entryOf(3, move)

	// After that, there is nothing left of what happened to the separate apps.
	undo, err := change.TakeBack([]history.Entry{went, added, moved, before}, time.Now())
	if err != nil || undo.Undoes != 2 {
		t.Errorf("undo is %+v, %v", undo, err)
	}
	if _, _, still := change.Moved([]history.Entry{went, added, moved}); still {
		t.Error("Croft thinks that the apps are still separate")
	}
	if id, _, still := change.Moved([]history.Entry{added, moved}); !still || id != 3 {
		t.Error("Croft forgot the move")
	}
	// Undo right after a move is the same as going back.
	undo, err = change.TakeBack([]history.Entry{moved, before}, time.Now())
	if err != nil || undo.Undoes != 3 || undo.Moves != "media" || len(undo.Steps) != 2 || undo.Steps[1].Do != engine.StartOld {
		t.Errorf("undo is %+v, %v", undo, err)
	}
}
