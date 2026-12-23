package overview

import (
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// A Picture is what the page shows: a headline, the problems, the apps and the
// ways that a film gets to the TV. web/src/model.ts has the same types.
type Picture struct {
	// Server is the name of this machine.
	Server    string    `json:"server"`
	CheckedAt time.Time `json:"checked_at"`
	Health    Health    `json:"health"`
	Headline  string    `json:"headline"`
	// Problems has the worst first. One cause is one problem.
	Problems []Problem `json:"problems"`
	Apps     []App     `json:"apps"`
	// Others names the containers that Croft doesn't know.
	Others []string `json:"others"`
	Routes []Route  `json:"routes"`
}

// Health says how something is.
type Health string

// The healths. Unknown means that Croft didn't check, so it is never fine.
const (
	Fine    Health = "ok"
	Warning Health = "warning"
	Broken  Health = "broken"
	Unknown Health = "unknown"
)

// An App is everything that the page shows of one app.
type App struct {
	// ID is the container.
	ID     string     `json:"id"`
	Pack   string     `json:"pack"`
	Name   string     `json:"name"`
	What   string     `json:"what"`
	Group  pack.Group `json:"group"`
	Health Health     `json:"health"`
	Line   string     `json:"line"`
	// Port is where its page is on this machine, or 0.
	Port int `json:"port"`
	// Everywhere and At say who can open it, as in engine.About.
	Everywhere bool            `json:"everywhere"`
	At         string          `json:"at"`
	Version    string          `json:"version"`
	Checks     []Check         `json:"checks"`
	Links      []Link          `json:"links"`
	Folders    []engine.Shared `json:"folders"`
	CanRestart bool            `json:"can_restart"`
}

// A Check is one line about an app.
type Check struct {
	ID     string   `json:"id"`
	Topic  string   `json:"topic"`
	Say    string   `json:"say"`
	Health Health   `json:"health"`
	Saw    []string `json:"saw"`
}

// A Link says whether an app reaches another container that it uses.
type Link struct {
	To     string `json:"to"`
	Health Health `json:"health"`
}

// A Route is one way that a film gets to the TV.
type Route struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Health Health `json:"health"`
	Line   string `json:"line"`
	Stops  []Stop `json:"stops"`
	// Test is true if the person can ask Croft to test playback here.
	Test bool `json:"test"`
}

// A Stop is one part of a route.
type Stop struct {
	Name   string   `json:"name"`
	Apps   []string `json:"apps"`
	Health Health   `json:"health"`
	Word   string   `json:"word"`
}

// Paint makes the picture of a report. server is the name of this machine.
func Paint(r engine.Report, server string, now time.Time) Picture {
	p := painter{r: r, o: Build(r, now)}
	p.films, _ = p.o.split()
	picture := Picture{
		Server: server, CheckedAt: now, Problems: []Problem{}, Apps: []App{}, Routes: []Route{},
		Others: append([]string{}, r.NotChecked...),
	}
	faults := p.faults()
	for _, f := range faults {
		picture.Problems = append(picture.Problems, p.problem(f))
	}
	if test, ok := p.untested(); ok {
		picture.Problems = append(picture.Problems, test)
	}
	for _, a := range r.Apps {
		picture.Apps = append(picture.Apps, p.app(a))
	}
	for _, s := range p.films {
		picture.Routes = append(picture.Routes, p.route(s))
	}
	picture.Health, picture.Headline = p.headline(faults, picture.Apps)
	return picture
}

type painter struct {
	r     engine.Report
	o     Overview
	films []Source
}

func (p painter) resultsOf(a engine.App) []engine.Result {
	return slices.DeleteFunc(slices.Clone(p.r.Results), func(res engine.Result) bool { return res.Container != a.Container })
}

func (p painter) app(a engine.App) App {
	results := p.resultsOf(a)
	shown := App{
		ID: a.Container, Pack: a.Pack, Name: a.Name, What: a.What, Group: a.Group, Port: a.Port, Everywhere: a.Everywhere, At: a.At, Version: a.Version,
		Checks: []Check{}, Links: p.links(a, results), Folders: append([]engine.Shared{}, a.Folders...), CanRestart: len(a.Restart) > 0,
	}
	for _, res := range results {
		for _, check := range p.checks(a, res) {
			same := slices.IndexFunc(shown.Checks, func(c Check) bool {
				return c.Topic == check.Topic && c.Say == check.Say && c.Health == check.Health
			})
			if same < 0 {
				shown.Checks = append(shown.Checks, check)
				continue
			}
			shown.Checks[same].Saw = add(shown.Checks[same].Saw, check.Saw...)
		}
	}
	slices.SortStableFunc(shown.Checks, func(a, b Check) int {
		place := func(c Check) int { return slices.Index(pack.Topics, pack.Topic(strings.ToLower(c.Topic))) }
		return place(a) - place(b)
	})
	shown.Health, shown.Line = p.state(a, results)
	return shown
}

