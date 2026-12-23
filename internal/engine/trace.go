package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Stopped is the status of a step that an item didn't get past. That isn't
// always a fault. A film can be waiting for a yes, or still downloading.
const Stopped pack.Status = "stopped"

// mostParts is how many missing parts Croft names.
const mostParts = 20

// A Journey is how far one item got on the way from a request to playback.
type Journey struct {
	// Kind and Title say which item it is. They are empty if Croft doesn't know
	// which one is meant.
	Kind  pack.Kind
	Title string
	// Status is OK, Stopped or Unknown.
	Status pack.Status
	// State says more about where it stopped. It is empty unless an app gave a reason.
	State pack.State
	// Say is one plain answer to "why can't I watch this?"
	Say string
	// Cause is the problem in the stack that explains it, if there is one.
	Cause *Result
	// Choices are the items that the title could mean, when there are several.
	Choices []Choice
	Steps   []Result
	// Stuck is the ID of the step that says why the item got no further. It is
	// empty if nothing stops the item, or if no app knows it.
	Stuck string
	// Download is set if the item stopped while something downloads it.
	Download *Download
	// Search names the item for SearchFor, if a new search can help it. Croft
	// never searches by itself.
	Search string
	// Parts is set for an item that has parts, such as a series, if an app
	// counts them.
	Parts *Tally
	// Apps are the apps in the stack.
	Apps []App
}

// A Choice is one item that a title could mean.
type Choice struct {
	Kind  pack.Kind
	Title string
}

// A Download is where an item is while it isn't in the library yet.
type Download struct {
	// Container has the download client. It is empty if Croft doesn't know which one it is.
	Container string
	// Say is a few words, such as "Downloading, 40%".
	Say string
}

// A Tally says how many parts of an item are here, such as the episodes of a
// series, and which ones are missing.
type Tally struct {
	// Word is what to call the parts that Wanted counts.
	Word         string
	Wanted, Here int
	// Missing has the newest ones. It is shorter than the number of missing
	// parts if there are too many, or if Croft can't name them.
	Missing []Part
}

// A Part is one missing part of an item.
type Part struct {
	Name  string
	State pack.State
	// Say is a few words, such as "Nothing found yet".
	Say string
}

// Trace follows one item through the apps. Without a kind, it looks for the
// title among all kinds. It looks at the whole stack first, so that it can name
// a problem there as the cause. It never reads a film.
func Trace(ctx context.Context, cfg Config, kind pack.Kind, title string) (Journey, error) {
	wanted, err := parseTitle(title)
	if err != nil {
		return Journey{}, err
	}
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Journey{}, err
	}
	kinds := []pack.Kind{kind}
	if kind == "" {
		kinds = p.kinds()
	}
	questions := p.questions()
	for i := range questions {
		if questions[i].plays {
			questions[i].ask, questions[i].askWith = func(context.Context) answer { return answer{status: pack.Skipped, moot: true} }, nil
		}
	}
	results := ask(ctx, questions)
	p.hideKeys(results)
	journey := tracer{planner: p, results: results}.trace(ctx, kinds, wanted)
	for _, a := range p.apps {
		journey.Apps = append(journey.Apps, a.shown())
	}
	return journey, ctx.Err() // The calls it cut short would look like faults.
}

// kinds returns the kinds that an app here finds. Without such an app, it
// returns the kinds that any app here knows.
func (p planner) kinds() []pack.Kind {
	var finds, known []pack.Kind
	for _, k := range pack.Kinds {
		for _, a := range p.apps {
			if a.pack.Follows(k) == nil {
				continue
			}
			if !slices.Contains(known, k) {
				known = append(known, k)
			}
			if a.pack.Job.Finds() && !slices.Contains(finds, k) {
				finds = append(finds, k)
			}
		}
	}
	if len(finds) > 0 {
		return finds
	}
	return known
}

// A tracer follows items of one kind.
type tracer struct {
	planner
	kind    pack.Kind
	results []Result
	// found holds the items that each app gave, by container name, and silent
	// says why an app couldn't give them.
	found  map[string][]item
	silent map[string]*answer
}

func (t tracer) how(a app) *pack.Follow { return a.pack.Follows(t.kind) }

