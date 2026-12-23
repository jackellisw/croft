// Package change carries out what a person approved. It is the only part of
// Croft that can change a stack. See docs/decisions/0007-one-place-for-changes.md.
package change

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// A Plan is everything Croft would do, and how to go back.
type Plan struct {
	// ID comes from the rest of the plan, so a different plan has a different one.
	ID string `json:"id"`
	// Problem is the ID of the result that this plan fixes. An update has none.
	Problem string `json:"problem,omitempty"`
	// Title says what is wrong or what this is, and Say what to do about it.
	Title string        `json:"title"`
	Say   string        `json:"say,omitempty"`
	Steps []engine.Step `json:"steps"`
	// Undo says what it takes to go back.
	Undo string `json:"undo"`
	// Back holds the steps to go back. Croft takes them by itself if a step
	// fails, or if something that worked is broken afterwards.
	Back []engine.Return `json:"back,omitempty"`
	// Reads means that Croft reads part of a film before and after.
	Reads bool `json:"reads,omitempty"`
	// App and Newest say which container gets which image. Only an update has them.
	App    string `json:"app,omitempty"`
	Newest string `json:"newest,omitempty"`
	// Restarts names the container that this plan restarts, if that is all it does.
	Restarts string `json:"restarts,omitempty"`
	// Affects names the containers that stop for a while.
	Affects []string `json:"affects,omitempty"`
	// Undoes is the change in the history that this one takes back.
	Undoes int64 `json:"undoes,omitempty"`
	// Returns is the ID of the problem that comes back with it.
	Returns string `json:"returns,omitempty"`
	// New means that this plan builds a stack from croft.yaml, changes one, or
	// takes that back.
	New bool `json:"new,omitempty"`
	// Done says what is true after the plan, and Undone what is after an undo. An
	// update and a fix have neither.
	Done   string `json:"done,omitempty"`
	Undone string `json:"undone,omitempty"`
	// Provider and Allowed say how many connections the person's plan allows.
	Provider string `json:"provider,omitempty"`
	Allowed  int    `json:"allowed,omitempty"`
	// Ports says where each app of a new stack answers on this machine.
	Ports []string `json:"ports,omitempty"`
	// Costs is what the user loses by taking this plan back, if anything.
	Costs string `json:"costs,omitempty"`
	// Stays is the step after which a failure leaves everything as it is,
	// because the same plan can go on from there.
	Stays int `json:"stays,omitempty"`
	// Moves names the container that apps move out of, or that a plan with Undoes
	// starts again.
	Moves string `json:"moves,omitempty"`
	// Whole means that Croft takes everything back if a step doesn't work, even
	// one that the other apps work without.
	Whole bool `json:"whole,omitempty"`
}

// sign gives the plan its ID.
func sign(p Plan) Plan {
	p.ID = ""
	data, err := json.Marshal(p)
	if err != nil {
		return Plan{} // Nothing in a plan can cause this. A plan with no ID can't be approved.
	}
	sum := sha256.Sum256(data)
	p.ID = hex.EncodeToString(sum[:6])
	return p
}

// For makes the plan that fixes a problem. It returns false if only the user can fix it.
func For(problem engine.Result) (Plan, bool) {
	if problem.Fix == nil || len(problem.Fix.Steps) == 0 {
		return Plan{}, false
	}
	p := Plan{
		Problem: problem.ID, Title: problem.Say, Say: problem.Fix.Say, Steps: problem.Fix.Steps,
		Undo: "There is nothing to undo. This changes no files and no settings.",
	}
	if slices.ContainsFunc(p.Steps, func(s engine.Step) bool { return s.Do == engine.Set || s.Do == engine.EditFile }) {
		p.Undo = "Croft can't undo this, because it doesn't keep the old key. That key doesn't work anyway."
		if back, ok := engine.Undo(p.Steps); ok {
			p.Back, p.Undo = back, "To go back, run: croft undo"
		}
	}
	for _, s := range p.Steps {
		if s.Do == engine.ComposeUp {
			p.Affects = append(p.Affects, s.Container)
		}
	}
	return sign(p), true
}

// Reading returns the same plan, with a test at the end that reads part of a
// film. That can cost money, so it is part of what the person approves.
func (p Plan) Reading() Plan {
	p.Reads = true
	return sign(p)
}

