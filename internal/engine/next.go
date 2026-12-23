package engine

import (
	"cmp"
	"context"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/film"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	// startPart is how much of a film a player reads before anything else.
	startPart = 1 << 20
	// placePart is how much to read where somebody stopped.
	placePart = 2 << 20
	// begun and ended are the parts of a film after which it counts as begun, and
	// as over. The media servers use nearly the same.
	begun, ended = 0.05, 0.9
	// mostApart is how far a place that a server remembers can be from where Croft
	// saw the film last. A place further away is somebody else's.
	mostApart = 5 * time.Minute
	// mostArrivals is how many new films Croft looks into at a time.
	mostArrivals = 5
)

// calm is how long to wait after the last read, because a mount can go on
// fetching for 5 seconds. Tests make it shorter.
var calm = 6 * time.Second

// ErrNoNeed means that warming a film up is no use. It is gone, it is on disk,
// or nothing keeps what Croft would read.
var ErrNoNeed = errors.New("there is no need to warm this up")

// A Scout asks the media servers what plays, and what somebody is likely to play
// next. Only Warm reads a film.
type Scout struct{ p planner }

// NewScout finds the media servers.
func NewScout(ctx context.Context, cfg Config) (*Scout, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return nil, err
	}
	for _, a := range p.apps {
		if a.pack.API != nil {
			p.clients[a.container.Name] = p.newClient(a)
		}
	}
	return &Scout{p}, nil
}

// servers returns the media servers that run and say what comes next, or only
// the one that somebody made their main one.
func (s *Scout) servers() []app {
	var found []app
	for _, a := range s.p.apps {
		if a.pack.Next != nil && a.container.State.Running && (s.p.main == "" || s.p.main == a.container.Name) {
			found = append(found, a)
		}
	}
	return found
}

// A Watched is a film or an episode that plays right now. It is not for keeping,
// because it knows who watches.
type Watched struct {
	Container string
	ID        string
	// At is how far it is, as of the last look, and Length how long it takes.
	At, Length time.Duration
	// names are what the calls in Next can use.
	names map[string]any
}

// Ending reports whether so little is left that it counts as seen.
func (w Watched) Ending() bool {
	return w.Length > 0 && float64(w.At) >= ended*float64(w.Length)
}

// Playing lists what plays now. An error means that Croft can't tell, so
// something could be playing.
func (s *Scout) Playing(ctx context.Context) ([]Watched, error) {
	var found []Watched
	for _, a := range s.p.apps {
		k, n := a.pack.Playing, a.pack.Next
		if k == nil || !a.container.State.Running {
			continue
		}
		items, err := s.list(ctx, a, k.Call, k.Each, nil)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if all(k.Only, item) != yes {
				continue
			}
			w := Watched{Container: a.container.Name}
			if n != nil {
				w.ID = first(item, n.ID)
				w.At, w.Length = unitsOf(n, textAt(item, n.At)), unitsOf(n, textAt(item, n.Length))
				w.names = map[string]any{"id": w.ID, "user": textAt(item, n.User), "series": textAt(item, n.Series)}
			}
			found = append(found, w)
		}
	}
	return found, nil
}

// list asks an app for a list. No list is an error, unless the pack says that
// the app leaves out an empty one.
func (s *Scout) list(ctx context.Context, a app, call, each string, names any) ([]any, error) {
	doc, failed := s.p.clients[a.container.Name].askAbout(ctx, a.pack.Calls[call], names)
	if failed != nil {
		return nil, errors.New(a.name + " didn't answer. " + failed.reason)
	}
	items, ok := list(doc, each)
	if none := a.pack.Calls[call].None; !ok && (none == nil || test(none, doc) != yes) {
		return nil, errors.New(a.name + " gave an answer without a list")
	}
	return items, nil
}

// An Upcoming is a film or an episode that somebody is likely to play.
type Upcoming struct {
	Container string `json:"container"`
	ID        string `json:"id"`
	Title     string `json:"title"`
	// Series is the same for all episodes of a series, and empty for a film.
	Series string `json:"series,omitempty"`
	// At is where somebody stopped. It is zero if it plays from the start.
	At time.Duration `json:"at,omitempty"`
	// Near means that At is where Croft saw it last, and not where it stopped.
	Near bool `json:"near,omitempty"`
}