// A hop is one step of the journey.
type hop struct {
	Result
	app app
	// here means that the item got as far as this step.
	here bool
	// file means that the step is about the saved file.
	file bool
	// stop is the place in the pack's list of what stopped the item, and busy
	// means that it is about a download.
	stop  int
	busy  bool
	state pack.State
	// after names the app's checks that can explain why the item stopped here.
	after []string
	// tally counts the parts, for an item that has some.
	tally    *Tally
	download *Download
	// search names the item for SearchFor, if a new search can help it.
	search string
}

// A match is an item that a person could mean, and the tracer that found it.
type match struct {
	item
	by tracer
}

func (t tracer) trace(ctx context.Context, kinds []pack.Kind, wanted item) Journey {
	var tracers []tracer
	for _, k := range kinds {
		tracers = append(tracers, tracer{planner: t.planner, results: t.results, kind: k, found: map[string][]item{}, silent: map[string]*answer{}})
	}
	matches := search(ctx, tracers, wanted)
	if len(matches) > 1 {
		return t.choose(wanted, matches)
	}
	if len(matches) == 1 {
		return matches[0].by.journey(ctx, matches[0].item)
	}
	label := "“" + wanted.String() + "”"
	// An app that knows several kinds says only once that it has nothing.
	var hops []hop
	for _, one := range tracers {
		for _, h := range one.nowhere(label) {
			if !slices.ContainsFunc(hops, func(other hop) bool { return other.Container == h.Container }) {
				hops = append(hops, h)
			}
		}
	}
	slices.SortStableFunc(hops, func(a, b hop) int { return a.app.pack.Job.Stage() - b.app.pack.Job.Stage() })
	if len(kinds) == 1 {
		t.kind = kinds[0]
	}
	journey := t.conclude(t.hide(hops), label)
	for _, h := range hops {
		journey.Steps = append(journey.Steps, h.Result)
	}
	return journey
}

// nowhere returns the steps for an item that no app has.
func (t tracer) nowhere(label string) []hop {
	var hops []hop
	for _, stage := range t.stages() {
		for _, a := range stage {
			hops = append(hops, t.absent(a, label))
		}
	}
	return hops
}

// journey follows one item that Croft knows.
func (t tracer) journey(ctx context.Context, f item) Journey {
	label := t.label(f)
	var hops []hop
	for _, stage := range t.stages() {
		var ways [][]hop
		for _, a := range stage {
			ways = append(ways, t.through(ctx, a, f, label))
		}
		// With two apps for one job, the one that got the item furthest counts, so it comes last.
		slices.SortStableFunc(ways, t.further)
		hops = append(hops, slices.Concat(ways...)...)
	}
	hops = t.hide(hops)
	journey := t.conclude(hops, label)
	journey.Kind, journey.Title = t.kind, label
	for _, h := range hops {
		journey.Steps = append(journey.Steps, h.Result)
		if h.tally != nil && h.app.pack.Job.Finds() {
			journey.Parts = h.tally // The last one is of the app that got furthest.
		}
	}
	return journey
}

// label is what to call an item. Its name comes from other people.
func (t tracer) label(f item) string { return shorten(t.hider()(clean(f))) }

// hide takes the keys out of everything that a person will read.
func (t tracer) hide(hops []hop) []hop {
	var steps []Result
	for _, h := range hops {
		steps = append(steps, h.Result)
	}
	t.hideKeys(steps)
	hide := t.hider()
	for i := range hops {
		hops[i].Result = steps[i]
		if tally := hops[i].tally; tally != nil {
			for j, p := range tally.Missing {
				tally.Missing[j].Name = shorten(hide(p.Name))
			}
		}
	}
	return hops
}

// further compares how far two apps for the same job got an item. A file counts
// for more than a download, and a download for more than a place in a list. If all
// that is equal, an app without a problem is the more likely one to get the item.
func (t tracer) further(a, b []hop) int {
	x, y := a[len(a)-1], b[len(b)-1]
	known := []pack.Status{pack.Unknown, Stopped, Blocked, pack.OK}
	rank := map[bool]int{true: 1}
	return cmp.Or(
		cmp.Compare(passed(a), passed(b)), cmp.Compare(len(a), len(b)), cmp.Compare(x.partsHere(), y.partsHere()),
		cmp.Compare(slices.Index(known, x.Status), slices.Index(known, y.Status)),
		rank[x.busy]-rank[y.busy], cmp.Compare(x.stop, y.stop),
		rank[t.explains(x) == nil]-rank[t.explains(y) == nil],
	)
}

