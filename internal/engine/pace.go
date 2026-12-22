package engine

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Speeds is what Croft can see of the settings that decide how fast films are.
type Speeds struct {
	Rows []SpeedRow
	// Paces are the ones that every setting fits that Croft can change. It is
	// empty if somebody chose values of their own, or if Unseen isn't.
	Paces []pack.Pace
	// Changes means that there is something that Croft can change.
	Changes bool
	// Unseen names the apps whose settings Croft could change, but can't see now.
	Unseen []string
	// Providers lists the usenet providers in each app, and Hidden the usenet
	// apps that don't show Croft how many connections they use.
	Providers []Provider
	Hidden    []string
	// Free is the room on the disk where the apps with these settings keep their
	// own files, in bytes. It is 0 if Croft can't tell.
	Free uint64

	knobs []knob
}

// A SpeedRow is one line about a setting. It can stand for several, such as the
// same one in each library.
type SpeedRow struct {
	Container, Pack, App string
	Name                 string
	// Now says the value in words. It is empty if Croft can't see it.
	Now string
	// Wants says what it is at each pace.
	Wants map[pack.Pace]string
	// Fits are the paces that have it as it is.
	Fits []pack.Pace
	// Why says why Croft can't change it. It is empty if Croft can.
	Why string
}

// A Provider is a usenet provider in one app.
type Provider struct {
	Pack, App   string
	Name, Host  string
	Connections int
	// Why says why Croft can't change the number. It is empty if Croft can.
	Why  string
	knob knob
}

// A knob is a value that Croft found, and how to change it.
type knob struct {
	app     app
	setting pack.SpeedSetting
	tuning  Tuning
	// value is what the app has now, if seen, and item the entry that it is in.
	value, item any
	why         string
	seen        bool
}

// SpeedsOf looks at the settings. It only reads.
func SpeedsOf(ctx context.Context, cfg Config) (Speeds, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Speeds{}, err
	}
	if p.outside, err = cfg.Docker.Outside(ctx); err != nil {
		return Speeds{}, err
	}
	found := make([]Speeds, len(p.apps))
	var all sync.WaitGroup
	for i, a := range p.apps {
		all.Go(func() { found[i] = p.speedsIn(ctx, a) })
	}
	all.Wait()
	if err := ctx.Err(); err != nil {
		return Speeds{}, err
	}
	s := Speeds{Paces: slices.Clone(pack.Paces), Free: p.roomToKeep(ctx)}
	for _, f := range found {
		s.Rows, s.Unseen, s.knobs = append(s.Rows, f.Rows...), append(s.Unseen, f.Unseen...), append(s.knobs, f.knobs...)
		s.Providers, s.Hidden = append(s.Providers, f.Providers...), append(s.Hidden, f.Hidden...)
	}
	for _, k := range s.knobs {
		if k.why == "" {
			// A quiet one only takes the place of another. Alone it changes no speed.
			s.Changes = s.Changes || !k.setting.Quiet
			s.Paces = slices.DeleteFunc(s.Paces, func(pace pack.Pace) bool { return !k.fits(pace) })
		}
	}
	if !s.Changes || len(s.Unseen) > 0 {
		s.Paces = nil
	}
	return s, nil
}

// roomToKeep is what is free on the fullest disk that an app could keep films on.
func (p planner) roomToKeep(ctx context.Context) uint64 {
	var least uint64
	for _, d := range p.disks() {
		if !slices.ContainsFunc(d.users, func(a app) bool { return len(a.pack.Speed) > 0 && slices.Contains(p.settingsDisks(a), a.roomID(d)) }) {
			continue
		}
		if space, state := p.cfg.Space(ctx, d.Path); state == mounts.Live && (least == 0 || space.Free < least) {
			least = max(space.Free, 1)
		}
	}
	return least
}

func (k knob) fits(pace pack.Pace) bool {
	return k.seen && bytes.Equal(k.tuning.From, raw(k.setting.Values[pace]))
}