// found is a film with everything that a read needs.
type found struct {
	client *client
	item   any
	trail  trail
	Upcoming
}

// find asks for a film by its ID.
func (s *Scout) find(ctx context.Context, container, id string) (found, error) {
	i := slices.IndexFunc(s.p.apps, func(a app) bool { return a.container.Name == container && a.pack.Next != nil })
	if i < 0 {
		return found{}, ErrNoNeed
	}
	a := s.p.apps[i]
	n, c := a.pack.Next, s.p.clients[container]
	items, err := s.list(ctx, a, n.One, n.Each, map[string]any{"id": id})
	if err != nil {
		return found{}, err
	}
	at := slices.IndexFunc(items, func(item any) bool { return first(item, n.Item.ID) == id })
	if at < 0 {
		return found{}, ErrNoNeed
	}
	f := found{client: c, item: items[at], Upcoming: Upcoming{Container: container, ID: id, Title: "A film", Series: first(items[at], n.Item.Series)}}
	f.trail = s.p.follow(ctx, a, first(f.item, n.Item.File))
	if f.trail.place == Disk || f.trail.place == "" {
		return found{}, ErrNoNeed
	}
	hide := hider([]string{c.key(ctx).key})
	for _, sentence := range slices.Backward(n.Item.Title) {
		if title, err := fillIn(sentence, f.item, func(text string) string { return text }); err == nil {
			f.Title = shorten(hide(clean(title)))
		}
	}
	return f, nil
}

// Stopped says where somebody left a film that no longer plays. It gives
// ErrNoNeed if they had hardly begun, or have seen it.
func (s *Scout) Stopped(ctx context.Context, w Watched) (Upcoming, error) {
	f, err := s.find(ctx, w.Container, w.ID)
	if err != nil {
		return Upcoming{}, err
	}
	f.At, f.Near = w.At, true
	if n := f.client.app.pack.Next; n.Stopped != "" {
		// Without an answer, Croft goes by what it saw itself.
		items, _ := s.list(ctx, f.client.app, n.Stopped, n.Each, w.names)
		for _, item := range items {
			at := unitsOf(n, first(item, n.Item.Stopped))
			if first(item, n.Item.ID) == w.ID && at > 0 && (at-w.At).Abs() <= mostApart {
				f.At, f.Near = at, false
			}
		}
	}
	share := float64(f.At) / float64(max(w.Length, 1))
	if w.Length <= 0 || share < begun || share >= ended {
		return Upcoming{}, ErrNoNeed
	}
	return f.Upcoming, nil
}

// After finds the episode that comes after this one, or ErrNoNeed.
func (s *Scout) After(ctx context.Context, w Watched) (Upcoming, error) {
	if series, _ := w.names["series"].(string); series == "" {
		return Upcoming{}, ErrNoNeed
	}
	i := slices.IndexFunc(s.servers(), func(a app) bool { return a.container.Name == w.Container })
	if i < 0 {
		return Upcoming{}, ErrNoNeed
	}
	a := s.servers()[i]
	n := a.pack.Next
	items, err := s.list(ctx, a, n.After, n.Each, w.names)
	if err != nil {
		return Upcoming{}, err
	}
	at := slices.IndexFunc(items, func(item any) bool { return first(item, n.Item.ID) == w.ID })
	if at < 0 || at+1 == len(items) {
		return Upcoming{}, ErrNoNeed
	}
	f, err := s.find(ctx, w.Container, first(items[at+1], n.Item.ID))
	return f.Upcoming, err
}