func (h hop) partsHere() int {
	if h.tally == nil {
		return 0
	}
	return h.tally.Here
}

func passed(hops []hop) int {
	count := 0
	for _, h := range hops {
		if h.here {
			count++
		}
	}
	return count
}

// stages returns the apps that an item goes through, from request to playback.
// Items go through a job if Croft can follow them in any app that does it.
func (p planner) stagesOf(kind pack.Kind) [][]app {
	var stages [][]app
	for _, jobs := range pack.Stages {
		var stage []app
		for _, a := range p.apps {
			known := func(other pack.Pack) bool { return other.Job == a.pack.Job && other.Follows(kind) != nil }
			if slices.Contains(jobs, a.pack.Job) && slices.ContainsFunc(p.cfg.Packs, known) {
				stage = append(stage, a)
			}
		}
		if len(stage) > 0 {
			stages = append(stages, stage)
		}
	}
	return stages
}

func (t tracer) stages() [][]app { return t.stagesOf(t.kind) }

// search finds the items that a person could mean. An app that knows only
// numbers has to look up each title elsewhere, so it comes in only when no other
// app has the item.
func search(ctx context.Context, tracers []tracer, wanted item) []match {
	var fitting []match
	for _, titled := range []bool{true, false} {
		for _, t := range tracers {
			for _, f := range t.look(ctx, wanted, titled) {
				fitting = append(fitting, match{f, t})
			}
		}
		if len(fitting) > 0 {
			break
		}
	}
	if exact := slices.DeleteFunc(slices.Clone(fitting), func(m match) bool { return !m.called(wanted.names[0]) }); len(exact) > 0 {
		fitting = exact
	}
	var matches []match
	for _, m := range fitting {
		i := slices.IndexFunc(matches, func(other match) bool { return other.by.kind == m.by.kind && other.is(m.item) })
		if i < 0 {
			matches = append(matches, m)
			continue
		}
		matches[i].item = matches[i].merge(m.item)
	}
	return matches
}

// look asks the apps whose list has titles, or else the ones whose list has only numbers.
func (t tracer) look(ctx context.Context, wanted item, titled bool) []item {
	var fitting []item
	for _, a := range slices.Concat(t.stages()...) {
		switch how := t.how(a); {
		case how == nil:
			t.silent[a.container.Name] = &answer{status: pack.Unknown, say: cantFollow(t.kind, a)}
			continue
		case (how.About == nil) != titled:
			continue
		case titled:
			t.list(ctx, a, wanted.names[0], func(f item) bool { return f.fits(wanted) })
		default:
			t.nameItems(ctx, a, wanted)
		}
		fitting = append(fitting, t.found[a.container.Name]...)
	}
	return fitting
}

func cantFollow(kind pack.Kind, a app) string {
	return "Croft can't follow " + aOrAn(kind.One()) + " through " + a.name + " yet."
}

func aOrAn(word string) string {
	if strings.ContainsAny(word[:1], "aeiou") {
		return "an " + word
	}
	return "a " + word
}

func (t tracer) choose(wanted item, matches []match) Journey {
	const most = 20
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(a.year, b.year) })
	what, which := matches[0].by.kind.One()+"s", "with its year"
	named := map[string]int{}
	key := func(m match) string { return string(m.by.kind) + " " + plain(m.String()) }
	for _, m := range matches {
		named[key(m)]++
	}
	var twice bool
	for i, m := range matches {
		if named[key(m)] > 1 && m.item.by != "" {
			matches[i].item, which = m.apart(), "with its maker"
		}
		if m.by.kind != matches[0].by.kind {
			what = "titles"
		}
		twice = twice || i > 0 && m.by.kind != matches[i-1].by.kind && m.String() == matches[i-1].String()
	}
	if twice {
		which = "and of which kind"
	}
	journey := Journey{Status: pack.Unknown, Say: fmt.Sprintf("“%s” can mean %d %s. Say which one, %s.", wanted, len(matches), what, which)}
	for _, m := range matches[:min(len(matches), most)] {
		journey.Choices = append(journey.Choices, Choice{Kind: m.by.kind, Title: t.label(m.item)})
	}
	if len(matches) > most {
		journey.Say = fmt.Sprintf("“%s” can mean %d %s. These are the oldest %d. Type more of the title.", wanted, len(matches), what, most)
	}
	return journey
}