// Plans returns a plan for each problem that Croft can fix.
func Plans(r engine.Report) []Plan {
	var plans []Plan
	for _, problem := range r.Problems() {
		if p, ok := For(problem); ok {
			plans = append(plans, p)
		}
	}
	return plans
}

// Update makes the plan for an update.
func Update(u engine.Update, reads bool) Plan {
	undo := []string{
		"If something that works now is broken afterwards, Croft puts back the old image and the old data by itself.",
		"Anything that " + u.App + " accepts after the copy is lost then. Changes it made in other apps can stay.",
	}
	if len(u.Copies) == 0 {
		undo = []string{"If something that works now is broken afterwards, Croft puts back the old image by itself."}
	}
	return sign(Plan{
		Title: "Update " + u.App + ".", Say: strings.Join(u.Breaking, " "), Steps: u.Steps, Back: u.Back, Undo: strings.Join(undo, " "),
		Reads: reads, App: u.Container, Newest: u.Newest, Affects: u.Affects,
	})
}

// Restart makes the plan that restarts the app in a container, and then every
// container that loses its network by that.
func Restart(r engine.Report, container string) (Plan, error) {
	i := slices.IndexFunc(r.Apps, func(a engine.App) bool { return a.Container == container })
	if i < 0 {
		return Plan{}, engine.Refusal("Croft doesn't know the app in container " + container)
	}
	a := r.Apps[i]
	if len(a.Restart) == 0 {
		return Plan{}, a.NoRestart
	}
	p := Plan{
		Title: "Restart " + a.Name + ".", Steps: a.Restart, Restarts: container,
		Undo: "There is nothing to undo. This changes no files and no settings.",
	}
	for _, s := range p.Steps {
		p.Affects = append(p.Affects, s.Container)
	}
	switch others := p.Affects[1:]; {
	case len(others) == 1:
		p.Say = others[0] + " uses the network of " + a.Name + ", so it has to restart too."
	case len(others) > 1:
		p.Say = strings.Join(others, " and ") + " use the network of " + a.Name + ", so they have to restart too."
	}
	return sign(p), nil
}

// Build makes the plan for a new stack, or for a change to one that Croft
// built. from fills in the words.
func Build(from Plan) Plan {
	from.New = true
	from.Stays = slices.IndexFunc(from.Steps, func(s engine.Step) bool { return s.Do == engine.ComposeAll }) + 1
	return sign(from)
}

// Late is the first step that has to wait until a new app is ready. Without one,
// it is the number of steps.
func (p Plan) Late() int {
	at := slices.IndexFunc(p.Steps, func(s engine.Step) bool { return s.Do == engine.WaitFor || s.Do == engine.ClaimApp })
	if at < 0 {
		return len(p.Steps)
	}
	return at
}

// Unfinished reports whether the last change to the stack with this Compose file
// left the steps that wait for a new app.
func Unfinished(entries []history.Entry, compose string) bool {
	for _, e := range entries { // The newest comes first.
		var p Plan
		if json.Unmarshal(e.Plan, &p) != nil || !p.New {
			continue
		}
		if e.Result != history.Unfinished {
			return false
		}
		if at := slices.IndexFunc(p.Steps, writesCompose); at >= 0 {
			return p.Steps[at].File.Path == compose
		} // This one only went on with an older one.
	}
	return false
}

// Tried is when the last trial of another app began. It is zero without one.
func Tried(entries []history.Entry) time.Time {
	for _, e := range entries { // The newest comes first.
		var p Plan
		if json.Unmarshal(e.Plan, &p) == nil && p.Whole {
			return e.Started
		}
	}
	return time.Time{}
}