// Arrivals finds what somebody asked for, and what came since the last look.
// before and now hold the IDs of the newest films, by container. The first look
// at a server finds nothing, because everything in it was there already.
func (s *Scout) Arrivals(ctx context.Context, before map[string][]string) (films []Upcoming, now map[string][]string, err error) {
	now = map[string][]string{}
	wanted := map[pack.Kind]*index{}
	for _, a := range s.servers() {
		n := a.pack.Next
		items, err := s.list(ctx, a, n.New, n.Each, nil)
		if err != nil {
			return nil, before, err
		}
		seen, known := before[a.container.Name]
		var fresh []any
		older := false
		for _, item := range items {
			id := first(item, n.Item.ID)
			now[a.container.Name] = append(now[a.container.Name], id)
			older = older || slices.Contains(seen, id)
			if known && !older {
				fresh = append(fresh, item)
			}
		}
		if !known && len(items) == 0 {
			now[a.container.Name] = []string{} // The next look can tell what is new.
		}
		for _, item := range firstOfEach(n, fresh) {
			f, err := s.arrived(ctx, a, item, wanted)
			if errors.Is(err, ErrNoNeed) {
				continue
			} else if err != nil {
				return nil, before, err
			}
			films = append(films, f)
		}
	}
	return films, now, nil
}

// firstOfEach picks the films, and the earliest episode of each series.
func firstOfEach(n *pack.Next, items []any) []any {
	place := func(item any) int {
		number := func(at string) int { i, _ := strconv.Atoi(first(item, at)); return i }
		return number(n.Item.Season)*100_000 + number(n.Item.Episode)
	}
	var picked []any
	for _, item := range items {
		series := first(item, n.Item.Series)
		at := slices.IndexFunc(picked, func(other any) bool { return series != "" && first(other, n.Item.Series) == series })
		if at < 0 {
			picked = append(picked, item)
		} else if place(item) < place(picked[at]) {
			picked[at] = item
		}
	}
	return picked[:min(len(picked), mostArrivals)]
}

// arrived returns a new film if somebody asked for it.
func (s *Scout) arrived(ctx context.Context, a app, item any, wanted map[pack.Kind]*index) (Upcoming, error) {
	n := a.pack.Next
	f, err := s.find(ctx, a.container.Name, first(item, n.Item.ID))
	if err != nil {
		return Upcoming{}, err
	}
	kind, entry := pack.Film, f.item
	if f.Series != "" {
		kind = pack.TV
		series, err := s.list(ctx, a, n.Of, n.Each, map[string]any{"series": f.Series})
		if err != nil {
			return Upcoming{}, err
		}
		if len(series) == 0 {
			return Upcoming{}, ErrNoNeed
		}
		entry = series[0]
	}
	if wanted[kind] == nil {
		if wanted[kind], err = s.asked(ctx, kind); err != nil {
			return Upcoming{}, err
		}
	}
	if wanted[kind].find(read(entry, a.pack.Follows(kind))) < 0 {
		return Upcoming{}, ErrNoNeed
	}
	return f.Upcoming, nil
}

// TakesRequests reports whether there is an app where people ask for films.
func (s *Scout) TakesRequests() bool {
	return slices.ContainsFunc(s.p.apps, func(a app) bool { return a.pack.Job == pack.RequestManager && a.container.State.Running })
}

// asked lists everything of a kind that somebody asked for.
func (s *Scout) asked(ctx context.Context, kind pack.Kind) (*index, error) {
	x := newIndex()
	for _, a := range s.p.apps {
		how := a.pack.Follows(kind)
		if a.pack.Job != pack.RequestManager || how == nil || !a.container.State.Running {
			continue
		}
		failed := s.p.clients[a.container.Name].visit(ctx, a.pack.Calls[how.Listing()], nil, how.Each, func(entry any) { x.add(read(entry, how)) })
		if failed != nil {
			return nil, errors.New(a.name + " didn't list its requests. " + failed.reason)
		}
	}
	return x, nil
}

// unitsOf reads a length of time from an app's own units.
func unitsOf(n *pack.Next, text string) time.Duration {
	units, err := strconv.ParseFloat(text, 64)
	if err != nil || units <= 0 {
		return 0
	}
	return time.Duration(units / float64(n.Second) * float64(time.Second))
}

// A Kept says how long the start of a film stays at hand.
type Kept struct {
	// In is the container that keeps it.
	In string `json:"in"`
	// For is how long at most, or zero if there is no such limit.
	For time.Duration `json:"for,omitempty"`
	// Fleeting means that a film that plays can push it out.
	Fleeting bool `json:"fleeting,omitempty"`
}