// list asks an app for its items, and remembers the ones that keep picks.
func (t tracer) list(ctx context.Context, a app, title string, keep func(item) bool) {
	name, how := a.container.Name, t.how(a)
	ids := []string{a.id("running")}
	if len(a.pack.Checks) > 0 {
		ids = append(ids, a.id(a.pack.Checks[0].ID))
	}
	for _, id := range ids {
		if cause := causeOf(t.result(id)); cause != "" {
			down := blocked(cause)
			t.silent[name] = &down
			return
		}
	}
	var kept []item
	failed := t.clients[name].visit(ctx, a.pack.Calls[how.Call], map[string]any{"title": title}, how.Each, func(entry any) {
		if f := read(entry, how); keep(f) {
			kept = append(kept, f)
		}
	})
	if failed != nil {
		t.silent[name] = t.clients[name].noList(failed)
		return
	}
	t.found[name] = kept
}

// nameItems looks for an item in an app whose list has only numbers. Each title
// needs a call, so Croft looks at the newest few.
func (t tracer) nameItems(ctx context.Context, a app, wanted item) {
	name, how := a.container.Name, t.how(a)
	var open []any
	t.list(ctx, a, "", func(f item) bool {
		if all(how.About.Only, f.entry) == yes {
			open = append(open, f.entry)
		}
		return false
	})
	if t.silent[name] != nil {
		return
	}
	for _, entry := range open[:min(len(open), newest)] {
		about, failed := t.clients[name].askAbout(ctx, a.pack.Calls[how.About.Call], entry)
		if failed != nil {
			t.silent[name] = t.clients[name].noList(failed)
			return
		}
		if f := read(entry, how).named(about, how); len(f.names) > 0 && f.fits(wanted) {
			t.found[name] = append(t.found[name], f)
		}
	}
	if len(open) > newest && len(t.found[name]) == 0 {
		t.silent[name] = &answer{status: pack.Unknown, say: a.name + " has too many entries for Croft to look at each one.", evidence: []string{fmt.Sprintf("Croft looked at the newest %d of %d.", newest, len(open))}}
	}
}

// result returns an earlier result. It is empty if there is none.
func (t tracer) result(id string) Result {
	if i := slices.IndexFunc(t.results, func(r Result) bool { return r.ID == id && !r.moot }); i >= 0 {
		return t.results[i]
	}
	return Result{}
}

func (a app) hop(check string, found answer) hop {
	return hop{app: a, Result: Result{ID: a.id(check), Container: a.container.Name, App: a.name, Status: found.status, Say: found.say, Evidence: found.evidence, Fix: found.fix, BlockedBy: found.blockedBy}}
}

// absent is the step for an app that doesn't have the item, or couldn't be asked.
func (t tracer) absent(a app, label string) hop {
	if silent := t.silent[a.container.Name]; silent != nil {
		return a.hop(string(t.kind), *silent)
	}
	lacks := t.how(a).Lacks
	h := a.hop(string(t.kind), answer{status: Stopped, say: sentence(lacks.Say, label)})
	h.after = lacks.After
	return h
}

func sentence(say, label string) string { return fill(say, map[string]any{"item": label}) }

// through says how far an item got in one app.
func (t tracer) through(ctx context.Context, a app, f item, label string) []hop {
	how, name := t.how(a), a.container.Name
	entry, ok := t.pick(a, f)
	if !ok && t.silent[name] == nil && how.About != nil && !f.hasNumber(how) {
		return []hop{t.hop(a, answer{status: pack.Unknown, say: fmt.Sprintf("Croft can't look for %s in %s.", label, a.name),
			evidence: []string{fmt.Sprintf("%s knows %ss by a number, and no other app gives the number of this one.", a.name, t.kind.One())}})}
	}
	if !ok && t.silent[name] == nil {
		entry, ok = t.lookAgain(ctx, a, f)
	}
	if !ok {
		h := t.absent(a, label)
		if h.Status == Stopped && how.About == nil {
			h.Evidence = append(h.Evidence, fmt.Sprintf("Croft looked for that name. The %s can be there under another one.", t.kind.One()))
		}
		return []hop{h}
	}
	var downloads map[string][]any
	file := textAt(entry, how.File)
	if id := queueID(how, entry); id != "" && file == "" {
		var failed *failure
		if downloads, failed = t.clients[name].queue(ctx, how, id); failed != nil {
			return []hop{t.hop(a, *t.clients[name].noList(failed))}
		}
	}
	own := slices.Concat(slices.Collect(maps.Values(downloads))...)
	if how.Parts != nil {
		return t.assemble(ctx, a, entry, own, label)
	}
	has := t.hop(a, answer{status: pack.OK, say: sentence(how.Has, label)})
	has.here = true
	switch {
	case file != "":
		return []hop{has, t.fileHop(ctx, a, file, label)}
	case how.Got != nil && test(how.Got, entry) == yes:
		return []hop{has}
	}
	s, v := stand(how, entry, own)
	switch {
	case v == yes:
		h := t.stopHop(ctx, a, s, label)
		h.search = a.searchFor(how, entry, s)
		return []hop{h}
	case v == missing:
		return []hop{t.hop(a, *a.confusing("A value that says how far it is wasn't there."))}
	case how.File != "" || how.Got != nil:
		return []hop{t.hop(a, *a.confusing("It doesn't say where the file is, or why there is none."))}
	}
	return []hop{has}
}

