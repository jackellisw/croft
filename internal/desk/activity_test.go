package desk_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

var noon = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func entry(t *testing.T, id int64, p change.Plan, result history.Result, step int) history.Entry {
	t.Helper()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return history.Entry{ID: id, Title: p.Title, Plan: data, Started: noon.Add(time.Duration(id) * time.Hour), Result: result, Step: step, Say: "It went well."}
}

func updateOf(app string) change.Plan {
	up := engine.Step{Do: engine.Restart, Container: app}
	return change.Update(engine.Update{
		Container: app, App: "Films", Newest: "sha256:2", Steps: []engine.Step{{Do: engine.Pull, Container: app, Image: app + ":2"}, up},
		Back: []engine.Return{{Step: up, From: 2}},
	}, false)
}

func TestEvents(t *testing.T) {
	again := engine.Report{Apps: []engine.App{{Container: "player", Name: "Player", About: engine.About{Restart: []engine.Step{{Do: engine.Restart, Container: "player"}}}}}}
	restart, err := change.Restart(again, "player")
	if err != nil {
		t.Fatal(err)
	}
	entries := []history.Entry{
		entry(t, 6, change.Search(seek), history.Worked, 1),
		entry(t, 5, restart, history.Worked, 1),
		entry(t, 4, plan(unmount, start), history.Failed, 1),
		entry(t, 3, plan(engine.Step{Do: engine.Restart, Container: "films"}), history.Worked, 1),
		entry(t, 2, updateOf("player"), history.Worked, 2),
		entry(t, 1, updateOf("films"), history.Worked, 2),
	}
	var got []string
	for _, e := range desk.Events(entries, false, noon) {
		done := ""
		for _, s := range e.Steps {
			done += map[bool]string{true: "x", false: "-"}[s.Done]
		}
		got = append(got, fmt.Sprintf("%d %s|%s|%s|%t|%s", e.ID, e.Title, e.App, e.Result, e.CanUndo, done))
	}
	want := `6 Search again for Mr. Film (1999)|finder|worked|false|x
5 Restart Player|player|worked|false|x
4 Start it|films|failed|false|x-
3 Restart container films|films|worked|false|x
2 Update Films|player|worked|true|xx
1 Update Films|films|worked|false|xx`
	if all := strings.Join(got, "\n"); all != want {
		t.Errorf("got\n%s\nwant\n%s", all, want)
	}
}

// Taking a change back uses up the way back, and the one before it is next.
func TestEventsAfterAnUndo(t *testing.T) {
	entries := []history.Entry{entry(t, 2, updateOf("player"), history.Worked, 2), entry(t, 1, updateOf("films"), history.Worked, 2)}
	undo, err := change.TakeBack(entries, noon)
	if err != nil {
		t.Fatal(err)
	}
	events := desk.Events(append([]history.Entry{entry(t, 3, undo, history.Worked, 1)}, entries...), false, noon)
	if events[0].CanUndo || events[1].CanUndo || !events[2].CanUndo || events[0].App != "player" {
		t.Errorf("got %+v", events)
	}
}

func TestEventThatHasNotEnded(t *testing.T) {
	entries := []history.Entry{entry(t, 1, updateOf("films"), history.Running, 1)}
	if e := desk.Events(entries, true, noon)[0]; e.Result != "running" || e.CanUndo {
		t.Errorf("while Croft makes the change: %+v", e)
	}
	e := desk.Events(entries, false, noon)[0]
	if e.Result != "failed" || e.Say != "Croft was cut off after 1 of 2 steps. Check how things are now." || !e.CanUndo {
		t.Errorf("after Croft was cut off: %+v", e)
	}
}

// A plan names the key that it needs, and never holds it. The page shows no more than that.
func TestEventHoldsNoSecret(t *testing.T) {
	body := json.RawMessage(`{"name":"sam","password":"` + engine.Typed("login.password") + `"}`)
	p := change.Build(change.Plan{Title: "Build a new stack in /srv/media.", Steps: []engine.Step{
		{Do: engine.Add, Container: "films", Entry: &engine.Entry{App: "Films", What: "your login", Post: "/login", Body: body, Asked: true}},
		{Do: engine.WriteFile, Container: "tunnel", File: &engine.File{Path: "/srv/media/wg0.conf", Typed: "WireGuard file"}},
	}})
	e := desk.Events([]history.Entry{entry(t, 1, p, history.Worked, 2)}, false, noon)[0]
	if e.App != "" || e.Title != "Build a new stack in /srv/media" {
		t.Errorf("got %+v", e)
	}
	if !strings.Contains(e.Steps[0].Command, "{typed login.password}") || !strings.Contains(e.Steps[1].Command, "Croft doesn't show") {
		t.Errorf("the commands don't say where a secret goes: %+v", e.Steps)
	}
}

func TestNoEvents(t *testing.T) {
	if got := desk.Events(nil, false, noon); got == nil || len(got) != 0 {
		t.Errorf("got %#v, want an empty list, because the page can't use null", got)
	}
}
