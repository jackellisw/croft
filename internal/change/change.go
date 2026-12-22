package change

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// ErrChanged means the stack isn't how it was when the plan was made.
var ErrChanged = errors.New("the stack changed after Croft made this plan, so nothing was done")

// A Changer carries out plans.
type Changer struct {
	// Look checks the stack.
	Look func(context.Context) (engine.Report, error)
	// Docker runs the docker program with these arguments.
	Docker func(ctx context.Context, args ...string) error
	Log    *history.Log
	// Tell hears about each step as it starts.
	Tell func(string)
	// Settle is how long the apps get to start working again. Pause is the
	// time between looks.
	Settle, Pause time.Duration
}

// An Outcome is what a plan did.
type Outcome struct {
	Result history.Result
	Say    string
	// Worse lists what worked before the change and doesn't now.
	Worse []engine.Result
	// Next lists the other problems there are now.
	Next []engine.Result
}

// Apply carries out a plan that a person approved. An error means that Croft
// did nothing. After the first step, how it went is in the outcome.
func (c Changer) Apply(ctx context.Context, plan Plan, yes *approval.Approval) (Outcome, error) {
	if err := yes.Use(plan.ID); err != nil {
		return Outcome{}, err
	}
	before, err := c.Look(ctx)
	if err != nil {
		return Outcome{}, err
	}
	// Croft runs the plan it has just made, never the one it was given.
	plans := Plans(before)
	i := slices.IndexFunc(plans, func(p Plan) bool { return p.ID == plan.ID })
	if i < 0 {
		return Outcome{}, ErrChanged
	}
	plan = plans[i]
	entry, err := c.Log.Begin(ctx, plan.Title, plan)
	if err != nil {
		return Outcome{}, fmt.Errorf("croft can't write to its history, so nothing was done: %w", err)
	}
	// From here, a person who stops Croft still gets the step finished and written down.
	whole := context.WithoutCancel(ctx)
	out := c.run(ctx, whole, entry, plan)
	if out.Result == "" {
		out = c.settle(ctx, plan, before)
	}
	return out, c.Log.End(whole, entry, out.Result, out.Say)
}

// run does the steps. It returns an outcome only if it couldn't do them all.
func (c Changer) run(ctx, whole context.Context, entry int64, plan Plan) Outcome {
	for i, step := range plan.Steps {
		if ctx.Err() != nil {
			return Outcome{Result: history.Failed, Say: fmt.Sprintf("You stopped Croft after %d of %d steps.", i, len(plan.Steps))}
		}
		c.Tell(step.Say())
		stepCtx, cancel := context.WithTimeout(whole, 2*time.Minute)
		err := c.Docker(stepCtx, step.Docker()...)
		cancel()
		if err != nil {
			return Outcome{Result: history.Failed, Say: fmt.Sprintf("Step %d of %d didn't work, so Croft stopped there. %v", i+1, len(plan.Steps), err)}
		}
		if err := c.Log.Did(whole, entry, i+1); err != nil {
			return Outcome{Result: history.Failed, Say: fmt.Sprintf("Croft did %d of %d steps, and then it couldn't write to its history: %v", i+1, len(plan.Steps), err)}
		}
	}
	return Outcome{}
}

// settle looks at the stack until all is well or the time is up. Apps need a
// moment to start.
func (c Changer) settle(ctx context.Context, plan Plan, before engine.Report) Outcome {
	c.Tell("Check that it worked.")
	deadline := time.Now().Add(c.Settle)
	for {
		after, err := c.Look(ctx)
		if err != nil {
			return Outcome{Result: history.NotFixed, Say: fmt.Sprintf("Croft did every step, but couldn't check the stack afterwards: %v", err)}
		}
		out, sure := compare(plan, before, after)
		if sure && out.Result == history.Worked && len(out.Worse) == 0 && len(out.Next) == 0 || time.Now().After(deadline) {
			return out
		}
		select {
		case <-ctx.Done():
		case <-time.After(c.Pause):
		}
	}
}

// compare says what changed. It isn't sure while an app is still starting.
func compare(plan Plan, before, after engine.Report) (out Outcome, sure bool) {
	was := map[string]pack.Status{}
	for _, r := range before.Results {
		was[r.ID] = r.Status
	}
	out, sure = Outcome{Result: history.Worked, Say: "Fixed."}, true
	for _, r := range after.Results {
		if r.Status == pack.Unknown && !r.NeedsYes && was[r.ID] != pack.Unknown {
			sure = false
		}
	}
	for _, r := range after.Problems() {
		switch {
		case r.ID == plan.Problem:
			out.Result, out.Say = history.NotFixed, "Croft did every step, but the problem is still there."
		case was[r.ID] == pack.OK:
			out.Worse = append(out.Worse, r)
		case was[r.ID] != pack.Broken:
			out.Next = append(out.Next, r)
		}
	}
	return out, sure
}

// CLI runs the docker program against the daemon at socket. No shell is involved.
func CLI(socket string) func(ctx context.Context, args ...string) error {
	return func(ctx context.Context, args ...string) error {
		if len(args) == 0 {
			return errors.New("croft doesn't know how to do this step")
		}
		var said bytes.Buffer
		cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // The steps in internal/engine choose the arguments.
		// The daemon that Croft checked is the one to change, whatever the user's Docker settings say.
		cmd.Env = append(os.Environ(), "DOCKER_HOST=unix://"+socket, "DOCKER_CONTEXT=")
		cmd.Stderr = &said
		err := cmd.Run()
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("croft can't find the docker program")
		}
		if err != nil {
			text := strings.Join(strings.Fields(said.String()), " ")
			return fmt.Errorf("docker said %.300q", text)
		}
		return nil
	}
}