func (t tracer) hop(a app, found answer) hop { return a.hop(string(t.kind), found) }

func (t tracer) fileHop(ctx context.Context, a app, file, label string) hop {
	h := a.hop(string(t.kind)+"-file", t.saved(ctx, a, file, label))
	h.here, h.file = h.Status == pack.OK, true
	return h
}

// stopHop is the step for an item that an app knows and that got no further.
func (t tracer) stopHop(ctx context.Context, a app, s standing, label string) hop {
	h := t.hop(a, answer{status: Stopped, say: sentence(s.Say, label)})
	h.here, h.after, h.stop, h.busy, h.state = true, s.After, s.at, s.Queued, s.State
	for _, text := range every(s.entry, s.Quote) {
		if s.Quote != "" {
			h.Evidence = append(h.Evidence, a.name+" says: "+clean(text))
		}
	}
	if s.Queued {
		q := t.how(a).Queue
		h.download = &Download{Container: t.clientOf(ctx, a, textAt(s.entry, q.Client)), Say: s.short(q)}
	}
	return h
}

// clientOf finds the container with the download client that a calls name. It is
// empty if Croft can't tell.
func (t tracer) clientOf(ctx context.Context, a app, name string) string {
	for _, l := range a.pack.Links {
		if l.Job != pack.DownloadClient || name == "" {
			continue
		}
		all, _ := t.connections(ctx, a, l)
		for _, c := range all {
			if c.name != name {
				continue
			}
			for _, b := range t.peers(a, l) {
				if t.leadsTo(t.route(a.container, c.host, c.port), b) {
					return b.container.Name
				}
			}
		}
	}
	return ""
}

// assemble says how far an item with parts got in one app.
func (t tracer) assemble(ctx context.Context, a app, entry any, downloads []any, label string) []hop {
	how := t.how(a)
	sum, v := tallied(how, entry, downloads)
	if v != yes {
		return []hop{t.hop(a, *a.confusing("It doesn't say how many parts are here, or why the others aren't."))}
	}
	var newest *part
	var trouble []string
	if how.Parts.List != nil {
		named, last, failed := t.partsOf(ctx, a, entry, downloads)
		if failed != nil {
			trouble = []string{fmt.Sprintf("Croft can't name the %s. %s", how.Parts.Many, t.clients[a.container.Name].noList(failed).say)}
		} else {
			sum, newest = named, last
		}
	}
	shown := &Tally{Word: how.Parts.Word(sum.wanted), Wanted: sum.wanted, Here: sum.here}
	if sum.missing() == 0 && sum.here == 0 {
		s, v := stand(how, entry, downloads)
		if v != yes {
			return []hop{t.hop(a, *a.confusing("It doesn't say why nothing is here."))}
		}
		return []hop{t.stopHop(ctx, a, s, label)}
	}
	if sum.missing() == 0 {
		has := t.hop(a, answer{status: pack.OK, say: sentence(how.Has, label), evidence: trouble})
		has.here, has.tally = true, shown
		if newest == nil || newest.file == "" {
			return []hop{has}
		}
		saved := t.fileHop(ctx, a, newest.file, newest.name+" of "+label)
		saved.Evidence = append(saved.Evidence, fmt.Sprintf("Croft looked at the newest %s that is here, %s.", how.Parts.One, newest.name))
		return []hop{has, saved}
	}
	for _, s := range sum.late[:min(len(sum.late), mostParts)] {
		if s.name != "" {
			shown.Missing = append(shown.Missing, Part{Name: s.name, State: s.State, Say: s.short(how.Queue)})
		}
	}
	worst := sum.worst()
	about := cmp.Or(worst.name, label)
	if sum.here == 0 && sum.alike() {
		about = label
	}
	h := t.stopHop(ctx, a, worst.standing, about)
	h.search = a.searchFor(how, entry, worst.standing)
	if h.tally = shown; sum.here > 0 || !sum.alike() {
		are := map[bool]string{true: "is", false: "are"}[sum.missing() == 1]
		h.Say = fmt.Sprintf("%d of %d %s of %s %s missing. %s", sum.missing(), sum.wanted, shown.Word, label, are, h.Say)
	}
	if h.download != nil {
		h.download.Say = sum.say(how)
	}
	h.Evidence = append(h.Evidence, trouble...)
	return []hop{h}
}

