// Package desk stands between the page and a change. It keeps the plans that a
// person is reading, checks the password, and carries out the one plan that the
// password approved.
package desk

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// lasts is how long a person can take to read a plan.
const lasts = 10 * time.Minute

// check is the last line of every plan. A plan that waits for a new app also has
// checkApps, before the wait.
const (
	check     = "Check that everything works"
	checkApps = "Check that the apps run"
)

// checkFor returns it for a plan. After going back, the apps are in one
// container again, and Croft can't check those.
func checkFor(p change.Plan) string {
	if p.Moves != "" && p.Undoes != 0 {
		return "Check that the old one runs"
	}
	return check
}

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
	// GoOn is the command that finishes a setup which left something to do.
	GoOn string
	// Forget drops what the person typed from wherever else it is.
	Forget func()
	// Wants are what the person types to approve the plan, and Answers checks that
	// and returns it as Typed.
	Wants   []api.Want
	Answers func(map[string]string) (map[string]string, error)
}

// Drop forgets what the person typed. The plan doesn't need it any more.
func (w Work) Drop() {
	clear(w.Typed)
	if w.Forget != nil {
		w.Forget()
	}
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
	// Password is the file that holds the password. Guesses counts the wrong
	// ones, together with whatever else asks for it.
	Password string
	Guesses  approval.Guesses
	// Life ends when Croft stops. A plan that runs then finishes its step and
	// puts things back.
	Life context.Context //nolint:containedctx // A plan outlives the request that starts it.
	Now  func() time.Time

	once   sync.Once
	secret string

	mu sync.Mutex
	// plans has them by the ID on the page.
	plans map[string]shown
	job   *api.Job
	// doing is the plan of the job. stop ends its wait for a new app, and over is
	// closed after its end.
	doing shown
	stop  context.CancelCauseFunc
	over  chan struct{}
	// todo is what the person does about the steps of the job that didn't work.
	todo []string
	work sync.WaitGroup
	// granted is the last plan that ends with a sign-in, and the person's yes to it.
	granted grant
	// keeping stops two keys from being saved over each other.
	keeping sync.Mutex
}

type grant struct {
	plan change.Plan
	yes  *approval.Approval
	// left is what the setup leaves for the person to do. They hear it at the very end.
	left []string
}

