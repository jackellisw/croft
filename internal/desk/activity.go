package desk

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// Events describes the changes in the history for the page. The newest comes
// first in both. changing says that Croft is making the newest one right now.
//
// A plan holds no key or password, only the names of the places where they go.
// So the commands here have none either.
func Events(entries []history.Entry, changing bool, now time.Time) []api.Event {
	events := []api.Event{}
	var back int64
	if undo, err := change.TakeBack(entries, now); err == nil && !changing && undo.Ready() == nil {
		back = undo.Undoes
	}
	for i, e := range entries {
		var p change.Plan
		if json.Unmarshal(e.Plan, &p) != nil {
			p = change.Plan{} // An older Croft may have written it. What happened still counts.
		}
		event := api.Event{
			ID: e.ID, Title: titleOf(e, p), App: about(p), Started: e.Started, Result: string(e.Result), Say: e.Say,
			CanUndo: e.ID == back, Steps: []api.EventStep{},
		}
		if e.Result == history.Running && (i > 0 || !changing) {
			event.Result = string(history.Failed)
			event.Say = fmt.Sprintf("Croft was cut off after %d of %d steps. Check how things are now.", e.Step, len(p.Steps))
		}
		for n, s := range p.Steps {
			event.Steps = append(event.Steps, api.EventStep{Say: strings.TrimSuffix(s.Say(), "."), Command: s.Command(), Done: n < e.Step})
		}
		events = append(events, event)
	}
	return events
}

// titleOf says what Croft did. For a fix, the title in the history says what was wrong.
func titleOf(e history.Entry, p change.Plan) string {
	title := e.Title
	switch {
	case searches(p):
		return strings.TrimSuffix(title, ".") // A name such as "Mr. Robot" isn't the end of a sentence.
	case p.Problem == "":
	case len(p.Steps) == 1:
		title = p.Steps[0].Say()
	case p.Say != "":
		title = p.Say
	}
	title, _, _ = strings.Cut(title, ". ")
	return strings.TrimSuffix(title, ".")
}

// about names the container that a plan is about, or nothing if that is the whole stack.
func about(p change.Plan) string {
	if app := cmp.Or(p.App, p.Restarts); app != "" {
		return app
	}
	if searches(p) {
		return p.Steps[0].Container
	}
	container, _, _ := strings.Cut(p.Problem+p.Returns, "/") // Only one of the two is set.
	return container
}

// searches reports whether a plan has an app search for one item again.
func searches(p change.Plan) bool { return len(p.Steps) == 1 && p.Steps[0].Do == engine.Seek }