// TakeBack makes the plan that undoes the last change that can be undone. It returns why not if it can't.
func TakeBack(entries []history.Entry, now time.Time) (Plan, error) {
	undone := map[int64]bool{}
	stuck := ""                  // the newest update that can't be undone
	deleted := map[string]bool{} // The copies that a newer update started to delete.
	since := versions{ran: map[string]string{}, restored: map[string]bool{}}
	resumed := map[string]bool{} // The Compose files that a newer croft setup went on with.
	left := int64(math.MaxInt64) // The move that somebody went back from. What came after it is gone.
	for _, e := range entries {  // The newest comes first.
		var p Plan
		if err := json.Unmarshal(e.Plan, &p); err != nil {
			return Plan{}, fmt.Errorf("croft can't read its own history: %w", err)
		}
		if e.ID > left {
			continue
		}
		if p.Moves != "" && p.Undoes != 0 {
			if didAll(e, p) {
				left = p.Undoes
			}
			continue // Going back is no change to take back.
		}
		if e.ID == left {
			left = math.MaxInt64
			continue
		}
		if p.Undoes != 0 && didAll(e, p) {
			undone[p.Undoes] = true
			since.restored[p.App] = p.App != ""
		}
		started := len(p.Steps)
		if e.Result == history.Running {
			started = min(e.Step+1, started)
		}
		if e.Result == history.Failed {
			started = min(e.Step+1, started)
		}
		if at := slices.IndexFunc(p.Steps, writesCompose); p.New && at >= 0 {
			switch file := p.Steps[at].File.Text; {
			case p.Undoes == 0 && (len(p.Back) == 0 || p.Steps[at].File.Old == file && !takesAway(p.Back)):
				resumed[file] = true
			case resumed[file] && started > at:
				started = len(p.Steps) // The newer run did what was left.
			}
		}
		back := applies(p.Back, started)
		lost := slices.ContainsFunc(back, func(s engine.Step) bool { return s.Do == engine.Empty && deleted[s.From.String()] })
		for i, s := range p.Steps {
			if s.Do == engine.Forget && i < started {
				deleted[s.To.String()] = true
			}
		}
		// Croft put everything back itself if the result is Undone. A setting that
		// failed was never changed, but an update can fail on the way back.
		over := e.Result == history.Undone || e.Result == history.Failed && p.App == "" && !p.New
		if lost && !over && !undone[e.ID] && stuck == "" {
			stuck = p.App
		}
		since.pass(p, started, undone[e.ID])
		if len(back) == 0 || lost || over || undone[e.ID] {
			continue
		}
		if app := since.newer(back); p.New && app != "" {
			return Plan{}, engine.Refusal("Croft can't undo that, because " + app + " has run as another version since then, and the old one could be too old for its settings. Change croft.yaml and run croft setup instead")
		}
		if slices.ContainsFunc(p.Steps[:started], func(s engine.Step) bool { return s.Do == engine.Wipe }) {
			return Plan{}, engine.Refusal("Croft can't undo that, because it also deleted settings, and there is no copy of them")
		}
		if p.New && stuck != "" {
			return Plan{}, engine.Refusal("Croft can't undo an update of " + stuck + ", because a newer update deleted the copy of its old data. So it can't undo what came before that update either")
		}
		title := fmt.Sprintf("Undo the update of %s from %s.", p.App, e.Started.Local().Format("15:04 on 2 January"))
		gone := "This puts back the old image."
		if slices.ContainsFunc(back, func(s engine.Step) bool { return s.Do == engine.Copy }) {
			gone = fmt.Sprintf("The copy of the old data is %s old. Everything that %s accepted since then is lost, and Croft can't get it back.", age(now.Sub(e.Started)), p.App)
		}
		if p.New {
			return sign(Plan{Title: "Take this back: " + p.Title, Say: p.Costs, Steps: back, Undo: "After this, you can run croft setup again.", Undoes: e.ID, New: true, Done: "Undone. " + p.Undone, Moves: p.Moves}), nil
		}
		if p.Undone != "" {
			return sign(Plan{
				Title: "Take this back: " + p.Title, Say: stops(p.Affects), Steps: back, Undo: "After this, you can choose again.",
				Undoes: e.ID, Affects: p.Affects, Done: "Undone. " + p.Undone,
			}), nil
		}
		if p.App == "" {
			return sign(Plan{
				Title: fmt.Sprintf("Undo what Croft did at %s.", e.Started.Local().Format("15:04 on 2 January")), Steps: back,
				Undo: "This puts back the old setting, so the old problem comes back too: " + p.Title, Undoes: e.ID, Returns: p.Problem, Affects: p.Affects,
			}), nil
		}
		undo := Plan{Title: title, Steps: back, Undo: gone, App: p.App, Affects: p.Affects, Undoes: e.ID}
		if e.Result == history.Worked {
			undo.Newest = p.Newest
		}
		return sign(undo), nil
	}
	return Plan{}, engine.Refusal("There is nothing that Croft can undo")
}