// Helps says whether warming up can help here. streams is false if the media
// servers play no streamed films. why is empty if it helps.
func (s *Scout) Helps(ctx context.Context) (streams bool, why string) {
	for _, a := range s.servers() {
		for _, provider := range s.p.providersFor(a) {
			streams = true
			_, no := s.kept(ctx, provider.container.Name)
			if no == "" {
				return true, ""
			}
			why = cmp.Or(why, no)
		}
	}
	return streams, why
}

// kept finds out who keeps what is read from the mount of a container. no says
// why nobody does.
func (s *Scout) kept(ctx context.Context, place string) (kept Kept, no string) {
	path := s.path(place)
	names := []string{}
	unsure := ""
	for _, a := range path {
		names = append(names, a.name)
		for _, k := range a.pack.Keeps {
			switch kept, v := s.holds(ctx, a, k); v {
			case yes:
				return kept, ""
			case missing:
				unsure = cmp.Or(unsure, a.name)
			}
		}
	}
	if unsure != "" {
		return Kept{}, "Croft can't tell whether " + unsure + " keeps what it reads"
	}
	if len(names) > 1 {
		return Kept{}, and(names) + " keep nothing of what was read"
	}
	return Kept{}, cmp.Or(and(names), "Your mount") + " keeps nothing of what was read"
}

// path lists the apps that a film from a mount comes through, with the mount first.
func (s *Scout) path(place string) []app {
	var mount, behind []app
	for _, a := range s.p.apps {
		if a.container.Name == place {
			mount = append(mount, a)
		} else if a.pack.Source.Streams() && !a.provides() {
			behind = append(behind, a)
		}
	}
	if len(mount) == 0 || mount[0].pack.Source.Streams() {
		return mount
	}
	return append(mount, behind...)
}

func (s *Scout) holds(ctx context.Context, a app, k pack.Keep) (Kept, verdict) {
	var doc any
	for _, set := range k.Set {
		value, known := s.setting(ctx, a, set, nil)
		if !known {
			return Kept{}, missing
		}
		if !strings.EqualFold(value, set.Is) {
			return Kept{}, no
		}
	}
	if k.Call != "" {
		var failed *failure
		if doc, failed = s.p.clients[a.container.Name].ask(ctx, a.pack.Calls[k.Call]); failed != nil {
			return Kept{}, missing
		}
		if v := all(k.Only, doc); v != yes {
			return Kept{}, v
		}
	}
	kept := Kept{In: a.container.Name, Fleeting: k.Fleeting}
	if k.For != nil {
		value, known := s.setting(ctx, a, *k.For, doc)
		if kept.For = lasting(value); !known || kept.For <= 0 {
			return Kept{}, missing
		}
	}
	return kept, yes
}

// setting finds the value of a setting. known is false if Croft can't tell.
func (s *Scout) setting(ctx context.Context, a app, set pack.Setting, doc any) (value string, known bool) {
	if set.At != "" {
		if value = first(doc, set.At); value != "" {
			return value + set.Unit, true
		}
	}
	for _, source := range set.In {
		switch {
		case source.File != "":
			if _, _, shared := a.settings(source.File); !shared {
				return "", false
			}
			text, state := s.p.look(ctx, a, source)
			if state != appkey.Found && state != appkey.Missing {
				return "", false
			}
			if value = text; source.Flag != "" {
				value = flagIn(strings.Fields(text), source.Flag)
			}
		case source.Flag != "":
			value = flagIn(a.container.Args, source.Flag)
		default:
			value = a.container.Env[source.Env]
		}
		if value != "" {
			return value, true
		}
	}
	return set.Usual, set.Usual != ""
}

// flagIn finds the value of a flag such as --name=value or --name value. The
// last one counts.
func flagIn(args []string, name string) (value string) {
	for i, arg := range args {
		if arg == "--"+name && i+1 < len(args) {
			value = args[i+1]
		} else if text, ok := strings.CutPrefix(arg, "--"+name+"="); ok {
			value = text
		}
	}
	return value
}

