package engine

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/pack"
)

// mostListed is how many items of each kind Croft lists.
const mostListed = 500

// The states of a listed item that aren't a stop in a pack.
const (
	// Arrived means that Croft saw the item in an app that shows it.
	Arrived pack.State = "arrived"
	// Unsure means that an app didn't say.
	Unsure pack.State = "unsure"
)

// A List is everything that the apps know that somebody wants.
type List struct {
	// Kinds are the ones that an app here finds.
	Kinds []pack.Kind
	Items []Listed
	// Unnamed counts requests that no other app knows. Their names would take a
	// call each, to a server on the internet.
	Unnamed []Unnamed
	// Why has a sentence for each app that couldn't say what it has.
	Why []string
}

// A Listed item is one film, series, album or book.
type Listed struct {
	Kind  pack.Kind
	Title string
	Year  int
	// Added is zero if the app doesn't say.
	Added time.Time
	State pack.State
	// Say is a few words, such as "2 episodes missing".
	Say string
	// Waiting means that some of it is still to come.
	Waiting bool
	Stops   []Point
}

// A Point is one stop in the short track of a listed item. State is empty for a
// stop that the item hasn't reached.
type Point struct {
	At    Milestone
	State pack.State
	// App is the name of the app that shows the item.
	App string
}

// A Milestone is a place on the way from a request to playback.
type Milestone string

// The milestones, in order.
const (
	Asked   Milestone = "asked"
	Found   Milestone = "found"
	Fetched Milestone = "fetched"
	Saved   Milestone = "saved"
	Shown   Milestone = "shown"
)

// Unnamed is a number of requests for which Croft has only numbers.
type Unnamed struct {
	Kind  pack.Kind
	Count int
	State pack.State
	Say   string
	App   App
}

// Requests lists what somebody asked for, with the newest first and what has
// arrived at the end. It makes a fixed number of calls to each app, however
// many items there are.
func Requests(ctx context.Context, cfg Config) (List, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return List{}, err
	}
	for _, a := range p.apps {
		if a.pack.API != nil {
			p.clients[a.container.Name] = p.newClient(a)
		}
	}
	list := List{}
	var shelves []*shelf
	for _, k := range p.kinds() {
		if !slices.ContainsFunc(p.apps, func(a app) bool { return a.pack.Job.Finds() && a.pack.Follows(k) != nil }) {
			continue
		}
		list.Kinds = append(list.Kinds, k)
		for _, a := range slices.Concat(p.stagesOf(k)...) {
			shelves = append(shelves, &shelf{app: a, kind: k, how: a.pack.Follows(k), index: newIndex()})
		}
	}
	if len(shelves) == 0 {
		list.Why = []string{"Croft found no app here that keeps a list of what you want."}
		return list, nil
	}
	var all sync.WaitGroup
	for _, s := range shelves {
		all.Go(func() { s.fill(ctx, p.clients[s.app.container.Name]) })
	}
	all.Wait()
	if err := ctx.Err(); err != nil {
		return List{}, err // The calls it cut short would look like faults.
	}
	hide := p.hider()
	for _, s := range shelves {
		if s.why != "" && !slices.Contains(list.Why, s.why) {
			list.Why = append(list.Why, s.why)
		}
	}
	for _, k := range list.Kinds {
		of := slices.DeleteFunc(slices.Clone(shelves), func(s *shelf) bool { return s.kind != k })
		items, unnamed := combine(k, of)
		for _, one := range items {
			one.Title = shorten(hide(clean(one.Title)))
			list.Items = append(list.Items, one)
		}
		list.Unnamed = append(list.Unnamed, unnamed...)
	}
	return list, nil
}

// A shelf is what one app has of one kind.
type shelf struct {
	app   app
	kind  pack.Kind
	how   *pack.Follow
	index *index
	// has says more about each item in the index.
	has []holding
	// why says why the app couldn't tell.
	why string
}

// A holding is how far an item got in one app.
type holding struct {
	added time.Time
	// here means that the app has all of it.
	here   bool
	state  pack.State
	say    string
	queued bool
	stop   int
	// parts means that the item has parts, so some of it can be here already.
	parts bool
}

