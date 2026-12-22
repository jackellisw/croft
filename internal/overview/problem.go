package overview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// A Problem is one cause, however many apps feel it.
type Problem struct {
	// ID is the one to ask a plan for.
	ID     string `json:"id"`
	Health Health `json:"health"`
	Title  string `json:"title"`
	// Why is one sentence. It can be empty.
	Why string `json:"why"`
	// Apps are containers. The first one is the cause.
	Apps []string `json:"apps"`
	// Routes are the IDs of the routes that stop because of it.
	Routes []string `json:"routes"`
	// Action is the one thing to do. It is nil if Croft only tells.
	Action  *Action  `json:"action"`
	Advice  string   `json:"advice"`
	Command string   `json:"command"`
	Saw     []string `json:"saw"`
}

// An Action is what a button on a problem does.
type Action struct {
	Kind ActionKind `json:"kind"`
	Say  string     `json:"say"`
	// App is the container whose key or page it is about.
	App string `json:"app,omitempty"`
	// Costs says what a test reads.
	Costs string `json:"costs,omitempty"`
}

// An ActionKind is a sort of action.
type ActionKind string

// The actions.
const (
	FixIt    ActionKind = "fix"
	AddKey   ActionKind = "key"
	OpenPage ActionKind = "open"
	TestPlay ActionKind = "test"
)

// A fault is every result that comes from one cause. The first one leads.
type fault struct {
	health  Health
	results []engine.Result
}

// faults puts together the results with the same cause, the worst first. A
// blocked result has its cause in another one, so it is never a fault itself.
func (p painter) faults() []fault {
	var found []fault
	put := func(health Health, res engine.Result) {
		var same []int
		for i, f := range found {
			if slices.ContainsFunc(f.results, func(other engine.Result) bool { return p.same(res, other) }) {
				same = append(same, i)
			}
		}
		if len(same) == 0 {
			found = append(found, fault{health: health, results: []engine.Result{res}})
			return
		}
		// Two faults can turn out to be one.
		for _, i := range slices.Backward(same[1:]) {
			found[same[0]].results = append(found[same[0]].results, found[i].results...)
			found = slices.Delete(found, i, i+1)
		}
		found[same[0]].results = append(found[same[0]].results, res)
	}
	for _, res := range p.o.causes(p.r) {
		put(Broken, res)
	}
	for _, res := range p.r.Results {
		if healthOf(res) == Warning {
			put(Warning, res)
		}
	}
	for _, res := range p.r.Results {
		if res.Status == pack.Unknown && !res.NeedsYes {
			put(Unknown, res)
		}
	}
	for _, f := range found {
		p.lead(f)
	}
	return found
}

// lead puts the app that has a warning first in front of the ones that repeat it.
func (p painter) lead(f fault) {
	own := slices.IndexFunc(f.results, func(res engine.Result) bool {
		return healthOf(res) == f.health && !slices.ContainsFunc(messages(res), func(text string) bool { return p.plain(text) != text })
	})
	if own > 0 {
		first := f.results[own]
		copy(f.results[1:], f.results[:own])
		f.results[0] = first
	}
}

// same reports whether two results have one cause: they say the same about one
// app, or their apps give the same message.
func (p painter) same(a, b engine.Result) bool {
	if a.Container == b.Container && (a.NeedsKey && b.NeedsKey || a.Status == b.Status && a.Status != pack.OK && a.Say == b.Say) {
		return true
	}
	return slices.ContainsFunc(messages(a), func(one string) bool {
		return slices.ContainsFunc(messages(b), func(other string) bool { return p.plain(one) == p.plain(other) })
	})
}

// messages returns what an app says itself in a result.
func messages(res engine.Result) []string {
	if healthOf(res) == Warning {
		return res.Notes
	}
	if _, text, quoted := strings.Cut(res.Say, bare(res.App)+" says: "); quoted {
		return []string{text}
	}
	return nil
}

// plain leaves out the app's name that a message has behind it. An app adds that
// when it got something from another app, and then warns about the same thing.
func (p painter) plain(message string) string {
	for _, a := range p.r.Apps {
		message = strings.ReplaceAll(message, " ("+bare(a.Name)+")", "")
	}
	return strings.TrimSuffix(message, ".")
}

func (p painter) problem(f fault) Problem {
	first := f.results[0]
	shown := Problem{ID: first.ID, Health: f.health, Title: title(first), Routes: []string{}, Saw: []string{}}
	shown.Why = p.why(f, shown.Title)
	shown.Apps = p.feel(f)
	for _, res := range f.results {
		for _, line := range seen(res) {
			if len(f.results) > 1 && len(res.Notes) > 0 {
				line = res.App + ": " + line
			}
			if line != shown.Why && strings.TrimSuffix(line, ".") != shown.Title {
				shown.Saw = add(shown.Saw, line)
			}
		}
		if _, hit := p.o.where(res); res.Down {
			for _, s := range hit {
				id, _ := routeOf(s.kind)
				shown.Routes = add(shown.Routes, id)
			}
		}
	}
	if first.Fix != nil {
		shown.Advice, shown.Command = first.Fix.Say, first.Fix.Command
	}
	shown.Action = p.action(f)
	if shown.Action != nil && shown.Action.Kind == FixIt {
		shown.Advice, shown.Command = "", "" // The plan has both.
	}
	return shown
}