// partsOf asks for the parts of an item by name. newest is the newest one that is here.
func (t tracer) partsOf(ctx context.Context, a app, entry any, downloads []any) (sum tally, newest *part, failed *failure) {
	how := t.how(a)
	list, failed := t.clients[a.container.Name].parts(ctx, how.Parts.List, entry)
	if failed != nil {
		return tally{}, nil, failed
	}
	odd := &failure{reason: "A value that says how far a part is wasn't there.", odd: true}
	looks := all(how.Parts.While, entry)
	if looks == missing {
		return tally{}, nil, odd
	}
	for _, p := range list {
		if p.here {
			if sum.here++; newest == nil {
				newest = &p
			}
			continue
		}
		if looks == no {
			continue
		}
		own := downloads
		if how.Queue != nil && how.Queue.Part != "" {
			own = slices.DeleteFunc(slices.Clone(downloads), func(d any) bool { return first(d, how.Queue.Part) != p.id })
		}
		s, v := stand(how, entry, own)
		if v != yes {
			return tally{}, nil, odd
		}
		sum.late = append(sum.late, group{standing: s, parts: 1, name: p.name})
	}
	sum.wanted = sum.here + len(sum.late)
	return sum, newest, nil
}

// pick finds an item among the ones that an app gave earlier. The first one
// counts, unless another one still waits for a yes. An app that finds items can
// list one twice, to read and to hear. Then the one that is still to come counts.
func (t tracer) pick(a app, f item) (any, bool) {
	var found any
	for _, g := range t.found[a.container.Name] {
		if !g.is(f) {
			continue
		}
		if s, v := stand(t.how(a), g.entry, nil); v == yes && s.State == pack.Approval {
			return g.entry, true
		}
		if found == nil || a.pack.Job.Finds() && matters(t.how(a), g.entry) > matters(t.how(a), found) {
			found = g.entry
		}
	}
	return found, found != nil
}

// matters ranks what somebody wants and lacks above what is here, and that above
// what nobody wants.
func matters(how *pack.Follow, entry any) int {
	switch {
	case hold(how, entry, nil).here:
		return 1
	case all(how.Only, entry) == no:
		return 0
	}
	return 2
}

// lookAgain asks for an item by its own titles, which can differ from what the person typed.
func (t tracer) lookAgain(ctx context.Context, a app, f item) (any, bool) {
	const most = 3 // The title, the original one, and one more.
	call := a.pack.Calls[t.how(a).Call]
	titles := slices.CompactFunc(slices.Clone(f.names), func(a, b string) bool { return plain(a) == plain(b) })
	titles = titles[:min(len(titles), most)]
	if !slices.Contains(slices.Collect(maps.Values(call.Query)), "{title}") {
		titles = titles[:1] // The answer is always the same.
	}
	for _, title := range titles {
		t.list(ctx, a, title, f.is)
		if entry, ok := t.pick(a, f); ok || t.silent[a.container.Name] != nil {
			return entry, ok
		}
	}
	return nil, false
}