func (s *shelf) fill(ctx context.Context, c *client) {
	switch {
	case s.how == nil:
		s.why = cantFollow(s.kind, s.app)
		return
	case !s.app.container.State.Running:
		s.why = s.app.name + " isn't running."
		return
	}
	downloads, failed := c.queue(ctx, s.how, "")
	blind := failed != nil
	if blind {
		s.why = c.noList(failed).say
	}
	failed = c.visit(ctx, c.app.pack.Calls[s.how.Listing()], nil, s.how.Each, func(entry any) {
		f := read(entry, s.how)
		f.entry = nil // The whole list can be far too long to keep.
		if len(f.names) == 0 && s.how.About == nil {
			return
		}
		h := holding{}
		if !s.app.pack.Job.Shows() {
			h = hold(s.how, entry, downloads[queueID(s.how, entry)])
		}
		if !h.here && !h.queued && all(s.how.Only, entry) == no {
			return // Nobody wants it.
		}
		if blind && !h.here {
			h.state, h.say, h.queued = Unsure, cantTell, false
		}
		// Each season of a series can have a request of its own. The newest one
		// counts, unless another one still waits for a yes.
		if at := s.index.find(f); s.how.About != nil && at >= 0 {
			if h.state == pack.Approval {
				s.has[at] = h
			}
			return
		}
		h.added, _ = time.Parse(time.RFC3339, textAt(entry, s.how.Added))
		s.index.add(f)
		s.has = append(s.has, h)
	})
	if failed != nil {
		s.why = cmp.Or(s.why, c.noList(failed).say)
	}
}

const cantTell = "Croft can't tell"

// hold says how far an item got in an app, from the entry in the app's list.
func hold(how *pack.Follow, entry any, downloads []any) holding {
	unsure := holding{state: Unsure, say: cantTell}
	if unsure.parts = how.Parts != nil; unsure.parts {
		sum, v := tallied(how, entry, downloads)
		switch {
		case v != yes:
			return unsure
		case sum.missing() > 0:
			worst := sum.worst()
			return holding{state: worst.State, say: sum.say(how), queued: worst.Queued, stop: worst.at, parts: true}
		case sum.here > 0:
			return holding{here: true, parts: true}
		}
	}
	if textAt(entry, how.File) != "" || how.Got != nil && test(how.Got, entry) == yes {
		return holding{here: true}
	}
	s, v := stand(how, entry, downloads)
	if v == no && how.File == "" && how.Got == nil && how.Parts == nil {
		return holding{here: true} // Nothing in this app stops it.
	} else if v != yes {
		return unsure
	}
	return holding{state: s.State, say: s.short(how.Queue), queued: s.Queued, stop: s.at, parts: how.Parts != nil}
}

// further compares how far two apps for the same job got an item.
func (h holding) further(other holding) int {
	rank := map[bool]int{true: 1}
	return cmp.Or(rank[h.here]-rank[other.here], rank[h.queued]-rank[other.queued], h.stop-other.stop)
}

// combine puts together what the apps say about the items of one kind.
func combine(kind pack.Kind, shelves []*shelf) (items []Listed, unnamed []Unnamed) {
	known, best := newIndex(), []holding{}
	var askers, showers, from []*shelf
	for _, s := range shelves {
		switch {
		case s.app.pack.Job.Shows():
			showers = append(showers, s)
		case !s.app.pack.Job.Finds():
			askers = append(askers, s)
		default:
			for i, f := range s.index.items {
				at := known.find(f)
				switch {
				case at < 0:
					known.add(f)
					best, from = append(best, s.has[i]), append(from, s)
				case from[at] == s && s.has[i].here != best[at].here:
					// An app can list a book twice, to read and to hear. The one that is still to come counts.
					if best[at].here {
						best[at] = s.has[i]
					}
				case s.has[i].further(best[at]) > 0:
					best[at], from[at] = s.has[i], s
				}
			}
		}
	}
	named := map[string]int{}
	for _, f := range known.items {
		named[plain(f.String())]++
	}
	for i, f := range known.items {
		if named[plain(f.String())] > 1 {
			f = f.apart()
		}
		one := Listed{Kind: kind, Title: f.names[0], Year: f.year}
		if added := best[i].added; added.Year() > 1 {
			one.Added = added.UTC()
		}
		one.follow(best[i], askedFor(askers, f), f, showers)
		items = append(items, one)
	}
	for _, s := range askers {
		unnamed = append(unnamed, s.unnamed(known)...)
	}
	rank := map[bool]int{false: 1}
	slices.SortStableFunc(items, func(a, b Listed) int {
		return cmp.Or(rank[a.Waiting]-rank[b.Waiting], b.Added.Compare(a.Added))
	})
	return items[:min(len(items), mostListed)], unnamed
}