// feel lists the containers of a fault: the cause, what it is about, and every
// app that waits for it.
func (p painter) feel(f fault) []string {
	var found []string
	put := func(container string) {
		if slices.ContainsFunc(p.r.Apps, func(a engine.App) bool { return a.Container == container }) {
			found = add(found, container)
		}
	}
	for _, res := range f.results {
		put(res.Container)
	}
	for _, res := range f.results {
		put(res.Peer)
		if res.Status == pack.Broken {
			put(res.Place)
		}
	}
	for _, res := range p.r.Results {
		if res.Status == engine.Blocked && slices.ContainsFunc(f.results, func(cause engine.Result) bool { return cause.ID == res.BlockedBy }) {
			put(res.Container)
		}
	}
	return found
}

// why adds one sentence to a title: what the problem does to the person, or else
// the rest of what Croft knows.
func (p painter) why(f fault, title string) string {
	first := f.results[0]
	switch {
	case f.health == Warning:
		text, _ := sentence(first.Notes[0])
		return text
	case first.NeedsKey && p.job(first.Container) == pack.MediaServer:
		return "Without a working key, Croft can't tell whether films play."
	case first.NeedsKey:
		return "Without a working key, Croft can't check everything here."
	}
	if first.Down {
		at, _ := p.o.where(first)
		step := Step{stage: at}
		if text, _ := sentence(step.problem(p.r, first).Text); text != "" {
			return text
		}
		if effect := p.o.effect(p.r, first); effect != "" {
			return effect
		}
	}
	text, rest := sentence(first.Say)
	if strings.TrimSuffix(text, ".") == title {
		text, _ = sentence(rest)
	}
	return text
}

func (p painter) job(container string) pack.Job {
	for _, a := range p.r.Apps {
		if a.Container == container {
			return a.Job
		}
	}
	return ""
}

// action returns the one thing to do about a fault, or nil.
func (p painter) action(f fault) *Action {
	first := f.results[0]
	switch {
	case first.Fix != nil && len(first.Fix.Steps) > 0:
		return &Action{Kind: FixIt, Say: "Fix it"}
	case first.NeedsKey:
		return &Action{Kind: AddKey, Say: "Add key", App: first.Container}
	case f.health == Unknown || first.Down || first.Topic == pack.Running || first.Topic == pack.Storage:
		return nil // Its own page wouldn't help, or wouldn't open.
	}
	for _, a := range p.r.Apps {
		if a.Container == first.Container && a.Port > 0 {
			return &Action{Kind: OpenPage, Say: "Open " + a.Name, App: a.Container}
		}
	}
	return nil
}

// untested returns the problem that a person has to say yes before Croft can
// test playback. Only an action can say what the test costs.
func (p painter) untested() (Problem, bool) {
	shown := Problem{Health: Unknown, Title: notPlayed, Why: "Croft hasn't tried to read a streamed film.", Routes: []string{}, Saw: []string{}}
	for _, res := range p.r.Results {
		if res.NeedsYes {
			if shown.ID == "" {
				shown.ID = res.ID
			}
			shown.Apps = add(shown.Apps, res.Container)
		} else if res.Played {
			shown.Title = streamNotPlayed
		}
	}
	shown.Action = &Action{Kind: TestPlay, Say: "Test playback", Costs: costs(p.r)}
	return shown, shown.ID != ""
}

// headline is one line for the whole stack. It says that something works only
// if Croft checked that.
func (p painter) headline(faults []fault, apps []App) (Health, string) {
	missing := p.missing(apps)
	things := fmt.Sprintf("%d things to look at", len(faults))
	if len(faults) == 1 {
		things = "1 thing to look at"
	}
	health := Unknown
	switch {
	case len(faults) > 0:
		health = faults[0].health
	case missing == "":
		health = Fine
	}
	busy, isBusy := loading(p.r)
	switch {
	case len(apps) == 0:
		return Unknown, "Nothing set up yet"
	case isBusy && health == Unknown:
		return health, title(busy)
	case health == Broken:
		first := faults[0].results[0]
		if effect := p.o.effect(p.r, first); effect != "" {
			return health, strings.TrimSuffix(effect, ".")
		}
		return health, title(first)
	case len(faults) == 0 && missing == "":
		return health, "Everything works"
	case len(faults) == 0:
		return health, "No problems found, " + missing
	case missing == "":
		return health, "Working, with " + things
	default:
		return health, things + ", " + missing
	}
}

// missing says what Croft didn't check, or "" if it checked everything.
func (p painter) missing(apps []App) string {
	var played, not []Source
	for _, s := range p.films {
		if s.plays() {
			played = append(played, s)
		} else {
			not = append(not, s)
		}
	}
	switch {
	case len(played) == 0:
		return "playback not tested"
	case len(not) > 0 && !slices.ContainsFunc(not, func(s Source) bool { return !s.kind.mounted }) && !slices.ContainsFunc(played, func(s Source) bool { return s.kind.mounted }):
		return "streamed playback not tested"
	case len(not) > 0:
		return "not all playback tested"
	}
	unsure := slices.ContainsFunc(p.r.Results, func(res engine.Result) bool {
		return res.Status == pack.Unknown || res.Status == engine.Blocked
	})
	if unsure || slices.ContainsFunc(apps, func(a App) bool { return a.Health == Unknown }) {
		return "not all checked"
	}
	return ""
}