// rest passes a yes on to a plan of KindOwner, if the person approved all of it before.
func (d *Desk) rest(kind string, part change.Plan) *approval.Approval {
	if kind != api.KindOwner {
		return nil
	}
	yes, _ := change.Rest(d.granted.plan, part, d.granted.yes)
	return yes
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
		ID: d.handle(work), Kind: ask.Kind, Of: ask.Of, Title: work.Title, Why: work.Why, Steps: lines(p, work.Parts), Stops: slices.Concat(p.Affects, work.Stops), Undo: p.Undo,
		Back: []string{}, CanRead: work.CanRead, Reads: p.Reads, CanFinish: work.CanFinish, Finishes: work.Finishes, Expires: d.Now().Add(lasts), Review: work.Review, Wants: work.Wants,
	}
	for _, step := range p.Back {
		view.Back = append(view.Back, step.Command())
	}
	if view.Stops == nil {
		view.Stops = []string{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	view.Granted = d.rest(ask.Kind, p) != nil
	if d.plans == nil {
		d.plans = map[string]shown{}
	}
	for id, old := range d.plans {
		if d.Now().After(old.view.Expires) {
			delete(d.plans, id)
		}
	}
	d.plans[view.ID] = shown{work, view}
	return view, nil
}

// handle is the ID that a plan has on the page. The ID of the plan itself leaves
// out what a person typed. So with only that one, a program on this machine could
// ask for the same plan with a file of its own, and that would take the place of
// the one that the owner approves.
func (d *Desk) handle(work Work) string {
	if len(work.Typed) == 0 {
		return work.Plan.ID
	}
	d.once.Do(func() { d.secret = rand.Text() }) // Without it, somebody could try passwords against an ID.
	typed, _ := json.Marshal(work.Typed)         // Plain texts never fail.
	sum := hmac.New(sha256.New, []byte(d.secret))
	_, _ = sum.Write(typed)
	return work.Plan.ID + hex.EncodeToString(sum.Sum(nil)[:6])
}

// lines describes the steps of a plan, and the checks.
func lines(p change.Plan, parts []string) []api.Step {
	var list []api.Step
	for i, s := range p.Steps {
		if i > 0 && i == p.Late() {
			list = append(list, api.Step{Say: checkApps, Effect: "Changes nothing", State: api.Todo})
		}
		line := api.Step{Say: strings.TrimSuffix(s.Say(), "."), Command: s.Command(), Effect: effect(p, s), State: api.Todo, Waits: s.Do == engine.WaitFor}
		if len(parts) > 0 {
			line.Part = parts[i]
		}
		list = append(list, line)
	}
	return append(list, api.Step{Say: checkFor(p), Effect: "Changes nothing", State: api.Todo})
}

// lineOf finds the line of a point among the lines of a plan.
func lineOf(p change.Plan, at change.Point) int {
	late := p.Late()
	between := 0 // The check before a wait is a line, and no step.
	if late > 0 && late < len(p.Steps) {
		between = 1
	}
	switch {
	case at.Stage == change.Checking && at.Soon:
		return late
	case at.Stage == change.Checking:
		return len(p.Steps) + between
	case at.Step >= late:
		return at.Step + between
	default:
		return at.Step
	}
}

// effect is the short warning beside a step.
func effect(p change.Plan, s engine.Step) string {
	switch s.Do {
	case engine.Pull, engine.Measure, engine.WaitFor, engine.TryFilm:
		return "Changes nothing"
	case engine.Unmount, engine.Empty, engine.Forget, engine.Seek, engine.Wipe, engine.ClaimApp:
		return "Can't be undone"
	case engine.WriteFile:
		if s.File.Over {
			return "Can't be undone"
		}
		return ""
	case engine.ShareQuality:
		if slices.ContainsFunc(p.Back, func(back engine.Return) bool { return back.Do == engine.ComposeDown }) {
			return "" // All of the apps go away again.
		}
		return "Can't be undone"
	case engine.ComposeStop, engine.ComposeUp, engine.Restart, engine.StopOld:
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
func (d *Desk) Approve(ctx context.Context, id, password string, typed map[string]string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	plan, ok := d.plans[id]
	switch {
	case d.busy():
		return errBusy
	case d.Life.Err() != nil:
		return api.Refusal("Croft is stopping.")
	case !ok || d.Now().After(plan.view.Expires):
		return api.Refusal("This plan is too old. Croft has to look again and make a new one.")
	}
	if plan.work.Answers != nil {
		answers, err := plan.work.Answers(typed)
		if err != nil {
			return refusal(err)
		}
		plan.work.Typed = answers // Only this copy has them, and it goes when the plan ends.
	}
	yes, granted := d.rest(plan.view.Kind, plan.work.Plan), true
	var err error
	if password != "" || yes == nil {
		granted = false
		err = d.Guesses.Try(ctx, d.Now(), func() (err error) {
			yes, err = approval.Give(d.Password, password, plan.work.Plan.ID)
			return err
		})
	}
	if errors.Is(err, approval.ErrNoPassword) {
		return api.Refusal("There is no Croft password yet. Set one in Settings, then approve this again.")
	}
	if err != nil {
		return api.AboutPassword(err)
	}
	left := d.endWait()
	if d.busy() {
		return errBusy // Someone else approved a plan at the same moment.
	}
	delete(d.plans, id) // An approval works once, and so does what it is for.
	if !granted && slices.ContainsFunc(plan.work.Plan.Steps, func(s engine.Step) bool { return s.Claim != nil }) {
		d.granted = grant{plan: plan.work.Plan, yes: yes}
	}
	if granted {
		plan.work.Finish = d.granted.left
	}
	d.job = &api.Job{
		Plan: id, Kind: plan.view.Kind, Of: plan.view.Of, Title: plan.view.Title, Started: d.Now(), Running: true,
		Steps: slices.Clone(plan.view.Steps), More: []string{}, Finish: []string{},
	}
	if left != "" && !plan.work.Plan.New { // Another setup does the rest too, and an undo takes the stack away.
		d.job.More = append(d.job.More, "The setup isn't finished. "+left)
	}
	ctx, stop := context.WithCancelCause(d.Life)
	over := make(chan struct{})
	d.doing, d.stop, d.over, d.todo = plan, stop, over, nil
	d.work.Go(func() {
		defer close(over)
		defer stop(nil)
		out, err := d.Apply(ctx, plan.work.Plan.ID, plan.work, yes, d.reach)
		plan.work.Drop()
		d.end(out, err, plan)
	})
	return nil
}

const errBusy api.Refusal = "Croft is busy with another plan. Wait until it's done."

// busy reports whether a plan runs that another one can't interrupt.
func (d *Desk) busy() bool { return d.job != nil && d.job.Running && !d.job.Waiting }

// endWait ends the wait for a new app, if there is one. It returns how a person
// goes on with that setup later. It lets go of the desk until that plan is over.
func (d *Desk) endWait() (left string) {
	if d.job == nil || !d.job.Waiting {
		return ""
	}
	waited, work, over := d.job, d.doing.work, d.over
	d.stop(change.ErrAnother)
	d.mu.Unlock()
	<-over
	d.mu.Lock()
	if !waited.Unfinished {
		return "" // It was just done.
	}
	return goOn(work)
}

// Rest says what is left of a setup that isn't finished, and how to let Croft do it.
func Rest(work Work, out change.Outcome) []string {
	if len(out.Rest) > 0 && out.Rest[0].Claim != nil {
		return engine.Instructions(out.Rest) // The command can't sign in for a person.
	}
	return append([]string{goOn(work)}, engine.Instructions(out.Rest)...)
}

func goOn(work Work) string { return "To let Croft do the rest, run: " + work.GoOn }

// SetPassword sets the first password, or replaces the current one. A wrong
// current one counts like a wrong one at a plan, or this would be the easy way
// to guess it.
func (d *Desk) SetPassword(ctx context.Context, current, next string) error {
	if len(next) < approval.Shortest {
		return api.Refusal(fmt.Sprintf("A password needs at least %d characters.", approval.Shortest))
	}
	if err := d.Guesses.Try(ctx, d.Now(), func() error { return approval.Set(d.Password, current, next) }); err != nil {
		return api.AboutPassword(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.granted = grant{} // That yes came with the old password.
	return nil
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
	p.Step = lineOf(d.doing.work.Plan, p)
	d.job.Steps = move(d.job.Steps, p)
	if p.Missed && p.Say != "" {
		d.todo = append(d.todo, p.Say)
	}
	if d.job.Waiting = p.Stage == change.Waiting; !d.job.Waiting {
		return
	}
	d.job.Finish = append(slices.Clone(d.todo), d.doing.work.Finish...) // The person needn't wait with that.
	for id, plan := range d.plans {
		if plan.view.Kind == api.KindSetup || plan.view.Kind == api.KindOpen {
			delete(d.plans, id) // These have what the person typed.
		}
	}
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
	case p.Missed && at >= 0: // The person can still do it, so it isn't done.
		steps[at].State = api.Todo
		return steps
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
	default:
		steps[p.Step].State = api.Now
	}
	return steps
}

// ownWayBack are the kinds of plan with a page that has its own way back.
var ownWayBack = []string{api.KindUndo, api.KindMove, api.KindMoveBack, api.KindTry, api.KindTryMain, api.KindTryBack, api.KindTryStop}

func (d *Desk) end(out change.Outcome, err error, was shown) {
	d.mu.Lock()
	defer d.mu.Unlock()
	job := d.job
	job.Running, job.Waiting, job.Finish = false, false, []string{}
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
		job.Finish = append(append(job.Finish, d.todo...), was.work.Finish...)
		job.CanUndo = len(was.work.Plan.Back) > 0 && !slices.Contains(ownWayBack, job.Kind)
	case out.Result == history.Unfinished:
		if job.Unfinished = true; d.granted.plan.ID == was.work.Plan.ID {
			d.granted.left = append(slices.Clone(d.todo), was.work.Finish...)
		}
		job.Finish = append(append(Rest(was.work, out), d.todo...), was.work.Finish...)
		job.CanUndo = len(was.work.Plan.Back) > 0 && !slices.Contains(ownWayBack, job.Kind)
		if last = api.Todo; out.Broke {
			last = api.Failed
		}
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
