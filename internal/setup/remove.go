package setup

import (
	"cmp"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// With returns the stack with other apps. Everything else that the person chose
// for it stays, such as which apps get no new downloads. Without a speed, that
// stays too. The quality stays while there is an app for it.
func (s Stack) With(apps []string, speed pack.Pace, packs []pack.Pack) (Stack, error) {
	other := func(id string) bool { return !slices.Contains(apps, id) }
	w := s.wanted
	w.Apps, w.Speed = apps, cmp.Or(speed, w.Speed)
	w.Accounts = nil // Nobody chose others, so the ones that are there stay.
	w.NoNewDownloads = slices.DeleteFunc(slices.Clone(w.NoNewDownloads), other)
	if !slices.ContainsFunc(packs, func(p pack.Pack) bool { return p.KeepsQuality() && !other(p.ID) }) {
		w.Quality = "" // No app can bring it about any more.
	}
	if !w.Trial.in(apps) {
		w.Trial = nil // Without one of the three, there is nothing to compare or copy.
	}
	if w.Open != nil {
		w.Open = new(slices.DeleteFunc(slices.Clone(*w.Open), other))
	}
	return New(w, packs)
}

// Leaving says in short how an app leaves a stack.
type Leaving struct {
	Title, Why string
	// CanFinish means that the app downloads, and can finish what it has before it
	// goes. Finishes means that it does: it gets nothing new, and it stays for now.
	CanFinish, Finishes bool
	app                 string
}

// Without returns the stack without the app in a container. An app that
// downloads first only gets nothing new, unless it has to go now.
func (s Stack) Without(container string, now bool, packs []pack.Pack) (Stack, Leaving, error) {
	at := slices.IndexFunc(s.Apps, func(p pack.Pack) bool { return s.container(p) == container })
	if at < 0 {
		return Stack{}, Leaving{}, fmt.Errorf("croft can remove only an app that it set up, and %s isn't one", container)
	}
	app := s.Apps[at]
	if t := s.wanted.Trial; t != nil && slices.Contains(t.apps(), app.ID) {
		return Stack{}, Leaving{}, fmt.Errorf("you're trying %s next to %s, and croft needs %s for that. Stop trying it first", s.app(t.With).Name, s.app(t.Of).Name, app.Name)
	}
	if len(s.Apps) == 1 {
		return Stack{}, Leaving{}, fmt.Errorf("%s is the only app in the stack, so there would be nothing left", app.Name)
	}
	users := slices.ContainsFunc(s.Apps, func(p pack.Pack) bool {
		return slices.ContainsFunc(p.Needs, func(n pack.Need) bool { return n.Job == pack.DownloadClient }) &&
			slices.ContainsFunc(s.clients(p), func(c pack.Pack) bool { return c.ID == app.ID })
	})
	l := Leaving{
		Title: "Remove " + app.Name + ".", Why: "Your films stay where they are.",
		CanFinish: users && !slices.Contains(s.paused, app.ID), app: app.Name,
	}
	l.Finishes = l.CanFinish && !now
	if !strings.HasPrefix(s.keeps(), "films") {
		l.Why = "Your library stays where it is."
	}

	var next Stack
	var err error
	if l.Finishes {
		w := s.wanted
		w.Accounts, w.NoNewDownloads = nil, append(slices.Clone(w.NoNewDownloads), app.ID)
		next, err = New(w, packs)
		l.Title = "Send nothing new to " + app.Name + "."
		next.done = app.Name + " gets nothing new. You can remove it when it has finished."
	} else {
		var rest []string
		for _, p := range slices.Delete(slices.Clone(s.Apps), at, at+1) {
			rest = append(rest, p.ID)
		}
		next, err = s.With(rest, "", packs)
		if len(streaming([]pack.Pack{app})) > 0 {
			l.Why = "Films that come through " + app.Name + " stop playing until you add it again."
		}
		next.done = app.Name + " is gone. Its settings are still in your stack's folder."
	}
	if err != nil {
		return Stack{}, Leaving{}, s.needed(app, err)
	}
	for _, note := range next.dangers() {
		if !slices.Contains(s.dangers(), note) {
			l.Why += " " + note
		}
	}
	return next, l, nil
}

// needed says which apps can't do without one, if that is why it has to stay.
func (s Stack) needed(app pack.Pack, err error) error {
	users := slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool {
		return p.ID == app.ID || !slices.ContainsFunc(p.Needs, func(n pack.Need) bool {
			return !n.Optional && (n.Job != "" && n.Job == app.Job || n.Folder == pack.Streams && slices.Contains(app.Provides, pack.Streams))
		})
	})
	switch {
	case len(users) == 0:
		return err
	case app.Run.Library != nil: // No other one can be there at the same time.
		return fmt.Errorf("%s can't work without %s. To use another app for that, change both in croft.yaml", names(users), app.Name)
	default:
		return fmt.Errorf("%s can't work without %s. Add another app for that first", names(users), app.Name)
	}
}

// Parts names the line that a person reads for each step of the plan. Steps in
// a row with the same name are one line. The ones that wait for a new app have no
// name, because they aren't about the app that leaves.
func (l Leaving) Parts(steps []engine.Step) []string {
	if at := slices.IndexFunc(steps, func(s engine.Step) bool { return s.Do == engine.WaitFor }); at >= 0 {
		return append(l.Parts(steps[:at]), make([]string, len(steps)-at)...)
	}
	parts := slices.Repeat([]string{"Stop " + l.app + " and remove it"}, len(steps))
	if l.Finishes {
		return slices.Repeat([]string{strings.TrimSuffix(l.Title, ".")}, len(steps))
	}
	told := false // The apps that stay learn it before the app goes.
	for i, step := range slices.Backward(steps) {
		if told = told || step.Do == engine.Remove || step.Do == engine.Move; told {
			parts[i] = "Take " + l.app + " out of the apps that use it"
		}
	}
	return parts
}

// Restarts names the containers that are in both stacks, and that Docker Compose
// makes again because something about them changes. The stack has to be settled.
func (s Stack) Restarts(old Stack) ([]string, error) {
	s.closed = nil // They are open at the end.
	file, err := s.Compose()
	if err != nil {
		return nil, err
	}
	var is, was struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := cmp.Or(yaml.Load(file, &is), yaml.Load([]byte(old.text), &was)); err != nil {
		return nil, err
	}
	var names []string
	for _, id := range slices.Sorted(maps.Keys(is.Services)) {
		there := was.Services[id]
		// Compose starts nothing again for a new order.
		delete(there, "depends_on")
		delete(is.Services[id], "depends_on")
		if there != nil && !reflect.DeepEqual(there, is.Services[id]) {
			names = append(names, fmt.Sprint(is.Services[id]["container_name"]))
		}
	}
	return names, nil
}