// takesAway reports whether these steps remove the whole stack.
func takesAway(back []engine.Return) bool {
	return slices.ContainsFunc(back, func(b engine.Return) bool { return b.Do == engine.ComposeDown })
}

// didAll reports whether every step of a plan was done. Croft may have been
// stopped after that, while it checked the stack.
func didAll(e history.Entry, p Plan) bool {
	return e.Result == history.Worked || e.Result == history.NotFixed || e.Result == history.Running && e.Step >= len(p.Steps)
}

// versions are the images that apps in a stack that Croft built ran with, seen
// from the newest change back. An app can change its settings for good when it
// starts, so an older image must not come back without a copy of them.
type versions struct {
	ran map[string]string
	// restored lists apps whose old settings came back with an undo. What ran
	// before that, and after the update that it undid, makes no difference.
	restored map[string]bool
}

// pass takes in the next older change. started counts its steps, and undone says
// whether something newer took it back.
func (v versions) pass(p Plan, started int, undone bool) {
	switch {
	case p.App != "" && undone:
		delete(v.restored, p.App)
	case p.Stays > 0 && started >= p.Stays:
		for app, image := range images(p.Steps) {
			if !v.restored[app] && v.ran[app] == "" {
				v.ran[app] = image
			}
		}
	}
}

// newer returns an app that ran with another image than the one these steps bring back, or "".
func (v versions) newer(back []engine.Step) string {
	for app, image := range images(back) {
		if ran := v.ran[app]; ran != "" && ran != image {
			return app
		}
	}
	return ""
}

// images returns the image of each container in the Compose file that these steps write.
func images(steps []engine.Step) map[string]string {
	found := map[string]string{}
	for _, s := range steps {
		if !writesCompose(s) {
			continue
		}
		var file struct {
			Services map[string]struct {
				Image     string `yaml:"image"`
				Container string `yaml:"container_name"`
			} `yaml:"services"`
		}
		if yaml.Load([]byte(s.File.Text), &file) != nil {
			continue // Croft reads the file again before it undoes anything, and refuses then.
		}
		for app, service := range file.Services {
			found[cmp.Or(service.Container, app)] = service.Image
		}
	}
	return found
}

func writesCompose(s engine.Step) bool {
	return s.Do == engine.WriteFile && !s.File.Settings && path.Base(s.File.Path) == "compose.yaml"
}

// Ready makes sure that every copy the plan would put back is there, and that
// nobody has changed the Compose file that it would replace.
func (p Plan) Ready() error {
	for _, step := range p.Steps {
		if f := step.File; f != nil && f.Old != "" {
			now, err := os.ReadFile(f.Path)
			if err != nil {
				return err
			}
			if !f.Has(string(now), f.Old) && !f.Has(string(now), f.Text) {
				return engine.Refusal("Someone has changed " + f.Path + " since Croft wrote it")
			}
		}
		if step.Do == engine.Empty {
			// Croft asks Docker about a copy that it can't look into just before it uses it.
			if err := hasCopy(step); err != nil && !errors.Is(err, os.ErrPermission) {
				return err
			}
		}
	}
	return nil
}

// applies returns the steps back that make sense once this many steps were started.
func applies(back []engine.Return, started int) []engine.Step {
	var steps []engine.Step
	for _, b := range back {
		if started >= b.From && (b.Until == 0 || started < b.Until) {
			steps = append(steps, b.Step)
		}
	}
	return steps
}

// age says how long ago something was. It changes slowly, because it is part of
// a plan, and the plan has to stay the same while a person reads it.
func age(d time.Duration) string {
	plural := func(n int, unit string) string {
		if n == 1 {
			return "about 1 " + unit
		}
		return fmt.Sprintf("about %d %ss", n, unit)
	}
	switch hours := int(d.Hours()); {
	case hours < 1:
		return "less than an hour"
	case hours < 48:
		return plural(hours, "hour")
	default:
		return plural(hours/24, "day")
	}
}