// saved finds out whether a's container can still get to a file. It
// doesn't look inside a mount, because that could cost money.
func (t tracer) saved(ctx context.Context, a app, file, label string) answer {
	found := t.follow(ctx, a, file)
	place, lost := found.place, found.lost
	unsure := answer{status: pack.Unknown, say: "Croft can't tell whether " + a.name + " can open its file."}
	switch {
	case lost != "":
		return answer{
			status: Stopped, say: fmt.Sprintf("%s can't open %s, because its file is a link that leads nowhere.", a.name, label),
			evidence: []string{a.leadsNowhere(file, lost)}, fix: t.shareTargets(a),
		}
	case place == Disk:
		return answer{status: pack.OK, say: "Its file is on disk."}
	case place != "":
		for _, id := range []string{place + "/mount", a.id("sees-mount") + "@" + place} {
			r := t.result(id)
			if cause := causeOf(r); cause != "" {
				return blocked(cause)
			}
			if r.Status == pack.Unknown {
				unsure.evidence = []string{r.Say}
				return unsure
			}
		}
		return answer{status: pack.OK, say: "Its file is in the mount, and the mount works.", evidence: []string{"Croft didn't look for the file inside the mount, because that can cost you money."}}
	}
	if host, ok := a.hostPath(file); ok && !filesystem(t.table, host).FUSE() {
		if _, state := t.cfg.FirstLink(ctx, host); state == mounts.Missing {
			return answer{status: Stopped, say: fmt.Sprintf("%s has %s, but its file isn't there any more.", a.name, label), evidence: []string{"There is nothing at " + clean(host) + " on this machine."}}
		}
	}
	unsure.evidence = []string{"Croft can't follow " + clean(file) + " in container " + a.container.Name + " to where it is on this machine."}
	return unsure
}

// conclude turns the steps into one answer. What counts is the last step that
// the item reached. An earlier step can look bad without mattering, such as a
// film that nobody requested but that is there anyway.
func (t tracer) conclude(hops []hop, label string) Journey {
	if j, ok := t.unfinished(hops, label); ok {
		return j
	}
	last := -1
	for i, h := range hops {
		if h.here {
			last = i
		}
	}
	rest := hops[last+1:]
	if last >= 0 && (hops[last].Status == Stopped || len(rest) == 0) {
		rest = hops[last : last+1]
	}
	is := func(status pack.Status, about func(hop) bool) *hop {
		if i := slices.IndexFunc(rest, func(h hop) bool { return h.Status == status && about(h) }); i >= 0 {
			return &rest[i]
		}
		return nil
	}
	anything := func(hop) bool { return true }
	if h := is(Blocked, anything); h != nil {
		return t.blockedAt(*h, hops, label)
	}
	unknown := is(pack.Unknown, func(h hop) bool { return !h.file })
	stopped := is(Stopped, anything)
	if unknown == nil && stopped == nil {
		unknown = is(pack.Unknown, anything)
	}
	switch {
	case len(hops) == 0:
		return Journey{Status: pack.Unknown, Say: "Croft knows no app here that it can follow " + aOrAn(t.one()) + " through."}
	case unknown != nil:
		return Journey{Status: pack.Unknown, Say: "Croft can't tell where " + label + " stopped. " + unknown.Say + others(*unknown, hops), Stuck: unknown.ID}
	case stopped == nil && !rest[0].app.pack.Job.Shows():
		return Journey{Status: pack.Unknown, Say: "Croft can't follow " + label + " any further, because " + t.unseen()}
	case stopped == nil:
		return Journey{Status: pack.OK, Say: "Nothing that Croft checked stops " + label + " from playing in " + rest[0].App + "."}
	case last < 0 && t.kind == "":
		return Journey{Status: Stopped, Say: "Croft found nothing called " + label + " in " + names(hops) + "."}
	case last < 0:
		return Journey{Status: Stopped, Say: "Croft found no " + t.one() + " called " + label + " in " + names(hops) + "."}
	}
	// Of two apps that lack the item, only one may have a problem that explains it.
	if h := is(Stopped, func(h hop) bool { return h.app.pack.Job == stopped.app.pack.Job && t.explains(h) != nil }); h != nil {
		stopped = h
	}
	return t.stoppedAt(*stopped, hops)
}

// unseen says why Croft can't look for an item that an app here saved.
func (t tracer) unseen() string {
	var shows []string
	for _, a := range t.apps {
		if kind := a.pack.Job.Kind(); a.pack.Job.Shows() && (kind == "" || kind == t.kind) {
			shows = append(shows, a.name)
		}
	}
	switch {
	case len(shows) > 0:
		return "it can't look for " + t.kind.One() + "s in " + either(shows) + "."
	case t.kind == pack.TV || t.kind == pack.Film:
		return "it doesn't know the media server here."
	}
	return "it doesn't know the app that would show it here."
}

func (t tracer) one() string {
	if t.kind == "" {
		return "title"
	}
	return t.kind.One()
}

