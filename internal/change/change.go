package change

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/signin"
)

// ErrChanged means the stack isn't how it was when the plan was made.
var ErrChanged = errors.New("the stack changed after Croft made this plan, so nothing was done")

// A Changer carries out plans.
type Changer struct {
	// Look checks the stack. It reads part of a film only if reads is true.
	Look func(ctx context.Context, reads bool) (engine.Report, error)
	// Plays makes sure that one media server plays a film. Only a plan that picks
	// another main one needs it.
	Plays func(ctx context.Context, container string) error
	// Docker runs the docker program with these arguments, and returns what it wrote.
	Docker func(ctx context.Context, args ...string) (string, error)
	// Open finds the way in to the app in a container.
	Open func(ctx context.Context, container string) (engine.Door, error)
	Log  *history.Log
	// Files is where the originals of edited files go.
	Files string
	// Tell hears about each step as it starts.
	Tell func(string)
	// Reach hears how far a plan is, for a page that draws it. It can be nil.
	Reach func(Point)
	// Typed holds the files that the person handed over, by container. They can
	// hold keys, so they are only here and in the app's own settings.
	Typed map[string]string
	// Own is the folder for Croft's own keys. A sign-in for an image goes there
	// while Docker needs it, or for longer if the person wants that.
	Own signin.Folder
	// Ready asks the app in a container whether the others can use it. Forget
	// drops what the person typed, before a wait that can take hours. A plan
	// without such a wait needs neither.
	Ready  func(ctx context.Context, container string) (bool, error)
	Forget func()
	// Keep keeps the key that Croft made in the app in a container. Only a plan
	// that makes one needs it.
	Keep func(container, key string) error
	// Ours reports whether Croft gave the app in a container its owner before. Only a
	// plan with that step needs it.
	Ours func(container string) bool
	// Web downloads the files that an app needs from the internet. It can be nil.
	Web *http.Client
	// Longest is how long Croft waits for new apps in all, and Between the time
	// between two questions.
	Longest, Between time.Duration
	// Settle is how long the apps get to start working again. Pause is the
	// time between looks. Down is how long an app may stay down before Croft
	// stops waiting for it.
	Settle, Pause, Down time.Duration
}

// A Stage is a part of carrying out a plan.
type Stage string

// The stages come in this order, and going back ends with another check.
const (
	Doing     Stage = "doing"
	Checking  Stage = "checking"
	GoingBack Stage = "going back"
	// Waiting comes after the first check. The apps run, and other plans can go on.
	Waiting Stage = "waiting"
)

// A Point is how far a plan is. Say describes a step that puts something back,
// because that isn't one of the plan's own steps.
type Point struct {
	Stage Stage
	// Step counts from 0.
	Step int
	// Soon marks the check that comes before a wait. Another one comes at the end.
	Soon bool
	Say  string
	// Missed means that the step at Step didn't work, and that the plan goes on.
	// Say is then what the person does about it, if that isn't clear by itself.
	Missed bool
}