func (p planner) speedsIn(ctx context.Context, a app) Speeds {
	var s Speeds
	if a.pack.Connections == nil && a.pack.TakesUsenet() {
		s.Hidden = append(s.Hidden, a.name)
	}
	if len(a.pack.Speed) == 0 && a.pack.Connections == nil {
		return s
	}
	ask := p.asker(ctx, a)
	stuck := ""
	if _, no := p.restartAll(a.container, func(string) Result { return Result{} }, nil); no != "" {
		stuck = string(no)
	}
	var knobs []knob
	for _, setting := range a.pack.Speed {
		found, why := knobsIn(a, setting.Dial, ask)
		if setting.Option != "" {
			found, why = []knob{option(a, setting)}, ""
		}
		if why != "" {
			found = []knob{{why: why}}
			if setting.Save != "" && !slices.Contains(s.Unseen, a.name) {
				s.Unseen = append(s.Unseen, a.name)
			}
		}
		for _, k := range found {
			k.app, k.setting = a, setting
			k.tuning.App, k.tuning.Name, k.tuning.Was = a.name, setting.Name, shorten(clean(setting.Word(k.value)))
			if setting.Save == "" && why == "" {
				k.why = setting.ByHand
			}
			knobs = append(knobs, k)
		}
	}
	// Half of an app's settings would be neither the old way nor the new one.
	if stuck != "" && slices.ContainsFunc(knobs, func(k knob) bool { return k.setting.Restart }) {
		for i := range knobs {
			if knobs[i].why == "" {
				knobs[i].why = stuck
			}
		}
	}
	s.knobs, s.Rows = knobs, rows(a, knobs)
	if c := a.pack.Connections; c != nil {
		found, why := knobsIn(a, c.Dial, ask)
		if why != "" {
			s.Hidden = append(s.Hidden, a.name)
		}
		for _, k := range found {
			n, err := strconv.Atoi(fmt.Sprint(k.value))
			host := strings.ToLower(clean(textAt(k.item, c.Host)))
			if err != nil || host == "" {
				s.Hidden = append(s.Hidden, a.name)
				continue
			}
			k.app, k.tuning.App, k.tuning.Name, k.tuning.Was = a, a.name, "connections", fmt.Sprint(n)
			s.Providers = append(s.Providers, Provider{Pack: a.pack.ID, App: a.name, Name: k.tuning.Entry, Host: host, Connections: n, Why: k.why, knob: k})
		}
	}
	return s
}

// option reads a setting from the command of the container.
func option(a app, setting pack.SpeedSetting) knob {
	k := knob{seen: true}
	for i, arg := range a.container.Args {
		if rest, ok := strings.CutPrefix(arg, setting.Option+"="); ok {
			k.value = rest
		} else if arg == setting.Option && i+1 < len(a.container.Args) {
			k.value = a.container.Args[i+1]
		}
	}
	k.tuning.From = raw(k.value)
	return k
}

const cantSee = "Croft can't see this now"

// asker returns a function that makes a call. It makes each one once, however
// many settings are in the answer. why says why there is no answer.
func (p planner) asker(ctx context.Context, a app) func(name string) (doc any, why string) {
	type answer struct {
		doc any
		why string
	}
	had := map[string]answer{}
	var c *client
	if a.pack.API != nil {
		c = p.newClient(a)
	}
	return func(name string) (any, string) {
		got, ok := had[name]
		if ok {
			return got.doc, got.why
		}
		if c == nil {
			return nil, cantSee
		}
		doc, failed := c.askSettings(ctx, a.pack.Calls[name])
		switch {
		case failed == nil:
			got.doc = doc
		case failed.refused:
			got.why = "Croft needs a key for " + a.name
		default:
			got.why = cantSee
		}
		had[name] = got
		return got.doc, got.why
	}
}

// knobs finds a value in an app, or in each of its entries. why says why Croft can't see it.
func knobsIn(a app, d pack.Dial, ask func(string) (any, string)) (found []knob, why string) {
	if d.Call == "" {
		return []knob{{}}, "" // Only the person can look at it.
	}
	if !a.container.State.Running {
		return nil, a.name + " isn't running"
	}
	doc, why := ask(d.Call)
	if why != "" {
		return nil, why
	}
	call, save := a.pack.Calls[d.Call], a.pack.Calls[d.Save]
	items := []any{doc}
	if d.Each != "" {
		var ok bool
		if items, ok = list(doc, d.Each); !ok && (call.None == nil || test(call.None, doc) != yes) {
			return nil, cantSee
		}
	}
	for _, item := range items {
		if all(d.Only, item) != yes {
			continue
		}
		value, ok := lookup(item, d.At)
		if !ok {
			return nil, cantSee
		}
		k := knob{seen: true, value: value, item: item, tuning: tuningOf(d, call, save, value)}
		if d.Each != "" {
			which, ok := lookup(item, d.Which)
			if !ok || which == nil {
				return nil, cantSee
			}
			k.tuning.Same = &pack.Test{At: d.Which, Is: fmt.Sprint(which)}
			k.tuning.Entry = shorten(clean(cmp.Or(textAt(item, d.Title), fmt.Sprint(which))))
		}
		if locked(d, doc) {
			k.why = "The container sets this itself"
		}
		found = append(found, k)
	}
	return found, ""
}

func tuningOf(d pack.Dial, call, save pack.Call, value any) Tuning {
	method := http.MethodPost
	if save.Patch != "" {
		method = http.MethodPatch
	}
	return Tuning{
		Read: call.Address(), Each: d.Each, At: d.At, From: raw(value),
		Method: method, Path: save.Address(), Body: save.Body, Form: save.Form,
	}
}