// These say that no film was read. The page shows them for an app and a route.
const (
	notPlayed       = "Playback not tested"
	streamNotPlayed = "Streamed playback not tested"
)

// checks turns a result into lines about its app. Most results are one line.
func (p painter) checks(a engine.App, res engine.Result) []Check {
	topic := res.Topic
	if topic == "" {
		topic = pack.Running
	}
	line := Check{ID: res.ID, Topic: topicName(topic), Say: p.without(a, brief(res)), Health: healthOf(res), Saw: saw(res)}
	unplayed := line
	unplayed.Say = notPlayed
	if res.Place != "" && res.Place != engine.Disk {
		unplayed.Say = streamNotPlayed
	}
	switch {
	case res.NeedsKey:
		line.Topic = topicName(pack.Accounts)
		if topic == pack.Playback {
			return []Check{line, unplayed}
		}
	case res.NeedsYes:
		return []Check{unplayed}
	case res.Status == engine.Blocked:
		cause := causeOf(p.r, res)
		unplayed.Saw = []string{"First fix this: " + title(cause)}
		if cause.Loading {
			unplayed.Saw = []string{cause.Say}
		}
		if topic == pack.Playback {
			return []Check{unplayed}
		}
		line.Say, line.Saw = p.waiting(topic, res), unplayed.Saw
	case res.Status == pack.OK && res.Minor && len(res.Notes) > 0:
		var lines []Check
		for i, note := range res.Notes {
			small := Check{ID: numbered(res.ID, i), Topic: topicName(pack.Reports), Say: strings.TrimSuffix(note, "."), Health: Fine, Saw: []string{}}
			if words(note) > mostWords {
				small.Say, small.Saw = line.Say, []string{note}
			}
			lines = append(lines, small)
		}
		return lines
	}
	return []Check{line}
}

// waiting names what Croft didn't check because of another problem.
func (p painter) waiting(topic pack.Topic, res engine.Result) string {
	switch {
	case res.Peer != "" && topic == pack.Connections:
		return "Connection to " + p.name(res.Peer) + " not checked"
	case topic == pack.Running:
		return "Not fully checked"
	default:
		return topicName(topic) + " not checked"
	}
}

// name returns the name of the app in a container.
func (p painter) name(container string) string {
	for _, a := range p.r.Apps {
		if a.Container == container {
			return a.Name
		}
	}
	return container
}

func healthOf(res engine.Result) Health {
	switch {
	case res.Status == pack.Broken:
		return Broken
	case res.Status != pack.OK:
		return Unknown
	case len(res.Notes) > 0 && !res.Minor:
		return Warning
	default:
		return Fine
	}
}

// worse reports whether a needs more attention than b.
func worse(a, b Health) bool {
	order := []Health{Fine, Unknown, Warning, Broken}
	return slices.Index(order, a) > slices.Index(order, b)
}

// state returns the health of an app, and the few words that go with it.
func (p painter) state(a engine.App, results []engine.Result) (Health, string) {
	find := func(is func(engine.Result) bool) (engine.Result, bool) {
		i := slices.IndexFunc(results, is)
		if i < 0 {
			return engine.Result{}, false
		}
		return results[i], true
	}
	is := func(health Health) func(engine.Result) bool {
		return func(res engine.Result) bool { return healthOf(res) == health }
	}
	if res, ok := find(func(res engine.Result) bool { return res.Status == pack.Broken && res.Down }); ok {
		return Broken, p.without(a, brief(res))
	}
	for _, health := range []Health{Broken, Warning} {
		if res, ok := find(is(health)); ok {
			return health, p.without(a, brief(res))
		}
	}
	if res, ok := find(func(res engine.Result) bool { return res.NeedsKey }); ok {
		return Unknown, p.without(a, brief(res))
	}
	if res, ok := find(func(res engine.Result) bool { return res.Loading }); ok {
		return Unknown, p.without(a, brief(res))
	}
	if res, ok := find(func(res engine.Result) bool { return res.Status == engine.Blocked }); ok {
		cause := causeOf(p.r, res)
		if cause.FullDisk != "" {
			return Unknown, "Its disk is full"
		}
		return Unknown, "Waits for " + cause.App
	}
	if res, ok := find(func(res engine.Result) bool { return res.Status == pack.Unknown && !res.NeedsYes }); ok {
		return Unknown, p.without(a, brief(res))
	}
	_, played := find(func(res engine.Result) bool { return res.Played && res.Status == pack.OK })
	_, ask := find(func(res engine.Result) bool { return res.NeedsYes })
	switch {
	case ask && played:
		return Unknown, streamNotPlayed
	case ask, a.Job == pack.MediaServer && !played:
		return Unknown, notPlayed
	case len(results) == 0:
		return Unknown, "Not checked"
	}
	return Fine, "Working"
}

