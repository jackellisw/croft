package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// A move takes apps out of a container that holds several. The old container
// only ever gets a stop and a start, so going back is always the same: take the
// new containers away, and then start the old one. In that order, both never
// have the same ports. See docs/decisions/0042-move-to-separate-apps.md.

// MoveOver makes the plan for a move out of a container. from fills in the words.
func MoveOver(from Plan, container string) Plan {
	from.New, from.Moves, from.Affects = true, container, []string{container}
	return sign(from)
}

// Moved finds the move that the stack came from, unless somebody went back.
func Moved(entries []history.Entry) (id int64, move Plan, ok bool) {
	for _, e := range entries { // The newest comes first.
		var p Plan
		if json.Unmarshal(e.Plan, &p) != nil || p.Moves == "" || p.Undoes != 0 && !didAll(e, p) {
			continue
		}
		return e.ID, p, p.Undoes == 0 && (e.Result == history.Worked || e.Result == history.NotFixed)
	}
	return 0, Plan{}, false
}

// GoBack makes the plan that starts the old container again. down takes the
// stack away as it is now, and up brings it back if the old one doesn't start.
func GoBack(id int64, move Plan, down, up engine.Step) (Plan, error) {
	i := slices.IndexFunc(move.Back, func(r engine.Return) bool { return r.Do == engine.StartOld })
	if i < 0 {
		return Plan{}, engine.Refusal("Croft can't tell which container is the old one")
	}
	start := move.Back[i].Step
	stop := start
	stop.Do = engine.StopOld
	return sign(Plan{
		Title: "Go back to the old one.", Say: "It is as it was when you moved.", Steps: []engine.Step{down, start},
		Back:   []engine.Return{{Step: stop, From: 2}, {Step: up, From: 1}},
		Undo:   "The new folder stays. To use separate apps again, move again.",
		Undoes: id, New: true, Moves: move.Moves, Done: "The old one runs again.",
	}), nil
}

// decides reports whether a problem of this kind means that a move went wrong.
// An account that has expired had done so before too.
func decides(t pack.Topic) bool {
	return t == pack.Running || t == pack.Connections || t == pack.Storage
}

// old stops the old container or starts it, and makes sure that it did.
func (c Changer) old(ctx context.Context, step engine.Step) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	inspect := func(what string) (string, error) {
		said, err := c.Docker(ctx, "container", "inspect", "--format", what, step.Container)
		return strings.TrimSpace(said), err
	}
	if id, err := inspect("{{.Id}}"); err != nil {
		return unchanged{err}
	} else if id != step.ID {
		return unchanged{fmt.Errorf("container %s isn't the one that Croft looked at", step.Container)}
	}
	if _, err := c.Docker(ctx, step.Docker()...); err != nil {
		return err
	}
	if step.Do == engine.StartOld {
		time.Sleep(c.Pause) // One that can't run ends at once.
	}
	running, err := inspect("{{.State.Running}} {{.State.Restarting}}")
	switch {
	case err != nil:
		return err
	case step.Do == engine.StopOld && running != "false false":
		return fmt.Errorf("container %s is still running", step.Container)
	case step.Do == engine.StartOld && running != "true false":
		return fmt.Errorf("container %s doesn't keep running", step.Container)
	}
	return nil
}

// GoesBack reports whether Croft takes a plan back by itself if it was cut off
// in the middle: a move, or one that is only good as a whole.
func (p Plan) GoesBack() bool { return p.Moves != "" || p.Whole }

// FinishMove deals with such a plan that an earlier Croft was cut off in. The
// approval for the plan covers going back, so nobody has to ask for this. done
// is false if there was none.
func (c Changer) FinishMove(ctx context.Context) (out Outcome, done bool, err error) {
	entries, err := c.Log.Entries(ctx)
	if err != nil || len(entries) == 0 || entries[0].Result != history.Running {
		return Outcome{}, false, err
	}
	e := entries[0]
	var plan Plan
	if err := json.Unmarshal(e.Plan, &plan); err != nil || !plan.GoesBack() {
		return Outcome{}, false, err
	}
	// The step that Croft was busy with can still be going on in Docker. Doing it
	// once more waits for that.
	if e.Step < len(plan.Steps) {
		switch step := plan.Steps[e.Step]; step.Do {
		case engine.StopOld:
			_ = c.do(ctx, step)
		case engine.ComposeAll:
			if i := slices.IndexFunc(plan.Back, func(r engine.Return) bool { return r.Do == engine.ComposeDown }); i >= 0 {
				_ = c.do(ctx, plan.Back[i].Step)
				time.Sleep(c.Pause)
			}
		}
	}
	const why = "Croft was cut off in the middle of this."
	switch started := min(e.Step+1, len(plan.Steps)); {
	case plan.Undoes != 0:
		out = Outcome{Result: history.Worked, Say: plan.Done}
		for i, step := range plan.Steps { // Each of them can be done twice.
			if err := c.do(ctx, step); err != nil && !errors.Is(err, engine.ErrAlready) {
				out = Outcome{Result: history.Failed, Say: fmt.Sprintf("%s It couldn't finish: %v. These commands are left to do:\n%s", why, err, commands(plan.Steps[i:]))}
				break
			}
			if err := c.Log.Did(ctx, e.ID, i+1); err != nil {
				return Outcome{}, true, err
			}
		}
	case len(applies(plan.Back, started)) == 0:
		out = Outcome{Result: history.Failed, Say: why + " What you had still runs, and nothing about it changed."}
	default:
		out = c.goBack(ctx, plan, started, engine.Report{}, why)
	}
	return out, true, c.Log.End(ctx, e.ID, out.Result, out.Say)
}