// TuneNew returns the steps that give a new app the settings of a pace, and
// restart it if it needs that.
func TuneNew(p pack.Pack, container string, pace pack.Pace) []Step {
	var steps []Step
	restart := false
	for _, s := range p.Speed {
		value := s.Values[pace]
		if s.Usual == nil || bytes.Equal(raw(value), raw(s.Usual)) {
			continue
		}
		t := tuningOf(s.Dial, p.Calls[s.Call], p.Calls[s.Save], s.Usual)
		t.App, t.Name, t.Was, t.To, t.Will, t.New = p.Name, s.Name, s.Word(s.Usual), raw(value), s.Word(value), true
		steps = append(steps, Step{Do: Tune, Container: container, Tuning: &t})
		restart = restart || s.Restart
	}
	if restart {
		steps = append(steps, Step{Do: Restart, Container: container})
	}
	return steps
}

// locked reports whether the app says that nobody can change the value.
func locked(d pack.Dial, doc any) bool {
	if d.Locked == "" {
		return false
	}
	at := "." + cmp.Or(d.Each, d.At)
	return slices.ContainsFunc(every(doc, d.Locked), func(path string) bool { return strings.HasSuffix(at, "."+path) })
}

// rows puts the settings that share a row together.
func rows(a app, knobs []knob) []SpeedRow {
	var list []SpeedRow
	for i, k := range knobs {
		name := k.setting.On()
		if slices.ContainsFunc(knobs[:i], func(b knob) bool { return b.setting.On() == name }) {
			continue
		}
		row := SpeedRow{Container: a.container.Name, Pack: a.pack.ID, App: a.name, Name: name, Wants: map[pack.Pace]string{}, Fits: slices.Clone(pack.Paces)}
		for _, pace := range pack.Paces {
			row.Wants[pace] = k.setting.Word(k.setting.Values[pace])
		}
		quiet, seen := true, true
		var now []string
		for _, other := range knobs[i:] {
			if other.setting.On() != name {
				continue
			}
			row.Fits = slices.DeleteFunc(row.Fits, func(pace pack.Pace) bool { return !other.fits(pace) })
			row.Why = cmp.Or(row.Why, other.why)
			quiet, seen = quiet && other.setting.Quiet, seen && other.seen
			if !slices.Contains(now, other.tuning.Was) {
				now = append(now, other.tuning.Was)
			}
		}
		if quiet && (!seen || len(row.Fits) == len(pack.Paces)) {
			continue
		}
		if seen {
			row.Now = strings.Join(now, ", ")
		}
		list = append(list, row)
	}
	return list
}

// To returns the steps that change every setting to a pace, if Croft can. An app
// that has to restart for that is in restart, by the name of its container.
func (s Speeds) To(pace pack.Pace) (steps []Step, restart []string) {
	for _, k := range s.knobs {
		if k.why != "" || !k.seen || k.fits(pace) {
			continue
		}
		value := k.setting.Values[pace]
		steps = append(steps, k.turn(value, k.setting.Word(value)))
		if name := k.app.container.Name; k.setting.Restart && !slices.Contains(restart, name) {
			restart = append(restart, name)
		}
	}
	return steps, restart
}

// turn is the step that gives a setting another value.
func (k knob) turn(value any, word string) Step {
	step, tuning := k.app.step(Tune), k.tuning
	tuning.To, tuning.Will = raw(value), word
	step.Tuning = &tuning
	return step
}

// mostConnections is more than any provider allows.
const mostConnections = 500

// Share returns the steps that share the connections of one provider between
// the apps that use it, equally. The first ones get what is left over.
func (s Speeds) Share(host string, connections int) ([]Step, error) {
	users := slices.DeleteFunc(slices.Clone(s.Providers), func(p Provider) bool { return p.Host != host })
	switch {
	case len(users) == 0:
		return nil, Refusal("Croft doesn't see that provider in your apps any more")
	case connections < 1 || connections > mostConnections:
		return nil, Refusal(fmt.Sprintf("a plan has between 1 and %d connections", mostConnections))
	case connections < len(users):
		return nil, Refusal(fmt.Sprintf("%d apps use this provider, so it needs at least that many connections", len(users)))
	}
	var fewer, more []Step
	for i, u := range users {
		n := connections / len(users)
		if i < connections%len(users) {
			n++
		}
		switch step := u.knob.turn(n, strconv.Itoa(n)); {
		case n == u.Connections:
		case u.Why != "":
			return nil, Refusal("Croft can't change the connections of " + u.App + ". " + u.Why)
		case n < u.Connections:
			fewer = append(fewer, step)
		default:
			more = append(more, step)
		}
	}
	// The provider refuses connections above its number, so the lower ones come first.
	return append(fewer, more...), nil
}
