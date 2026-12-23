package change

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// ErrAnother is the reason to stop waiting if a person approved another plan.
var ErrAnother = errors.New("you approved something else")

// finish does the steps that have to wait until a new app is ready. The rest of
// the plan is done, and soon says how that went. The apps run, so nothing that
// happens here takes them away again. See docs/decisions/0036-steps-that-come-later.md.
func (c Changer) finish(ctx, whole context.Context, entry int64, plan Plan, before engine.Report, soon Outcome, first progress) (out Outcome) {
	var went progress
	defer func() { out.Left = append(went.left, out.Left...) }()
	late := plan.Late()
	forget := func() {
		if c.Forget != nil {
			c.Forget()
		}
	}
	if plan.Steps[late].Claim == nil { // That one is about to use it.
		forget()
	}
	// Croft can be cut off during the wait, so it writes down now that this isn't all.
	say := soon.Say + " " + waitsFor(plan.Steps[late])
	if err := c.Log.End(whole, entry, history.Unfinished, say); err != nil {
		return unfinished(soon, plan, late, fmt.Sprintf("Croft can't write to its history: %v.", err))
	}
	c.Tell(soon.Say)
	deadline := time.Now().Add(c.Longest)
	var owed []engine.Step
	unsigned := ""
	for i := late; i < len(plan.Steps); i++ {
		step := plan.Steps[i]
		if unsigned != "" && (first.shut.blocks(step) || first.shut.closes(plan.Steps, i)) {
			if owed = append(owed, step); step.Entry != nil && step.Entry.Login != nil {
				first.shut[step.Container] = true
			}
			continue
		}
		c.Tell(step.Say())
		if step.Do == engine.WaitFor {
			c.reach(Point{Stage: Waiting, Step: i})
			if why := c.wait(ctx, whole, entry, step, deadline); why != "" {
				return unfinished(soon, plan, i, why)
			}
		} else {
			if ctx.Err() != nil {
				return unfinished(soon, plan, i, stopped(ctx))
			}
			c.reach(Point{Stage: Doing, Step: i})
			left, err := c.attempt(whole, step, first.shut)
			if step.Claim != nil {
				forget()
			}
			if errors.Is(err, errUnsigned) {
				return unfinished(soon, plan, i, waitsFor(step))
			}
			if left != nil {
				if went.miss(c, i, *left); step.Claim != nil {
					unsigned, owed = left.say, append(owed, step)
				}
			} else if err != nil {
				out := unfinished(c.now(ctx, plan, before, soon), plan, i, fmt.Sprintf("Step %d of %d didn't work. %v.", i+1, len(plan.Steps), err))
				out.Broke = true
				return out
			}
		}
		if unsigned != "" {
			continue // The history must not say that the app has its owner.
		}
		if err := c.Log.Did(whole, entry, i+1); err != nil {
			return unfinished(soon, plan, i+1, fmt.Sprintf("Croft can't write to its history: %v.", err))
		}
	}
	out, _ = c.settle(ctx, plan, before, false)
	if unsigned != "" {
		out.Result, out.Rest = history.Unfinished, owed
	}
	return out
}

func waitsFor(step engine.Step) string {
	if step.Claim != nil {
		return "The last steps wait until you sign in to " + step.Claim.App + "."
	}
	return "The last steps wait for " + step.Wait.App + "."
}

// wait returns once the app is ready. Otherwise it says why Croft doesn't wait
// any longer. Other plans can go on in the meantime, and one of those ends it.
func (c Changer) wait(ctx, whole context.Context, entry int64, step engine.Step, deadline time.Time) (why string) {
	if err := c.Log.Rest(); err != nil {
		return fmt.Sprintf("Croft can't leave its history to others: %v.", err)
	}
	for {
		ready, err := c.Ready(ctx, step.Container)
		if ctx.Err() != nil {
			return stopped(ctx)
		}
		newest, failed := c.Log.Newest(whole)
		if failed == nil && newest != entry {
			return another
		}
		if ready && err == nil {
			err := c.Log.Resume()
			if err == nil {
				break
			}
			if !errors.Is(err, history.ErrBusy) {
				return fmt.Sprintf("Croft can't write to its history: %v.", err)
			}
			// Another Croft reads it, or begins a change. The next look tells which.
		}
		if !time.Now().Add(c.Between).Before(deadline) {
			return fmt.Sprintf("%s wasn't ready after %s.", step.Wait.App, hours(c.Longest))
		}
		select {
		case <-ctx.Done():
		case <-time.After(c.Between):
		}
	}
	// One that began and ended since the last question counts too.
	if newest, err := c.Log.Newest(whole); err != nil || newest != entry {
		return another
	}
	return ""
}

const another = "Croft stopped waiting, because you approved something else."

func stopped(ctx context.Context) string {
	if errors.Is(context.Cause(ctx), ErrAnother) {
		return another
	}
	return "You stopped Croft before the last steps."
}

func hours(d time.Duration) string {
	if n := int(d.Hours()); n > 0 {
		return fmt.Sprintf("%d hours", n)
	}
	return d.String()
}

// unfinished is the outcome if the steps from next on are left.
func unfinished(out Outcome, plan Plan, next int, why string) Outcome {
	out.Result, out.Say = history.Unfinished, out.Say+" "+why
	out.Rest = plan.Steps[next:]
	return out
}

// now looks once at how things are. Without an answer, the last one still counts.
func (c Changer) now(ctx context.Context, plan Plan, before engine.Report, last Outcome) Outcome {
	after, err := c.Look(ctx, false)
	if err != nil {
		return last
	}
	out, _ := compare(plan, before, after)
	return out
}
