package engine

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Stopped is the status of a step that a film didn't get past. That isn't
// always a fault. The film can be waiting for a yes, or still downloading.
const Stopped pack.Status = "stopped"

// A Journey is how far one film got on the way from a request to playback.
type Journey struct {
	// Film is the film's title and year. It is empty if Croft doesn't know which film is meant.
	Film string
	// Status is OK, Stopped or Unknown.
	Status pack.Status
	// Say is one plain answer to "why can't I watch this film?"
	Say string
	// Cause is the problem in the stack that explains it, if there is one.
	Cause *Result
	// Choices are the films that the title could mean, when there are several.
	Choices []string
	Steps   []Result
	// Stuck is the ID of the step that says why the film got no further. It is
	// empty if nothing stops the film, or if no app knows it.
	Stuck string
	// Apps are the apps in the stack.
	Apps []App
}

// Trace follows one film through the apps. It looks at the whole stack first,
// so that it can name a problem there as the cause. It never reads a film.
func Trace(ctx context.Context, cfg Config, title string) (Journey, error) {
	wanted, err := parseTitle(title)
	if err != nil {
		return Journey{}, err
	}
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Journey{}, err
	}
	questions := p.questions()
	for i := range questions {
		if questions[i].plays {
			questions[i].ask, questions[i].askWith = func(context.Context) answer { return answer{status: pack.Skipped, moot: true} }, nil
		}
	}
	results := ask(ctx, questions)
	p.hideKeys(results)
	t := tracer{planner: p, results: results, found: map[string][]film{}, silent: map[string]*answer{}}
	journey := t.trace(ctx, wanted)
	for _, a := range p.apps {
		journey.Apps = append(journey.Apps, a.shown())
	}
	return journey, ctx.Err() // The calls it cut short would look like faults.
}

type tracer struct {
	planner
	results []Result
	// found holds the films that each app gave, by container name, and silent
	// says why an app couldn't give them.
	found  map[string][]film
	silent map[string]*answer
}

// A film is what one or more apps say about the same film.
type film struct {
	// names holds every title. The first one is for people.
	names []string
	year  int
	id    string
	// entry is the film as the app returned it.
	entry any
}

func (f film) String() string {
	if f.year == 0 {
		return f.names[0]
	}
	return fmt.Sprintf("%s (%d)", f.names[0], f.year)
}

var withYear = regexp.MustCompile(`^(.*)\((\d{4})\)$`)

// parseTitle reads what a person typed, such as "A Film" or "A Film (1999)".
func parseTitle(title string) (film, error) {
	const longest = 200
	title = strings.TrimSpace(clean(title))
	year := 0
	if parts := withYear.FindStringSubmatch(title); parts != nil {
		title = strings.TrimSpace(parts[1])
		year, _ = strconv.Atoi(parts[2])
	}
	if plain(title) == "" || len(title) > longest {
		return film{}, Refusal(`give the title of one film, such as "A Film" or "A Film (1999)"`)
	}
	return film{names: []string{title}, year: year}, nil
}

// spelling makes a title with accents match one that was typed without them.
var spelling = strings.NewReplacer(
	"'", "", "’", "", "ß", "ss", "æ", "ae", "œ", "oe",
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ñ", "n", "ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
)

