// Package desk stands between the page and a change. It keeps the plans that a
// person is reading, checks the password, and carries out the one plan that the
// password approved.
package desk

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

const (
	// lasts is how long a person can take to read a plan.
	lasts = 10 * time.Minute
	// tries is how many wrong passwords in a row are fine. After that, each
	// one costs a wait.
	tries = 5
	wait  = 30 * time.Second
)

// check is the last line of every plan.
const check = "Check that everything works"

// Work is a plan, and how to make it again from how things are now.
type Work struct {
	Plan  change.Plan
	Again func(context.Context) (change.Plan, error)
	// Title and Why are for the person.
	Title, Why string
	// CanRead means that reading part of a film would tell more.
	CanRead bool
	// CanFinish and Finishes are as in api.Plan, and Parts has the Part of each step.
	CanFinish, Finishes bool
	Parts               []string
	// Stops names containers that stop for a while, next to the ones in the plan.
	Stops []string
	// Typed holds the files that the person handed over, by container. Review and
	// Finish are for a new stack.
	Typed  map[string]string
	Review *api.Review
	Finish []string
}

// A Desk implements api.Desk.
type Desk struct {
	// Make makes the plan that a person asks for.
	Make func(context.Context, api.Ask) (Work, error)
	// List finds out which apps have a newer image.
	List func(context.Context) ([]api.Update, error)
	// Offer lists what a new stack can be made of.
	Offer func(context.Context) (api.Choices, error)
	// Stacks lists the stacks on this machine, and Use picks the one to look after.
	Stacks func(context.Context) (api.Scope, error)
	Use    func(ctx context.Context, name string) error
	// Apply carries out a plan, and tells how far it is.
	Apply func(ctx context.Context, id string, work Work, yes *approval.Approval, reach func(change.Point)) (change.Outcome, error)
	// Keep tries a key on the app in a container, and saves it if the app takes it.
	Keep func(ctx context.Context, container, key string) error
	// Password is the file that holds the password.
	Password string
	// Life ends when Croft stops. A plan that runs then finishes its step and
	// puts things back.
	Life context.Context //nolint:containedctx // A plan outlives the request that starts it.
	Now  func() time.Time

	mu    sync.Mutex
	plans map[string]shown
	job   *api.Job
	wrong int
	later time.Time
	work  sync.WaitGroup
	// keeping stops two keys from being saved over each other.
	keeping sync.Mutex
}

type shown struct {
	work Work
	view api.Plan
}