// askedFor returns the newest request for an item. It is nil if there is none,
// and it is here if the request went through.
func askedFor(askers []*shelf, f item) *holding {
	for _, s := range askers {
		if at := s.index.find(f); at >= 0 {
			return &s.has[at]
		}
	}
	return nil
}

// follow works out the track of an item, and where on it the item is.
func (l *Listed) follow(kept holding, asked *holding, f item, showers []*shelf) {
	at := func(place Milestone, state pack.State) { l.Stops = append(l.Stops, Point{At: place, State: state}) }
	stop := func(place Milestone, state pack.State, say string) {
		at(place, state)
		l.State, l.Say, l.Waiting = state, say, true
	}
	switch {
	case asked != nil && asked.state == pack.Approval && (kept.parts || !kept.here):
		stop(Asked, asked.state, asked.say)
	case asked != nil && asked.here:
		at(Asked, Arrived)
	case asked != nil:
		at(Asked, "")
	}
	shower := slices.IndexFunc(showers, func(s *shelf) bool { return s.index.find(f) >= 0 })
	switch {
	case l.Waiting:
		at(Found, "")
	case !kept.here && !kept.parts && shower >= 0:
		// It is there, so it doesn't matter where it came from.
		at(Found, "")
		at(Saved, "")
		l.shows(showers[shower])
		return
	case !kept.here && kept.queued:
		at(Found, Arrived)
		stop(Fetched, kept.state, kept.say)
	case !kept.here:
		stop(Found, kept.state, kept.say)
	default:
		at(Found, Arrived)
	}
	if l.Waiting {
		at(Saved, "")
	} else {
		at(Saved, Arrived)
		l.State, l.Say = Unsure, "In the library"
	}
	if len(showers) == 0 {
		return // Croft doesn't know an app here that would show it.
	}
	if !l.Waiting && shower >= 0 {
		l.shows(showers[shower])
		return
	}
	l.Stops = append(l.Stops, Point{At: Shown, App: showers[0].app.name})
	shown := &l.Stops[len(l.Stops)-1]
	if l.Waiting {
		return
	}
	var lack []string
	for _, s := range showers {
		if s.why == "" {
			lack = append(lack, s.app.name)
		}
	}
	if len(lack) < len(showers) {
		shown.State = Unsure
		return
	}
	shown.State = pack.Stuck
	l.State, l.Say, l.Waiting = pack.Stuck, "Not in "+strings.Join(lack, " or ")+" yet", true
}

// shows is for an item that Croft saw in an app that shows it.
func (l *Listed) shows(s *shelf) {
	l.Stops = append(l.Stops, Point{At: Shown, State: Arrived, App: s.app.name})
	l.State, l.Say = Arrived, "In "+s.app.name
}

// unnamed counts the requests that didn't get any further, and that no other app knows.
func (s *shelf) unnamed(known *index) []Unnamed {
	var found []Unnamed
	for i, f := range s.index.items {
		h := s.has[i]
		if h.state != pack.Approval && h.state != pack.Failed || known.find(f) >= 0 {
			continue
		}
		at := slices.IndexFunc(found, func(u Unnamed) bool { return u.Say == h.say })
		if at < 0 {
			at = len(found)
			found = append(found, Unnamed{Kind: s.kind, State: h.state, Say: h.say, App: s.app.shown()})
		}
		found[at].Count++
	}
	return found
}

// noList says why an app didn't give its list.
func (c *client) noList(failed *failure) *answer {
	if unclear, ok := failed.unclear(c); ok {
		return &unclear
	}
	if failed.odd {
		return c.app.confusing(failed.reason)
	}
	return c.app.silent(failed)
}