// plain reduces a title to its words, so that small differences don't matter.
func plain(title string) string {
	title = spelling.Replace(strings.ToLower(title))
	return strings.Join(strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ")
}

func (f film) shares(name string) bool {
	return slices.ContainsFunc(f.names, func(own string) bool { return plain(own) != "" && plain(own) == plain(name) })
}

// is reports whether f and g are the same film. Not every app knows the number,
// and two apps can differ by a year.
func (f film) is(g film) bool {
	if f.id != "" && g.id != "" {
		return f.id == g.id
	}
	near := f.year == 0 || g.year == 0 || max(f.year, g.year)-min(f.year, g.year) <= 1
	return near && slices.ContainsFunc(g.names, f.shares)
}

// fits reports whether f could be the film that a person asked for.
func (f film) fits(wanted film) bool {
	return (wanted.year == 0 || wanted.year == f.year) && slices.ContainsFunc(f.names, func(name string) bool {
		return strings.Contains(" "+plain(name)+" ", " "+plain(wanted.names[0])+" ")
	})
}

// A hop is one step of the journey.
type hop struct {
	Result
	app app
	// here means that the film got as far as this step.
	here bool
	// file means that the step is about the saved file.
	file bool
	// stop is the place in the pack's list of what stopped the film, and busy
	// means that it is about a download.
	stop int
	busy bool
	// after names the app's checks that can explain why the film stopped here.
	after []string
}

func (t tracer) trace(ctx context.Context, wanted film) Journey {
	apps := t.stages()
	films := t.search(ctx, apps, wanted)
	if len(films) > 1 {
		return choose(wanted, films)
	}
	name := ""
	label := "“" + wanted.String() + "”"
	if len(films) == 1 {
		name = shorten(clean(films[0]))
		label = name
	}
	var hops []hop
	for _, stage := range apps {
		var ways [][]hop
		for _, a := range stage {
			if len(films) == 1 {
				ways = append(ways, t.through(ctx, a, films[0], label))
			} else {
				ways = append(ways, []hop{t.absent(a, label)})
			}
		}
		// With two apps for one job, the one that got the film furthest counts, so it comes last.
		slices.SortStableFunc(ways, t.further)
		hops = append(hops, slices.Concat(ways...)...)
	}
	var steps []Result
	for _, h := range hops {
		steps = append(steps, h.Result)
	}
	t.hideKeys(steps)
	for i := range hops {
		hops[i].Result = steps[i]
	}
	journey := t.conclude(hops, label)
	journey.Film, journey.Steps = name, steps
	return journey
}

// further compares how far two apps for the same job got a film. A file counts
// for more than a download, and a download for more than a place in a list. If all
// that is equal, an app without a problem is the more likely one to get the film.
func (t tracer) further(a, b []hop) int {
	x, y := a[len(a)-1], b[len(b)-1]
	known := []pack.Status{pack.Unknown, Stopped, Blocked, pack.OK}
	rank := map[bool]int{true: 1}
	return cmp.Or(
		cmp.Compare(passed(a), passed(b)), cmp.Compare(len(a), len(b)),
		cmp.Compare(slices.Index(known, x.Status), slices.Index(known, y.Status)),
		rank[x.busy]-rank[y.busy], cmp.Compare(x.stop, y.stop),
		rank[t.explains(x) == nil]-rank[t.explains(y) == nil],
	)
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

// stages returns the apps that a film goes through, by job, from request to
// playback. Films go through a job if Croft can follow them in any app that does it.
func (t tracer) stages() [][]app {
	var stages [][]app
	for _, job := range pack.Jobs {
		if !slices.ContainsFunc(t.cfg.Packs, func(p pack.Pack) bool { return p.Job == job && p.Film != nil }) {
			continue
		}
		var stage []app
		for _, a := range t.apps {
			if a.pack.Job == job {
				stage = append(stage, a)
			}
		}
		if len(stage) > 0 {
			stages = append(stages, stage)
		}
	}
	return stages
}

// search finds the films that a person could mean. An app that knows only
// numbers has to look up each title elsewhere, so it comes in only when no other
// app has the film.
func (t tracer) search(ctx context.Context, stages [][]app, wanted film) []film {
	all := slices.Concat(stages...)
	var fitting []film
	for _, titled := range []bool{true, false} {
		for _, a := range all {
			if a.pack.Film == nil {
				t.silent[a.container.Name] = &answer{status: pack.Unknown, say: "Croft can't follow a film through " + a.name + " yet."}
				continue
			}
			if (a.pack.Film.About == nil) != titled || len(fitting) > 0 && !titled {
				continue
			}
			if titled {
				t.list(ctx, a, wanted.names[0], func(f film) bool { return f.fits(wanted) })
			} else {
				t.nameFilms(ctx, a, wanted)
			}
			fitting = append(fitting, t.found[a.container.Name]...)
		}
	}
	if exact := slices.DeleteFunc(slices.Clone(fitting), func(f film) bool { return !f.shares(wanted.names[0]) }); len(exact) > 0 {
		fitting = exact
	}
	var films []film
	for _, f := range fitting {
		i := slices.IndexFunc(films, f.is)
		if i < 0 {
			films = append(films, f)
			continue
		}
		films[i].names = slices.Concat(films[i].names, f.names)
		films[i].id = cmp.Or(films[i].id, f.id)
		films[i].year = cmp.Or(films[i].year, f.year)
	}
	return films
}

func choose(wanted film, films []film) Journey {
	const most = 20
	slices.SortStableFunc(films, func(a, b film) int { return cmp.Compare(a.year, b.year) })
	journey := Journey{Status: pack.Unknown, Say: fmt.Sprintf("“%s” can mean %d films. Say which one, with its year.", wanted, len(films))}
	for _, f := range films[:min(len(films), most)] {
		journey.Choices = append(journey.Choices, shorten(clean(f)))
	}
	if len(films) > most {
		journey.Say = fmt.Sprintf("“%s” can mean %d films. These are the oldest %d. Type more of the title.", wanted, len(films), most)
	}
	return journey
}

// list asks an app for its films, and remembers the ones that keep picks.
func (t tracer) list(ctx context.Context, a app, title string, keep func(film) bool) {
	name, how := a.container.Name, a.pack.Film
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
	var kept []film
	failed := t.clients[name].visit(ctx, a.pack.Calls[how.Call], map[string]any{"title": title}, how.Each, func(entry any) {
		f := film{id: numberIn(entry, *how), entry: entry}
		if how.About == nil {
			f = f.named(entry, *how)
		}
		if keep(f) {
			kept = append(kept, f)
		}
	})
	if failed != nil {
		t.silent[name] = t.clients[name].noList(failed)
		return
	}
	t.found[name] = kept
}

// numberIn returns the film's number in the catalogue that all the apps use, or "".
func numberIn(entry any, how pack.Film) string {
	for _, id := range every(entry, how.ID) {
		if number, ok := strings.CutPrefix(id, how.IDPrefix); ok {
			return number
		}
	}
	return ""
}

func (f film) named(entry any, how pack.Film) film {
	for _, at := range how.Titles {
		f.names = append(f.names, every(entry, at)...)
	}
	year := first(entry, how.Year)
	f.year, _ = strconv.Atoi(year[:min(4, len(year))])
	// A title that comes from a file's name often ends in the year.
	for i, name := range f.names {
		if parts := withYear.FindStringSubmatch(name); parts != nil && plain(parts[1]) != "" && parts[2] == strconv.Itoa(f.year) {
			f.names[i] = strings.TrimSpace(parts[1])
		}
	}
	return f
}

// nameFilms looks for a film in an app whose list has only numbers. Each title
// needs a call, so Croft looks at the newest few.
func (t tracer) nameFilms(ctx context.Context, a app, wanted film) {
	name, how := a.container.Name, a.pack.Film
	var open []any
	t.list(ctx, a, "", func(f film) bool {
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
		if f := (film{id: numberIn(entry, *how), entry: entry}).named(about, *how); len(f.names) > 0 && f.fits(wanted) {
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

// absent is the step for an app that doesn't have the film, or couldn't be asked.
func (t tracer) absent(a app, label string) hop {
	if silent := t.silent[a.container.Name]; silent != nil {
		return a.hop("film", *silent)
	}
	lacks := a.pack.Film.Lacks
	h := a.hop("film", answer{status: Stopped, say: sentence(lacks.Say, label)})
	h.after = lacks.After
	return h
}

func sentence(say, label string) string { return fill(say, map[string]any{"film": label}) }

// through says how far a film got in one app.
func (t tracer) through(ctx context.Context, a app, f film, label string) []hop {
	how, name := a.pack.Film, a.container.Name
	entry, ok := t.pick(a, f)
	if !ok && t.silent[name] == nil && how.About != nil && f.id == "" {
		return []hop{a.hop("film", answer{status: pack.Unknown, say: fmt.Sprintf("Croft can't look for %s in %s.", label, a.name),
			evidence: []string{a.name + " knows films by a number, and no other app gives the number of this one."}})}
	}
	if !ok && t.silent[name] == nil {
		entry, ok = t.lookAgain(ctx, a, f)
	}
	if !ok {
		h := t.absent(a, label)
		if h.Status == Stopped && how.About == nil {
			h.Evidence = append(h.Evidence, "Croft looked for that name. The film can be there under another one.")
		}
		return []hop{h}
	}
	file := ""
	if how.File != "" {
		file = first(entry, how.File)
	}
	if file == "" {
		h := t.stop(ctx, a, entry, label)
		h.here = h.Status != pack.Unknown
		return []hop{h}
	}
	has := a.hop("film", answer{status: pack.OK, say: sentence(how.Has, label)})
	has.here = true
	saved := a.hop("film-file", t.saved(ctx, a, file, label))
	saved.here, saved.file = saved.Status == pack.OK, true
	return []hop{has, saved}
}

// pick finds a film among the ones that an app gave earlier.
func (t tracer) pick(a app, f film) (any, bool) {
	found := t.found[a.container.Name]
	if i := slices.IndexFunc(found, f.is); i >= 0 {
		return found[i].entry, true
	}
	return nil, false
}

// lookAgain asks for a film by its own titles, which can differ from what the person typed.
func (t tracer) lookAgain(ctx context.Context, a app, f film) (any, bool) {
	const most = 3 // The title, the original one, and one more.
	call := a.pack.Calls[a.pack.Film.Call]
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

// stop finds out why a film that an app knows has no file yet.
func (t tracer) stop(ctx context.Context, a app, entry any, label string) hop {
	how, c := a.pack.Film, t.clients[a.container.Name]
	answers := map[string]any{} // Several stops can look at one answer.
	for i, s := range how.Stops {
		items := []any{entry}
		if s.Call != "" {
			doc, asked := answers[s.Call]
			if !asked {
				var failed *failure
				if doc, failed = c.askAbout(ctx, a.pack.Calls[s.Call], entry); failed != nil {
					return a.hop("film", *c.noList(failed))
				}
				answers[s.Call] = doc
			}
			var ok bool
			if items, ok = list(doc, s.Each); !ok {
				return a.hop("film", *a.confusing("The list of " + s.Call + " wasn't there."))
			}
		}
		for _, item := range items {
			switch all(s.Only, item) {
			case missing:
				return a.hop("film", *a.confusing("A value that says how far the film is wasn't there."))
			case yes:
				h := a.hop("film", answer{status: Stopped, say: sentence(s.Say, label)})
				h.after, h.stop, h.busy = s.After, i, s.Call != ""
				for _, text := range every(item, s.Quote) {
					h.Evidence = append(h.Evidence, a.name+" says: "+clean(text))
				}
				return h
			}
		}
	}
	if how.File != "" {
		return a.hop("film", *a.confusing("It doesn't say where the file is, or why there is none."))
	}
	return a.hop("film", answer{status: pack.OK, say: sentence(how.Has, label)})
}

// saved finds out whether a's container can still get to a film's file. It
// doesn't look inside a mount, because that could cost money.
func (t tracer) saved(ctx context.Context, a app, file, label string) answer {
	place, lost := t.follow(ctx, a, file)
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
// the film reached. An earlier step can look bad without mattering, such as a
// film that nobody requested but that is there anyway.
func (t tracer) conclude(hops []hop, label string) Journey {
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
	// others adds the apps that lack the film too, and the ones that could know more than h's app.
	others := func(h hop) string {
		say := ""
		for _, other := range hops {
			later := slices.Index(pack.Jobs, other.app.pack.Job) >= slices.Index(pack.Jobs, h.app.pack.Job)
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
	if h := is(Blocked, anything); h != nil {
		cause := t.result(h.BlockedBy)
		then := "Croft can't follow " + label + " any further."
		if h.file {
			then = h.App + " can't open " + label + "."
		}
		return Journey{Status: Stopped, Say: strings.TrimSuffix(cause.Say, ".") + ", so " + then + others(*h), Cause: &cause, Stuck: h.ID}
	}
	unknown := is(pack.Unknown, func(h hop) bool { return !h.file })
	stopped := is(Stopped, anything)
	if unknown == nil && stopped == nil {
		unknown = is(pack.Unknown, anything)
	}
	switch {
	case len(hops) == 0:
		return Journey{Status: pack.Unknown, Say: "Croft knows no app here that it can follow a film through."}
	case unknown != nil:
		return Journey{Status: pack.Unknown, Say: "Croft can't tell where " + label + " stopped. " + unknown.Say + others(*unknown), Stuck: unknown.ID}
	case stopped == nil && rest[0].app.pack.Job != pack.MediaServer:
		return Journey{Status: pack.Unknown, Say: "Croft can't follow " + label + " any further, because it doesn't know the media server here."}
	case stopped == nil:
		return Journey{Status: pack.OK, Say: "Nothing that Croft checked stops " + label + " from playing in " + rest[0].App + "."}
	case last < 0:
		return Journey{Status: Stopped, Say: "Croft found no film called " + label + " in " + names(hops) + "."}
	}
	// Of two apps that lack the film, only one may have a problem that explains it.
	if h := is(Stopped, func(h hop) bool { return h.app.pack.Job == stopped.app.pack.Job && t.explains(h) != nil }); h != nil {
		stopped = h
	}
	if cause := t.explains(*stopped); cause != nil {
		return Journey{Status: Stopped, Say: stopped.Say + " The likely cause: " + cause.Say + others(*stopped), Cause: cause, Stuck: stopped.ID}
	}
	return Journey{Status: Stopped, Say: stopped.Say + others(*stopped), Stuck: stopped.ID}
}

// explains returns the problem in the stack that can be why a film stopped here.
func (t tracer) explains(h hop) *Result {
	for _, check := range h.after {
		for _, r := range t.results {
			if r.ID != h.app.id(check) && !strings.HasPrefix(r.ID, h.app.id(check)+"@") {
				continue // An app has a result of its own for each mount and each other app.
			}
			if id := causeOf(r); id != "" {
				cause := t.result(id)
				return &cause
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
	if len(apps) == 1 {
		return apps[0]
	}
	return strings.Join(apps[:len(apps)-1], ", ") + " or " + apps[len(apps)-1]
}