// Plan makes a plan and remembers it for a while.
func (d *Desk) Plan(ctx context.Context, ask api.Ask) (api.Plan, error) {
	work, err := d.Make(ctx, ask)
	if err != nil {
		return api.Plan{}, refusal(err)
	}
	p := work.Plan
	if p.ID == "" {
		return api.Plan{}, api.Refusal("There is nothing for Croft to do here any more. Check again.")
	}
	view := api.Plan{
		ID: p.ID, Kind: ask.Kind, Of: ask.Of, Title: work.Title, Why: work.Why, Steps: lines(p, work.Parts), Stops: slices.Concat(p.Affects, work.Stops), Undo: p.Undo,
		Back: []string{}, CanRead: work.CanRead, Reads: p.Reads, CanFinish: work.CanFinish, Finishes: work.Finishes, Expires: d.Now().Add(lasts), Review: work.Review,
	}
	for _, step := range p.Back {
		view.Back = append(view.Back, step.Command())
	}
	if view.Stops == nil {
		view.Stops = []string{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.plans == nil {
		d.plans = map[string]shown{}
	}
	for id, old := range d.plans {
		if d.Now().After(old.view.Expires) {
			delete(d.plans, id)
		}
	}
	d.plans[p.ID] = shown{work, view}
	return view, nil
}

// lines describes the steps of a plan, and the check at the end.
func lines(p change.Plan, parts []string) []api.Step {
	var list []api.Step
	for i, s := range p.Steps {
		line := api.Step{Say: strings.TrimSuffix(s.Say(), "."), Command: s.Command(), Effect: effect(p, s), State: api.Todo}
		if len(parts) > 0 {
			line.Part = parts[i]
		}
		list = append(list, line)
	}
	return append(list, api.Step{Say: check, Effect: "Changes nothing", State: api.Todo})
}

// effect is the short warning beside a step.
func effect(p change.Plan, s engine.Step) string {
	switch s.Do {
	case engine.Pull, engine.Measure:
		return "Changes nothing"
	case engine.Unmount, engine.Empty, engine.Forget:
		return "Can't be undone"
	case engine.WriteFile:
		if s.File.Over {
			return "Can't be undone"
		}
		return ""
	case engine.ComposeStop, engine.ComposeUp, engine.Restart:
		return "Stops for a while"
	case engine.Set, engine.EditFile, engine.Tune:
		if len(p.Back) == 0 && p.Undoes == 0 {
			return "Can't be undone"
		}
		return "Can be undone"
	default:
		return ""
	}
}

// Updates lists the apps.
func (d *Desk) Updates(ctx context.Context) ([]api.Update, error) {
	list, err := d.List(ctx)
	return list, refusal(err)
}

// Choices lists what a new stack can be made of.
func (d *Desk) Choices(ctx context.Context) (api.Choices, error) {
	found, err := d.Offer(ctx)
	return found, refusal(err)
}

// Scope says which stack Croft looks after, and which others there are.
func (d *Desk) Scope(ctx context.Context) (api.Scope, error) {
	found, err := d.Stacks(ctx)
	return found, refusal(err)
}

// Choose picks the stack that Croft looks after.
func (d *Desk) Choose(ctx context.Context, name string) error {
	return refusal(d.Use(ctx, name))
}

// Job returns a copy, because the plan goes on.
func (d *Desk) Job() *api.Job {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.job == nil {
		return nil
	}
	job := *d.job
	job.Steps = slices.Clone(job.Steps)
	return &job
}

// Approve starts a plan. It returns as soon as the password is right.
func (d *Desk) Approve(id, password string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	plan, ok := d.plans[id]
	switch now := d.Now(); {
	case d.job != nil && d.job.Running:
		return api.Refusal("Croft is busy with another plan. Wait until it's done.")
	case d.Life.Err() != nil:
		return api.Refusal("Croft is stopping.")
	case !ok || now.After(plan.view.Expires):
		return api.Refusal("This plan is too old. Croft has to look again and make a new one.")
	case now.Before(d.later):
		return tooOften
	}
	yes, err := approval.Give(d.Password, password, id)
	if errors.Is(err, approval.ErrWrong) {
		return d.guessed()
	}
	if errors.Is(err, approval.ErrNoPassword) {
		return api.Refusal("There is no Croft password yet. Set one in Settings, then approve this again.")
	}
	if err != nil {
		return err
	}
	d.wrong = 0
	delete(d.plans, id) // An approval works once, and so does what it is for.
	d.job = &api.Job{
		Plan: id, Kind: plan.view.Kind, Of: plan.view.Of, Title: plan.view.Title, Started: d.Now(), Running: true,
		Steps: slices.Clone(plan.view.Steps), More: []string{}, Finish: []string{},
	}
	d.work.Go(func() {
		out, err := d.Apply(d.Life, id, plan.work, yes, d.reach)
		d.end(out, err, plan)
	})
	return nil
}

const tooOften api.Refusal = "That was wrong too often. Wait half a minute, then try again."

// guessed counts a wrong password.
func (d *Desk) guessed() error {
	if d.wrong++; d.wrong >= tries {
		d.later = d.Now().Add(wait)
	}
	return api.ErrWrongPassword
}

// SetPassword sets the first password, or replaces the current one. A wrong
// current one counts like a wrong one at a plan, or this would be the easy way
// to guess it.
func (d *Desk) SetPassword(current, next string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch {
	case len(next) < approval.Shortest:
		return api.Refusal(fmt.Sprintf("A password needs at least %d characters.", approval.Shortest))
	case d.Now().Before(d.later):
		return tooOften
	}
	err := approval.Set(d.Password, current, next)
	if errors.Is(err, approval.ErrWrong) {
		return d.guessed()
	}
	if err == nil {
		d.wrong = 0
	}
	return err
}

// longestKey is more than any app's key needs.
const longestKey = 1024

// SaveKey keeps a key for the app in a container, if the app takes it.
func (d *Desk) SaveKey(ctx context.Context, container, key string) error {
	key = strings.TrimSpace(key)
	switch odd := func(r rune) bool { return r <= ' ' || r > '~' }; {
	case key == "":
		return api.Refusal("Paste the key first.")
	case len(key) > longestKey || strings.ContainsFunc(key, odd):
		return api.Refusal("That doesn't look like a key. Copy it again.")
	}
	d.keeping.Lock()
	defer d.keeping.Unlock()
	return refusal(d.Keep(ctx, container, key))
}

// Wait returns when no plan is running.
func (d *Desk) Wait() { d.work.Wait() }

// reach moves the job on.
func (d *Desk) reach(p change.Point) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.job.Steps = move(d.job.Steps, p)
}

// move returns the steps at a new point. The step that was running is done,
// unless Croft starts to go back. Then that step is where it went wrong, and
// what came after it will never happen.
func move(steps []api.Step, p change.Point) []api.Step {
	at := slices.IndexFunc(steps, func(s api.Step) bool { return s.State == api.Now })
	back := slices.ContainsFunc(steps, func(s api.Step) bool { return s.State == api.Failed })
	switch {
	case p.Stage == change.GoingBack && !back:
		if at < 0 {
			at = len(steps) - 1
		}
		steps[at].State = api.Failed
		steps = steps[:at+1]
	case at >= 0 && back:
		steps[at].State = api.PutBack
	case at >= 0:
		steps[at].State = api.Done
	}
	switch {
	case p.Stage == change.GoingBack:
		return append(steps, api.Step{Say: strings.TrimSuffix(p.Say, "."), State: api.Now})
	case p.Stage == change.Checking && back:
		return append(steps, api.Step{Say: "Check again", State: api.Now})
	case p.Stage == change.Checking:
		steps[len(steps)-1].State = api.Now
	default:
		steps[p.Step].State = api.Now
	}
	return steps
}

func (d *Desk) end(out change.Outcome, err error, was shown) {
	d.mu.Lock()
	defer d.mu.Unlock()
	job := d.job
	job.Running = false
	last := api.Done
	switch {
	case err != nil:
		job.Say = "Croft didn't change anything. " + sentence(err.Error())
		for i := range job.Steps {
			job.Steps[i].State = api.Todo
		}
		return
	case out.Result == history.Worked:
		job.Worked = true
		job.Finish = append(job.Finish, was.work.Finish...)
		job.CanUndo = job.Kind != api.KindUndo && len(was.work.Plan.Back) > 0
	case out.Result == history.NotFixed, out.Result == history.Failed:
		last = api.Failed
	}
	for i := range job.Steps {
		if job.Steps[i].State == api.Now {
			job.Steps[i].State = last
		}
	}
	job.Say = out.Say
	job.More = append(job.More, out.Left...)
	add := func(text string, results []engine.Result) {
		for _, r := range results {
			job.More = append(job.More, text+" "+r.Say)
		}
	}
	add("This worked before and doesn't now.", out.Worse)
	add("This worked before, and Croft can't tell whether it still does.", out.Unsure)
	add("Croft can't tell whether this works yet.", out.Untold)
	add("There is another problem.", out.Next)
}

// refusal turns a reason that the engine gives into one for the page.
func refusal(err error) error {
	var no engine.Refusal
	if errors.As(err, &no) {
		return api.Refusal(sentence(string(no)))
	}
	return err
}

func sentence(text string) string {
	if text == "" {
		return text
	}
	return fmt.Sprintf("%s%s.", strings.ToUpper(text[:1]), strings.TrimSuffix(text[1:], "."))
}
