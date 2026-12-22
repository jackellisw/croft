package change

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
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
	// Look checks the stack. It reads part of a film only if reads is true.
	Look func(ctx context.Context, reads bool) (engine.Report, error)
	// Docker runs the docker program with these arguments, and returns what it wrote.
	Docker func(ctx context.Context, args ...string) (string, error)
	// Open finds the way in to the app in a container.
	Open func(ctx context.Context, container string) (engine.Door, error)
	Log  *history.Log
	// Files is where the originals of edited files go.
	Files string
	// Tell hears about each step as it starts.
	Tell func(string)
	// Settle is how long the apps get to start working again. Pause is the
	// time between looks. Down is how long an app may stay down before Croft
	// stops waiting for it.
	Settle, Pause, Down time.Duration
}

// An Outcome is what a plan did.
type Outcome struct {
	Result history.Result
	Say    string
	// Worse lists what worked before the change and doesn't now.
	Worse []engine.Result
	// Next lists the other problems there are now.
	Next []engine.Result
	// Unsure lists what worked before, and that Croft can't check any more.
	Unsure []engine.Result
}

// Apply carries out a plan that a person approved. again makes the plan once
// more from how things are now. Croft runs that one, and only if it is the same
// as the approved one. An error means that Croft did nothing. After the first
// step, how it went is in the outcome.
func (c Changer) Apply(ctx context.Context, id string, again func(context.Context) (Plan, error), yes *approval.Approval) (Outcome, error) {
	if err := yes.Use(id); err != nil {
		return Outcome{}, err
	}
	plan, err := again(ctx)
	if err != nil {
		return Outcome{}, err
	}
	if plan.ID != id {
		return Outcome{}, ErrChanged
	}
	before, err := c.Look(ctx, plan.Reads)
	if err != nil {
		return Outcome{}, err
	}
	entry, err := c.Log.Begin(ctx, plan.Title, plan)
	if err != nil {
		return Outcome{}, fmt.Errorf("croft can't write to its history, so nothing was done: %w", err)
	}
	// From here, a person who stops Croft still gets the step finished and written down.
	whole := context.WithoutCancel(ctx)
	started, failure := c.run(ctx, whole, entry, plan)
	var out Outcome
	switch {
	case failure == "":
		if out = c.settle(ctx, plan, before); len(plan.Back) > 0 && len(out.Worse) > 0 {
			out = c.goBack(whole, plan, started, before, fmt.Sprintf("Afterwards, something that worked was broken. %s", out.Worse[0].Say))
		}
	case len(applies(plan.Back, started)) > 0:
		out = c.goBack(whole, plan, started, before, failure)
	default:
		out = Outcome{Result: history.Failed, Say: failure}
		if plan.Undoes != 0 && started > 0 {
			out.Say += " These commands are left to do:\n" + commands(plan.Steps[started-1:])
		}
	}
	if err := c.Log.End(whole, entry, out.Result, out.Say); err != nil {
		// The stack has changed, so this must not look like "nothing happened".
		out.Say += fmt.Sprintf(" Croft couldn't write that in its history: %v.", err)
	}
	return out, nil
}

// run does the steps. It returns how many it started, and what went wrong.
func (c Changer) run(ctx, whole context.Context, entry int64, plan Plan) (started int, failure string) {
	for i, step := range plan.Steps {
		if ctx.Err() != nil {
			return i, fmt.Sprintf("You stopped Croft after %d of %d steps.", i, len(plan.Steps))
		}
		c.Tell(step.Say())
		if err := c.do(whole, step); err != nil {
			return i + 1, fmt.Sprintf("Step %d of %d didn't work. %v.", i+1, len(plan.Steps), err)
		}
		if err := c.Log.Did(whole, entry, i+1); err != nil {
			return i + 1, fmt.Sprintf("Croft did %d of %d steps, and then it couldn't write to its history: %v.", i+1, len(plan.Steps), err)
		}
	}
	return len(plan.Steps), ""
}