// lasting reads a time such as "1h30m", "7d" or "1w". It returns 0 for any other text.
func lasting(text string) time.Duration {
	for unit, hours := range map[string]float64{"d": 24, "w": 7 * 24} {
		if number, ok := strings.CutSuffix(text, unit); ok {
			n, _ := strconv.ParseFloat(number, 64)
			return time.Duration(n * hours * float64(time.Hour))
		}
	}
	d, _ := time.ParseDuration(text)
	return d
}

// Started says when each container last started, as of the time that Croft made this Scout.
func (s *Scout) Started() map[string]time.Time {
	started := map[string]time.Time{}
	for _, c := range s.p.containers {
		started[c.Name] = c.State.StartedAt
	}
	return started
}

// Warm reads what a player asks for first: the start of the film, its index, and
// the place where somebody stopped. It goes through the media server, like a
// player, so the same apps keep it. spent gets every number of bytes that it cost.
func (s *Scout) Warm(ctx context.Context, u Upcoming, spent func(int64)) (Kept, error) {
	if !s.p.cfg.ReadMedia {
		return Kept{}, errors.New("nobody allowed Croft to read a film")
	}
	f, err := s.find(ctx, u.Container, u.ID)
	if err != nil {
		return Kept{}, err
	}
	kept, no := s.kept(ctx, f.trail.place)
	if no != "" {
		return Kept{}, ErrNoNeed
	}
	path := s.path(f.trail.place)
	before, counts := s.received(path)
	asked := int64(0)
	defer func() {
		// An app that reads ahead fetches more than Croft asked for.
		wait(ctx, calm)
		if after, ok := s.received(path); ok && counts && after-before > asked {
			spent(after - before - asked)
		}
	}()
	get := func(part film.Part) ([]byte, int64, error) {
		data, size, failed := f.client.readPart(ctx, f.client.app.pack.Calls[f.client.app.pack.Next.Read], f.item, part)
		asked += int64(len(data))
		spent(int64(len(data)))
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if failed != nil {
			return nil, 0, errors.New(f.client.app.name + " couldn't read it. " + failed.reason)
		}
		return data, size, nil
	}
	head, size, err := get(film.Part{Length: startPart})
	if err != nil {
		return Kept{}, err
	}
	var index []byte
	if part := film.Index(head, size); part.Length > 0 {
		if index, _, err = get(part); err != nil {
			return Kept{}, err
		}
	}
	if at, ok := film.At(head, index, u.At); ok && u.At > 0 && at >= int64(len(head)) && at < size {
		if _, _, err = get(film.Part{Offset: at, Length: placePart}); err != nil {
			return Kept{}, err
		}
	}
	return kept, nil
}

// received counts what came in over the network for the apps that fetch films.
func (s *Scout) received(path []app) (total int64, ok bool) {
	if s.p.cfg.Received == nil {
		return 0, false
	}
	if i := slices.IndexFunc(path, func(a app) bool { return a.pack.Source.Streams() }); i >= 0 {
		path = slices.DeleteFunc(slices.Clone(path), func(a app) bool { return !a.pack.Source.Streams() })
	}
	var done []int
	for _, a := range path {
		pid := s.p.home(a.container).State.Pid
		if slices.Contains(done, pid) {
			continue
		}
		done = append(done, pid)
		n, err := s.p.cfg.Received(pid)
		if err != nil {
			return 0, false
		}
		total += n
	}
	return total, len(done) > 0
}

func wait(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// readPart reads a part of a file, and returns the size of the whole file.
func (c *client) readPart(ctx context.Context, call pack.Call, item any, part film.Part) ([]byte, int64, *failure) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	size, body, failed := c.openAt(ctx, call, item, part.Offset, part.Length)
	if failed != nil {
		return nil, 0, failed
	}
	defer func() { _ = body.Close() }()
	data, err := io.ReadAll(body)
	if want := min(part.Length, size-part.Offset); err != nil || int64(len(data)) < want {
		return data, size, cutShort(int64(len(data)), want, part.Offset)
	}
	return data, size, nil
}