// unfinished finds what is wrong with an item that has parts, although some of
// it is there. A media server that has the series says nothing about the
// episodes that are missing.
func (t tracer) unfinished(hops []hop, label string) (Journey, bool) {
	var finder *hop
	parts := ""
	for i, h := range hops {
		if how := h.app.pack.Follows(t.kind); how != nil && how.Parts != nil && h.app.pack.Job.Finds() {
			parts = how.Parts.Many
			finder = &hops[i] // The one that got it furthest comes last.
		}
	}
	if finder == nil {
		return Journey{}, false
	}
	if i := slices.IndexFunc(hops, func(h hop) bool { return h.state == pack.Approval }); i >= 0 {
		return t.stoppedAt(hops[i], hops), true
	}
	shown := slices.IndexFunc(hops, func(h hop) bool { return h.app.pack.Job.Shows() && h.here })
	switch {
	case finder.here && finder.Status == Stopped:
		return t.stoppedAt(*finder, hops), true
	case shown < 0 || slices.ContainsFunc(hops, func(h hop) bool { return h.file && h.app.pack.Job.Shows() }):
		return Journey{}, false
	case finder.file && finder.Status == Blocked:
		return t.blockedAt(*finder, hops, label), true
	case finder.file && finder.Status == Stopped:
		return t.stoppedAt(*finder, hops), true
	case !finder.file && finder.Status != pack.OK && finder.Status != Stopped:
		return Journey{Status: pack.Unknown, Stuck: finder.ID,
			Say: fmt.Sprintf("%s has %s, but Croft couldn't ask %s whether %s are missing.", hops[shown].App, label, finder.App, parts)}, true
	}
	return Journey{}, false
}

func (t tracer) blockedAt(h hop, hops []hop, label string) Journey {
	cause := t.result(h.BlockedBy)
	if cause.Loading {
		return Journey{Status: pack.Unknown, Say: "Croft can't tell where " + label + " stopped. " + cause.Say + others(h, hops), Stuck: h.ID}
	}
	then := "Croft can't follow " + label + " any further."
	if h.file {
		then = h.App + " can't open " + label + "."
	}
	return Journey{Status: Stopped, Say: strings.TrimSuffix(cause.Say, ".") + ", so " + then + others(h, hops), Cause: &cause, Stuck: h.ID}
}

func (t tracer) stoppedAt(h hop, hops []hop) Journey {
	j := Journey{Status: Stopped, State: h.state, Say: h.Say, Stuck: h.ID, Download: h.download, Search: h.search}
	if j.Cause = t.explains(h); j.Cause != nil {
		j.Say += " The likely cause: " + j.Cause.Say
	}
	j.Say += others(h, hops)
	return j
}

// others adds the apps that lack the item too, and the ones that could know more than h's app.
func others(h hop, hops []hop) string {
	say := ""
	for _, other := range hops {
		later := other.app.pack.Job.Stage() >= h.app.pack.Job.Stage()
		switch {
		case !later || other.Container == h.Container:
		case h.Status == Stopped && !h.here && other.Status == Stopped && !other.here && other.app.pack.Job == h.app.pack.Job && !strings.Contains(h.Say+say, other.Say):
			say += " " + other.Say
		case other.file && other.Status == pack.Unknown:
			say += " " + other.Say
		case !other.file && (other.Status == pack.Unknown || other.Status == Blocked):
			say += " Croft couldn't ask " + other.App + "."
		}
	}
	return say
}

// explains returns the problem in the stack that can be why an item stopped here.
func (t tracer) explains(h hop) *Result {
	for _, check := range h.after {
		for _, r := range t.results {
			if r.ID != h.app.id(check) && !strings.HasPrefix(r.ID, h.app.id(check)+"@") {
				continue // An app has a result of its own for each mount and each other app.
			}
			if id := causeOf(r); id != "" {
				if cause := t.result(id); !cause.Loading {
					return &cause
				}
			}
		}
	}
	return nil
}

func names(hops []hop) string {
	var apps []string
	for _, h := range hops {
		if !slices.Contains(apps, h.App) {
			apps = append(apps, h.App)
		}
	}
	return either(apps)
}

func either(apps []string) string {
	if len(apps) == 1 {
		return apps[0]
	}
	return strings.Join(apps[:len(apps)-1], ", ") + " or " + apps[len(apps)-1]
}