// goBack takes the steps back, and says whether everything is as it was.
func (c Changer) goBack(ctx context.Context, plan Plan, started int, before engine.Report, why string) Outcome {
	c.Tell(why + " Croft puts things back.")
	back := applies(plan.Back, started)
	for i, step := range back {
		c.Tell(step.Say())
		if err := c.do(ctx, step); err != nil {
			return Outcome{Result: history.Failed, Say: fmt.Sprintf("%s Croft couldn't put everything back: %v. These commands are left to do:\n%s", why, err, commands(back[i:]))}
		}
	}
	out := c.settle(ctx, plan, before)
	out.Result = history.Undone
	out.Say = why + " Croft put back how it was."
	return out
}

func commands(steps []engine.Step) string {
	var list []string
	for _, s := range steps {
		list = append(list, "  "+s.Command())
	}
	return strings.Join(list, "\n")
}

// do runs one step.
func (c Changer) do(ctx context.Context, step engine.Step) error {
	if step.Do == engine.Set {
		ctx, cancel := context.WithTimeout(ctx, settingTime)
		defer cancel()
		return c.set(ctx, step)
	}
	if step.Do == engine.EditFile {
		return c.edit(ctx, step)
	}
	limit := 5 * time.Minute
	switch step.Do {
	case engine.Pull, engine.Measure, engine.Copy, engine.Empty, engine.Forget:
		limit = 2 * time.Hour // These depend on how much there is.
	}
	switch step.Do {
	case engine.Copy:
		// Croft makes the folder for a copy itself, so that only its owner can look inside.
		if step.To.Path != "" {
			if err := os.MkdirAll(step.To.Path, 0o700); err != nil {
				return err
			}
		}
	case engine.Empty, engine.Forget:
		if err := hasCopy(step); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	said, err := c.Docker(ctx, step.Docker()...)
	if err == nil && step.Do == engine.Measure {
		return room(said, step.To.Path)
	}
	return err
}

// settle looks at the stack until all is well or the time is up. Apps need a
// moment to start.
func (c Changer) settle(ctx context.Context, plan Plan, before engine.Report) Outcome {
	c.Tell("Check that everything works.")
	deadline := time.Now().Add(c.Settle)
	var down time.Time
	for {
		after, err := c.Look(ctx, false)
		if err != nil && ctx.Err() == nil && time.Now().Before(deadline) {
			time.Sleep(c.Pause) // A container can disappear while Croft looks, because Compose is replacing it.
			continue
		}
		if err != nil {
			return Outcome{Result: history.NotFixed, Say: fmt.Sprintf("Croft did every step, but couldn't check the stack afterwards: %v.", err)}
		}
		out, sure := compare(plan, before, after)
		now := time.Now()
		if !slices.ContainsFunc(after.Problems(), func(r engine.Result) bool { return plan.App != "" && r.ID == plan.App+"/running" }) {
			down = time.Time{}
		} else if down.IsZero() {
			down = now
		}
		done := sure && out.Result == history.Worked && len(out.Worse) == 0 && len(out.Next) == 0
		if done && plan.Reads {
			// Reading a film can cost money, so Croft does it once, when all else works.
			if after, err = c.Look(ctx, true); err == nil {
				out, _ = compare(plan, before, after)
			}
		}
		if done || now.After(deadline) || !down.IsZero() && now.Sub(down) >= c.Down {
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
	out = Outcome{Result: history.Worked, Say: "Fixed."}
	switch {
	case plan.Undoes != 0 && plan.App == "":
		out.Say = "Undone. The setting is as it was."
	case plan.Undoes != 0:
		out.Say = "Undone. " + plan.App + " is as it was before the update."
	case plan.App != "":
		out.Say = "Updated."
	}
	sure = true
	for _, r := range after.Results {
		if r.Status == pack.Unknown && !r.NeedsYes && was[r.ID] != pack.Unknown {
			sure = false
			if was[r.ID] == pack.OK {
				out.Unsure = append(out.Unsure, r)
			}
		}
	}
	if plan.Problem != "" {
		// Only an answer that says so means it's fixed.
		i := slices.IndexFunc(after.Results, func(r engine.Result) bool { return r.ID == plan.Problem })
		still := i < 0 || after.Results[i].Status != pack.OK
		// The same fault can come back under another name. A container that runs
		// again but doesn't mount anything is one.
		waited := map[string]bool{}
		for _, r := range before.Results {
			waited[r.ID] = r.BlockedBy == plan.Problem
		}
		again := slices.IndexFunc(after.Results, func(r engine.Result) bool {
			return r.Status == pack.Broken && waited[r.ID] && r.Container == containerOf(before, plan.Problem)
		})
		switch {
		case i >= 0 && after.Results[i].Status == pack.Unknown:
			out.Result, out.Say = history.NotFixed, "Croft did every step, but can't tell whether that fixed it."
		case still, again >= 0:
			out.Result, out.Say = history.NotFixed, "Croft did every step, but it didn't fix the problem."
		}
	}
	for _, r := range after.Problems() {
		switch {
		case r.ID == plan.Problem, r.ID == plan.Returns:
		// A new problem in an app that was updated comes from the update.
		case was[r.ID] == pack.OK, was[r.ID] != pack.Broken && slices.Contains(plan.Affects, r.Container):
			out.Worse = append(out.Worse, r)
		case was[r.ID] != pack.Broken:
			out.Next = append(out.Next, r)
		}
	}
	return out, sure
}

func containerOf(r engine.Report, id string) string {
	for _, result := range r.Results {
		if result.ID == id {
			return result.Container
		}
	}
	return ""
}

// hasCopy makes sure there is something to put back before a folder is emptied.
func hasCopy(empty engine.Step) error {
	if empty.From.Path == "" {
		return errors.New("croft doesn't know where the copy is")
	}
	folder, err := os.Open(empty.From.Path)
	if err == nil {
		_, err = folder.Readdirnames(1) // An empty folder gives io.EOF.
		_ = folder.Close()
	}
	// The copy has the same owner as the original, so Croft may not be able to look inside.
	if err != nil && !errors.Is(err, os.ErrPermission) {
		return fmt.Errorf("there is no copy in %s", empty.From.Path)
	}
	return nil
}

// room compares what du said with the free space for a copy.
func room(said, to string) error {
	const spare = 512 << 20 // The history and the apps need to write something too.
	fields := strings.Fields(said)
	if len(fields) == 0 {
		return errors.New("croft couldn't measure the folder")
	}
	kilobytes, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return errors.New("croft couldn't measure the folder")
	}
	at := to
	for {
		var disk syscall.Statfs_t
		err := syscall.Statfs(at, &disk)
		if errors.Is(err, syscall.ENOENT) && at != "/" {
			at = filepath.Dir(at)
			continue
		}
		if err != nil {
			return err
		}
		free := int64(disk.Bavail) * disk.Bsize //nolint:gosec // No disk is that big.
		if need := kilobytes<<10 + spare; free < need {
			return fmt.Errorf("a copy needs %d MB, and %s has %d MB free", need>>20, at, free>>20)
		}
		return nil
	}
}

// CLI runs the docker program against the daemon at socket. No shell is involved.
func CLI(socket string) func(ctx context.Context, args ...string) (string, error) {
	return func(ctx context.Context, args ...string) (string, error) {
		if len(args) == 0 {
			return "", errors.New("croft doesn't know how to do this step")
		}
		var out, said bytes.Buffer
		cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // The steps in internal/engine choose the arguments.
		// The daemon that Croft checked is the one to change, whatever the user's Docker settings say.
		cmd.Env = append(os.Environ(), "DOCKER_HOST=unix://"+socket, "DOCKER_CONTEXT=")
		cmd.Stdout, cmd.Stderr = &out, &said
		// Ctrl+C goes to every program in the terminal's group. Docker isn't in it,
		// so a step that has started also finishes.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.WaitDelay = time.Second // Something that docker started can outlive it.
		err := cmd.Run()
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("croft can't find the docker program")
		}
		if err != nil {
			if text := strings.Join(strings.Fields(said.String()), " "); text != "" {
				return "", fmt.Errorf("docker said %.300q", text)
			}
			return "", fmt.Errorf("docker stopped without a reason: %w", err)
		}
		return out.String(), nil
	}
}