func (c Changer) reach(p Point) {
	if c.Reach != nil {
		c.Reach(p)
	}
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
	// Untold lists what Croft couldn't check in a stack that it just built or changed.
	Untold []engine.Result
	// Left lists the accounts that an app didn't take, and the settings that
	// Croft left alone, and why.
	Left []string
	// Rest are the steps that are left, if the result is Unfinished. Broke means
	// that the first of them failed. Otherwise Croft never got to it.
	Rest  []engine.Step
	Broke bool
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
	if err := c.hasImages(ctx, plan); err != nil {
		return Outcome{}, err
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
	soon := plan.Late()
	went := c.run(ctx, whole, entry, plan, soon)
	var out Outcome
	switch {
	case went.wrong == "":
		// What the last look saw still counts if a person stops Croft here.
		if soon == 0 {
			out, _ = compare(plan, before, before) // It only finishes an earlier setup.
		} else {
			out, _ = c.settle(ctx, plan, before, soon < len(plan.Steps))
		}
		if len(plan.Back) > 0 && len(out.Worse) > 0 {
			out = c.goBack(whole, plan, went.started, before, fmt.Sprintf("Afterwards, something that worked was broken. %s", out.Worse[0].Say))
			break
		}
		if soon < len(plan.Steps) {
			out = c.finish(ctx, whole, entry, plan, before, out, went)
		}
		out.Left = append(went.left, out.Left...)
	case plan.Stays > 0 && !plan.Whole && went.started > plan.Stays:
		// The apps run, and only a link between them is missing. Every step can be done twice.
		out = Outcome{Result: history.Failed, Say: went.wrong + " The apps are running, and Croft left them as they are. To go on, do the same again."}
		if len(plan.Back) > 0 {
			out.Say += " To go back, run: croft undo"
		}
		out.Left = went.left
	case len(applies(plan.Back, went.started)) > 0:
		out = c.goBack(whole, plan, went.started, before, went.wrong)
	default:
		out = Outcome{Result: history.Failed, Say: went.wrong}
		if plan.Undoes != 0 && went.started > 0 && went.next < len(plan.Steps) {
			out.Say += " These commands are left to do:\n" + commands(plan.Steps[went.next:])
		}
	}
	if err := c.Log.End(whole, entry, out.Result, out.Say); err != nil {
		// The stack has changed, so this must not look like "nothing happened".
		out.Say += fmt.Sprintf(" Croft couldn't write that in its history: %v.", err)
	}
	return out, nil
}

// hasImages makes sure that every image the steps start from is on this
// machine. Someone can delete one, and then the plan would stop halfway.
func (c Changer) hasImages(ctx context.Context, plan Plan) error {
	seen := map[string]bool{}
	for _, step := range plan.Steps {
		if step.Do == engine.Pull {
			seen[step.Image] = true // It isn't there yet.
		}
		if step.Image == "" || seen[step.Image] {
			continue
		}
		seen[step.Image] = true
		if _, err := c.Docker(ctx, "image", "inspect", "--format", "{{.Id}}", step.Image); err != nil {
			return fmt.Errorf("the image %s isn't on this machine any more. %w", step.Image, err)
		}
	}
	return nil
}

// A progress is how far a plan got.
type progress struct {
	// started counts the steps that may have changed something, and next is the
	// first one that still has to be done.
	started, next int
	// wrong says what went wrong. It is empty if every step worked.
	wrong string
	// left lists the accounts that an app didn't take, and settings that a person chose.
	left []string
	shut shut
}

// miss takes in what a step leaves to the person, and tells them.
func (p *progress) miss(c Changer, at int, m missed) {
	if m.say != "" {
		p.left = append(p.left, m.say)
		c.Tell(m.say)
	}
	if !m.fine {
		c.reach(Point{Stage: Doing, Step: at, Say: m.todo, Missed: true})
	}
}

// unchanged is an error of a step that certainly changed nothing.
type unchanged struct{ error }

func (u unchanged) Unwrap() error { return u.error }

// run does the steps before the one at end.
func (c Changer) run(ctx, whole context.Context, entry int64, plan Plan, end int) progress {
	all := len(plan.Steps)
	p := progress{shut: shut{}}
	stop := func(started, next int, wrong string) progress {
		p.started, p.next, p.wrong = started, next, wrong
		return p
	}
	for i, step := range plan.Steps[:end] {
		if ctx.Err() != nil {
			return stop(i, i, fmt.Sprintf("You stopped Croft after %d of %d steps.", i, all))
		}
		c.Tell(step.Say())
		c.reach(Point{Stage: Doing, Step: i})
		left, err := c.attempt(whole, step, p.shut)
		if left != nil && plan.Whole && !left.fine {
			return stop(i+1, i, cmp.Or(left.say, "Croft couldn't do step "+strconv.Itoa(i+1)+"."))
		}
		if left != nil {
			p.miss(c, i, *left)
		} else if say, ok := stays(plan, step, err); ok {
			if say != "" {
				p.left = append(p.left, say)
				c.Tell(say)
			}
		} else if err != nil {
			wrong := fmt.Sprintf("Step %d of %d didn't work. %v.", i+1, all, err)
			if _, nothing := errors.AsType[unchanged](err); nothing {
				return stop(i, i, wrong)
			}
			return stop(i+1, i, wrong)
		}
		if err := c.Log.Did(whole, entry, i+1); err != nil {
			return stop(i+1, i+1, fmt.Sprintf("Croft did %d of %d steps, and then it couldn't write to its history: %v.", i+1, all, err))
		}
	}
	return stop(end, end, "")
}

// goBack takes the steps back, and says whether everything is as it was.
func (c Changer) goBack(ctx context.Context, plan Plan, started int, before engine.Report, why string) Outcome {
	c.Tell(why + " Croft puts things back.")
	back := applies(plan.Back, started)
	for i, step := range back {
		c.Tell(step.Say())
		c.reach(Point{Stage: GoingBack, Step: i, Say: step.Say()})
		if err := c.do(ctx, step); err != nil && !errors.Is(err, engine.ErrAlready) {
			return Outcome{Result: history.Failed, Say: fmt.Sprintf("%s Croft couldn't put everything back: %v. These commands are left to do:\n%s", why, err, commands(back[i:]))}
		}
	}
	out, err := c.settle(ctx, plan, before, false)
	out.Result = history.Undone
	switch {
	case err != nil:
		out.Say = fmt.Sprintf("%s Croft took its steps back, but couldn't check the stack afterwards: %v.", why, err)
	case len(out.Worse) > 0:
		out.Say = why + " Croft took its steps back, but something that worked before still doesn't."
	default:
		out.Say = why + " Croft put back how it was."
	}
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
	if step.Do == engine.Tune {
		return c.tune(ctx, step)
	}
	if step.Do == engine.ClaimApp {
		return c.claim(ctx, step)
	}
	if step.Do == engine.Seek {
		return c.seek(ctx, step)
	}
	switch step.Do {
	case engine.EditFile:
		return c.edit(ctx, step)
	case engine.MakeFolders:
		return makeFolders(*step.Folders)
	case engine.WriteFile:
		if step.File.From != "" {
			return c.fetch(ctx, step)
		}
		if step.File.Typed != "" {
			return writeTyped(*step.File, c.Typed[step.Container])
		}
		file := *step.File
		if file.Asks() {
			var missing bool
			if file.Text, missing = file.Fill(c.Typed); missing {
				return unchanged{fmt.Errorf("croft doesn't have what you typed for %s any more", step.Container)}
			}
		}
		return writeFile(file)
	case engine.Add, engine.Remove, engine.Move, engine.Hold, engine.Release, engine.SwitchOn:
		ctx, cancel := context.WithTimeout(ctx, c.Settle)
		defer cancel()
		return c.entry(ctx, step)
	}
	if step.Do == engine.ShareQuality {
		return c.share(ctx, step)
	}
	if step.Do == engine.Send {
		return c.send(ctx, step)
	}
	if step.Do == engine.TryFilm {
		return c.film(ctx, step)
	}
	if step.Do == engine.StopOld || step.Do == engine.StartOld {
		return c.old(ctx, step)
	}
	limit := 5 * time.Minute
	switch step.Do {
	case engine.Pull, engine.Measure, engine.Copy, engine.GiveOwner, engine.Empty, engine.Forget, engine.Wipe:
		limit = 2 * time.Hour // These depend on how much there is.
	case engine.MakeInMount:
		limit = 2 * time.Minute // It gives up by itself after one.
	}
	if err := exact(append([]engine.Folder{step.From, step.To}, step.Also...)...); err != nil {
		return err
	}
	switch step.Do {
	case engine.Copy:
		// Croft makes the folder for a copy itself, so that only its owner can look
		// inside. The app's own folder is there already, and Docker can reach it
		// even if Croft can't.
		if step.To.Path != "" {
			if err := os.MkdirAll(step.To.Path, 0o700); err != nil && !errors.Is(err, os.ErrPermission) {
				return err
			}
		}
	case engine.Empty, engine.Forget:
		if err := c.hasCopy(ctx, step); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if step.Do == engine.Pull {
		return c.pull(ctx, step)
	}
	said, err := c.Docker(ctx, step.Docker()...)
	switch {
	case err != nil:
		return err
	case step.Do == engine.Measure:
		return room(said, step.To.Path)
	case step.Do == engine.Forget && step.To.Path != "":
		// The folder itself is empty now, and so is the one around it. A folder
		// that stays does no harm.
		if os.Remove(step.To.Path) == nil {
			_ = os.Remove(filepath.Dir(step.To.Path))
		}
	}
	return nil
}

// pull downloads an image. If not everybody can have it, Docker gets the
// sign-in through a file, for as long as the download takes.
func (c Changer) pull(ctx context.Context, step engine.Step) (err error) {
	args, in := step.Docker(), step.SignIn
	var login signin.Login
	if in != nil && in.Way == engine.ByHand {
		login = in.Login(c.Typed)
		if login.Token == "" {
			return unchanged{fmt.Errorf("croft doesn't have your %s any more", in.Name)}
		}
		folder, remove, err := c.Own.Once(login)
		if err != nil {
			return unchanged{err}
		}
		defer func() {
			if left := remove(); left != nil {
				c.Tell("Croft couldn't delete the folder with your " + in.Name + ". Delete it yourself: " + folder)
			}
		}()
		args = append([]string{"--config", folder}, args...)
	}
	err = c.download(ctx, args)
	switch {
	case in == nil && engine.Refuses(err):
		return c.unsigned(ctx, step.Image, args, err)
	case in == nil:
		return err
	case err != nil:
		return unlocked(*in, login, err)
	case in.Keep:
		if err := c.Own.Keep(login); err != nil {
			c.Tell(fmt.Sprintf("Croft couldn't keep your %s: %v. The next update asks for it again.", in.Name, err))
		}
	}
	return nil
}

// download runs docker pull, and tries again if the registry is busy.
func (c Changer) download(ctx context.Context, args []string) error {
	_, err := c.Docker(ctx, args...)
	for try := range 5 {
		if !busy(err) {
			break
		}
		if try == 0 {
			c.Tell("The registry is busy. Croft tries again for about a minute.")
		}
		time.Sleep(c.Pause << try)
		_, err = c.Docker(ctx, args...)
	}
	return err
}

// unsigned downloads an image for everybody without a sign-in. Docker sends the
// one that it has for a registry, and if that is too old, the registry refuses
// what it would give to a stranger. was is what it said to that.
func (c Changer) unsigned(ctx context.Context, image string, args []string, was error) error {
	folder, remove, err := c.Own.Once(signin.Login{})
	if err != nil {
		return was
	}
	err = c.download(ctx, append([]string{"--config", folder}, args...))
	_ = remove() // There is no secret in it, and the next Sweep takes it away.
	if err != nil {
		return was
	}
	registry := signin.Registry(image)
	c.Tell(fmt.Sprintf("%s refused the sign-in that Docker has, so Croft downloaded this without it. If you don't need that sign-in, run: docker logout %s", registry, registry))
	return nil
}

// unlocked is the error for an image that not everybody can have. It never
// repeats the sign-in.
func unlocked(in engine.SignIn, login signin.Login, err error) error {
	said := login.Hide(err.Error())
	if engine.Refuses(err) {
		return unchanged{fmt.Errorf("%s. %s", in.Refused(), said)}
	}
	return errors.New(said)
}

// busy reports whether a registry refused a download for now. A registry that
// refuses more downloads without an account gives no time to come back.
func busy(err error) bool {
	return err != nil && strings.Contains(err.Error(), "toomanyrequests") && strings.Contains(err.Error(), "retry-after")
}

// settle looks at the stack until all is well or the time is up. Apps need a
// moment to start. The error says why Croft couldn't look. The outcome then
// still lists what the last look found. soon is true before a wait.
func (c Changer) settle(ctx context.Context, plan Plan, before engine.Report, soon bool) (Outcome, error) {
	c.Tell("Check that everything works.")
	c.reach(Point{Stage: Checking, Soon: soon})
	deadline := time.Now().Add(c.Settle)
	var down, since time.Time
	var last Outcome
	for {
		after, err := c.Look(ctx, false)
		if err != nil && ctx.Err() == nil && time.Now().Before(deadline) {
			time.Sleep(c.Pause) // A container can disappear while Croft looks, because Compose is replacing it.
			continue
		}
		if err != nil {
			last.Result, last.Say = history.NotFixed, fmt.Sprintf("Croft did every step, but couldn't check the stack afterwards: %v.", err)
			return last, err
		}
		out, sure := compare(plan, before, after)
		now := time.Now()
		if since.IsZero() || !sameProblems(last.Next, out.Next) {
			since = now
		}
		last = out
		// Some things are left to the user, so they stay a problem. That goes for a
		// new stack, and for what was wrong with an app before an undo.
		steady := (plan.New || plan.Undoes != 0) && sure && len(out.Worse) == 0 && now.Sub(since) >= c.Down
		app := cmp.Or(plan.App, plan.Restarts)
		if !slices.ContainsFunc(after.Problems(), func(r engine.Result) bool { return app != "" && r.ID == app+"/running" }) {
			down = time.Time{}
		} else if down.IsZero() {
			down = now
		}
		done := sure && out.Result == history.Worked && len(out.Worse) == 0 && len(out.Next) == 0
		if done && plan.Reads {
			// Reading a film can cost money, so Croft does it once, when all else works.
			if read, err := c.Look(ctx, true); err == nil {
				after = read
				out, _ = compare(plan, before, after)
			}
		}
		if done || steady || now.After(deadline) || !down.IsZero() && now.Sub(down) >= c.Down {
			out.Unsure = append(out.Unsure, notRepeated(before, after)...)
			return out, nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(c.Pause):
		}
	}
}

func sameProblems(a, b []engine.Result) bool {
	return slices.EqualFunc(a, b, func(x, y engine.Result) bool { return x.ID == y.ID })
}

// notRepeated lists the films that played before the change and that Croft
// didn't read again.
func notRepeated(before, after engine.Report) []engine.Result {
	played := map[string]bool{}
	for _, r := range before.Results {
		played[r.ID] = r.Status == pack.OK
	}
	var list []engine.Result
	for _, r := range after.Results {
		if r.NeedsYes && played[r.ID] {
			list = append(list, r)
		}
	}
	return list
}

// compare says what changed. It isn't sure while an app is still starting. One
// that loads its library can need an hour, so Croft doesn't wait for that.
func compare(plan Plan, before, after engine.Report) (out Outcome, sure bool) {
	was := map[string]pack.Status{}
	for _, r := range before.Results {
		was[r.ID] = r.Status
	}
	out = Outcome{Result: history.Worked, Say: "Fixed."}
	switch {
	case plan.New && slices.ContainsFunc(after.Problems(), func(r engine.Result) bool { return strings.HasSuffix(r.ID, "/running") }):
		out.Say = "Croft did every step, but not every app is running."
	case plan.New:
		out.Say = plan.Done
	case plan.Undoes != 0 && plan.Done != "":
		out.Say = plan.Done
	case plan.Undoes != 0 && plan.App == "":
		out.Say = "Undone. The setting is as it was."
	case plan.Undoes != 0:
		out.Say = "Undone. " + plan.App + " is as it was before the update."
	case plan.App != "":
		out.Say = "Updated."
	case plan.Restarts != "":
		out.Say = "Restarted."
	case plan.Done != "":
		out.Say = plan.Done
	}
	sure = true
	for _, r := range after.Results {
		if r.Status == pack.Unknown && !r.NeedsYes && was[r.ID] != pack.Unknown {
			switch {
			case r.Loading && was[r.ID] == pack.OK:
				out.Unsure = append(out.Unsure, r)
			case r.Loading:
				out.Untold = append(out.Untold, r)
			case was[r.ID] == pack.OK:
				out.Unsure, sure = append(out.Unsure, r), false
			case plan.New: // Croft can't look inside some new apps before a person has used them.
				out.Untold = append(out.Untold, r)
			default:
				sure = false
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
		busy := i >= 0 && slices.ContainsFunc(after.Results, func(r engine.Result) bool { return r.Loading && r.ID == after.Results[i].BlockedBy })
		switch {
		case busy:
			out.Result, out.Say = history.NotFixed, "Croft did every step, but the app is still loading. Look again later to see whether that fixed it."
		case i >= 0 && after.Results[i].Status == pack.Unknown:
			out.Result, out.Say = history.NotFixed, "Croft did every step, but can't tell whether that fixed it."
		case still, again >= 0:
			out.Result, out.Say = history.NotFixed, "Croft did every step, but it didn't fix the problem."
		}
	}
	for _, r := range after.Problems() {
		switch {
		case r.ID == plan.Problem, r.ID == plan.Returns:
		case plan.Moves != "" && plan.Undoes == 0 && decides(r.Topic):
			out.Worse = append(out.Worse, r) // It worked in the old container, or Croft wouldn't have moved it.
		case plan.Undoes != 0 && was[r.ID] == pack.Broken && slices.Contains(plan.Affects, r.Container):
			out.Next = append(out.Next, r) // A broken app is why people undo, so say if it still is.
		// A new problem in an app that was updated comes from the update.
		case was[r.ID] == pack.OK, was[r.ID] != pack.Broken && slices.Contains(plan.Affects, r.Container):
			out.Worse = append(out.Worse, r)
		case was[r.ID] != pack.Broken:
			out.Next = append(out.Next, r)
		}
	}
	if plan.Restarts != "" && len(out.Worse) > 0 {
		out.Result, out.Say = history.NotFixed, "Croft restarted it, but something that worked before doesn't now."
	}
	if plan.Undoes != 0 && plan.App != "" && len(out.Next)+len(out.Worse) > 0 {
		out.Say = "Croft put back " + plan.App + " as it was before the update, but not everything works."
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

// exact makes sure that folders are still where the plan says. The app is stopped
// by the time that Croft copies or empties one, so it can't change them after this.
func exact(folders ...engine.Folder) error {
	for _, f := range folders {
		if !f.Exact {
			continue
		}
		real, err := filepath.EvalSymlinks(f.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue // Docker says so too.
		}
		if err != nil {
			return unchanged{fmt.Errorf("croft can't look at %s, so it leaves it alone: %w", f.Path, err)}
		}
		if real != filepath.Clean(f.Path) {
			return unchanged{fmt.Errorf("a part of %s is a link now, so croft leaves it alone", f.Path)}
		}
	}
	return nil
}

// hasCopy makes sure there is something to put back before a folder is emptied.
func (c Changer) hasCopy(ctx context.Context, empty engine.Step) error {
	err := hasCopy(empty)
	if !errors.Is(err, os.ErrPermission) {
		return err
	}
	// The copy has the same owner as the original, so Croft can't always look inside. Docker can.
	said, err := c.Docker(ctx, empty.Peek()...)
	if err != nil {
		return err
	}
	if strings.TrimSpace(said) == "" {
		return fmt.Errorf("there is no copy in %s", empty.From.Path)
	}
	return nil
}

func hasCopy(empty engine.Step) error {
	if empty.From.Path == "" {
		return errors.New("croft doesn't know where the copy is")
	}
	folder, err := os.Open(empty.From.Path)
	if err == nil {
		_, err = folder.Readdirnames(1) // An empty folder gives io.EOF.
		_ = folder.Close()
	}
	if errors.Is(err, os.ErrPermission) {
		return err
	}
	if err != nil {
		return fmt.Errorf("there is no copy in %s", empty.From.Path)
	}
	return nil
}

// room compares what du said with the free space for a copy.
func room(said, to string) error {
	const spare = 512 << 20 // The history and the apps need to write something too.
	if strings.TrimSpace(said) == "" {
		return errors.New("croft couldn't measure the folder")
	}
	kilobytes := int64(0)
	for line := range strings.Lines(said) { // There is one for each folder.
		size, _, _ := strings.Cut(strings.Join(strings.Fields(line), " "), " ")
		one, err := strconv.ParseInt(size, 10, 64)
		if err != nil {
			return errors.New("croft couldn't measure the folder")
		}
		kilobytes += one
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
				return "", fmt.Errorf("docker said %q", docker.Tail(text))
			}
			return "", fmt.Errorf("docker stopped without a reason: %w", err)
		}
		return out.String(), nil
	}
}