// links lists the containers that an app uses.
func (p painter) links(a engine.App, results []engine.Result) []Link {
	links := []Link{}
	link := func(to string, health Health) {
		i := slices.IndexFunc(links, func(l Link) bool { return l.To == to })
		switch {
		case to == "" || to == a.Container:
		case i < 0:
			links = append(links, Link{To: to, Health: health})
		case worse(health, links[i].Health):
			links[i].Health = health
		}
	}
	network := Unknown
	for _, res := range results {
		switch {
		case res.Status == pack.Skipped:
		case res.ID == a.Container+"/network":
			network = healthOf(res)
		case res.Topic == pack.Connections:
			link(res.Peer, healthOf(res))
		case res.Topic == pack.Storage && res.Place != engine.Disk:
			link(res.Place, healthOf(res))
		}
	}
	link(a.NetworkOf, network)
	link(a.DataIn, Unknown) // Nothing asks an app whether it reaches its database.
	return links
}

// routeNames has the name of each way that films arrive.
var routeNames = map[pack.Source]string{
	pack.UsenetStreamed:   "Stream from usenet",
	pack.UsenetDownloaded: "Download from usenet",
	pack.Debrid:           "Stream from a debrid service",
	pack.Torrents:         "Download torrents",
}

// routeOf returns the ID and the name of the route that a source is.
func routeOf(k kind) (id, name string) {
	switch {
	case k.source != "":
		return string(k.source), routeNames[k.source]
	case k.own:
		return "own", "Stream from a separate app"
	case k.mounted:
		return "mount", "Stream from a mount"
	default:
		return "disk", "Films on disk"
	}
}

func (p painter) route(s Source) Route {
	id, name := routeOf(s.kind)
	route := Route{ID: id, Name: name, Health: Fine, Stops: []Stop{}}
	checked, warns := s.plays(), false
	for _, step := range s.Steps {
		stop := stopOf(step, s.kind)
		route.Stops = append(route.Stops, stop)
		checked = checked && step.Status == pack.OK
		warns = warns || stop.Health == Warning
		if stop.Health == Broken {
			route.Health = Broken
		}
		route.Test = route.Test || step.stage == play && slices.ContainsFunc(step.results, func(res engine.Result) bool { return res.NeedsYes })
	}
	switch {
	case route.Health == Broken:
	case !checked: // This matters more here than a warning.
		route.Health = Unknown
	case warns:
		route.Health = Warning
	}
	route.Line = routeLine(s, route)
	return route
}

func stopOf(step Step, k kind) Stop {
	stop := Stop{Name: step.Name, Apps: slices.Clone(step.containers), Health: Fine, Word: step.Word}
	switch {
	case step.stage == fetch && !k.mounted:
		stop.Name = "Download"
	case step.stage == play:
		stop.Name = "Watch"
	}
	switch {
	case step.Status == pack.Broken:
		stop.Health = Broken
	case slices.ContainsFunc(step.results, func(res engine.Result) bool { return healthOf(res) == Warning }):
		stop.Health, stop.Word = Warning, "Has a warning"
	case step.stage == play && step.Status == pack.Unknown:
		stop.Health, stop.Word = Unknown, "Not tested"
	case step.Status != pack.OK:
		stop.Health = Unknown
	}
	return stop
}

// routeLine says how a route is in a few words.
func routeLine(s Source, route Route) string {
	for _, step := range s.Steps {
		if step.Word == diskFull {
			return diskFull
		}
	}
	for i, step := range s.Steps {
		if slices.ContainsFunc(step.causes, func(c engine.Result) bool { return c.Down }) {
			return "Stops at " + route.Stops[i].Name
		}
	}
	for _, stop := range route.Stops {
		if stop.Health == Broken {
			return "Problem at " + stop.Name
		}
	}
	last := s.Steps[len(s.Steps)-1]
	checked := !slices.ContainsFunc(s.Steps, func(step Step) bool { return step.stage != play && step.Status != pack.OK })
	switch {
	case last.stage != play:
		return "No media server to test"
	case route.Health == Warning:
		return "A film played, with a warning"
	case s.plays() && checked:
		return "A film played just now"
	case s.plays():
		return "A film played, not all checked"
	case checked:
		return notPlayed
	default:
		return "Not fully checked"
	}
}
