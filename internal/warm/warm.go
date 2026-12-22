// Package warm reads the start of the film that somebody is likely to play next,
// so that it starts at once. It decides when. Package engine finds the films and
// reads them, and nothing here can change an app.
package warm

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

const (
	// often is how long Croft waits before it asks again what plays, and soon the
	// same while it reads. Neither reads a film.
	often = 15 * time.Second
	soon  = 2 * time.Second
	// fresh is how long Croft goes by what it knows about the stack.
	fresh = 2 * time.Minute
	// arrivals is how often Croft looks for what somebody asked for.
	arrivals = 5 * time.Minute
	// least is what one film costs at least.
	least = 4 << 20
)

// Settings are what a person chose. The yes is for one stack only.
type Settings struct {
	Stack string `json:"stack"`
	On    bool   `json:"on"`
	// Limit is how many bytes Croft can read in a day, or 0 for no limit.
	Limit int64 `json:"limit"`
}

// Eyes look at a stack. An engine.Scout has them.
type Eyes interface {
	Helps(ctx context.Context) (streams bool, why string)
	Playing(ctx context.Context) ([]engine.Watched, error)
	Stopped(ctx context.Context, w engine.Watched) (engine.Upcoming, error)
	After(ctx context.Context, w engine.Watched) (engine.Upcoming, error)
	TakesRequests() bool
	Arrivals(ctx context.Context, before map[string][]string) ([]engine.Upcoming, map[string][]string, error)
	Started() map[string]time.Time
	Warm(ctx context.Context, u engine.Upcoming, spent func(int64)) (engine.Kept, error)
}

// Links connect a Watcher to this machine.
type Links struct {
	// Open looks at the stack that Croft looks after, and says its name.
	Open func(context.Context) (Eyes, string, error)
	Load func() (Settings, error)
	Save func(Settings) error
	// Recall and Remember keep the state over a restart.
	Recall   func(context.Context) (State, error)
	Remember func(context.Context, State) error
}

// A Watcher warms up what's next, as long as somebody has switched it on.
type Watcher struct {
	Links
	wake chan struct{}
	// reading is held while a film is read.
	reading sync.Mutex

	// Only Run uses these. last is what played at the last look, and asked holds
	// what Croft has found the next episode of. They know who watches, so they
	// are never kept.
	eyes    Eyes
	stack   string
	opened  time.Time
	arrived time.Time
	last    map[string]engine.Watched
	asked   map[string]bool
	said    string

	mu     sync.Mutex // It guards the rest.
	state  *State
	blind  bool
	paused int
	stop   context.CancelFunc
	seen   view
}

// A view is what the page needs to know about the stack.
type view struct {
	at      time.Time
	stack   string
	streams bool
	why     string
}

// New makes a Watcher. It does nothing before Run.
func New(links Links) *Watcher { return &Watcher{Links: links, wake: make(chan struct{}, 1)} }

// Run looks until ctx ends.
func (w *Watcher) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if w.look(ctx) {
			continue
		}
		select {
		case <-ctx.Done():
		case <-w.wake:
		case <-time.After(often):
		}
	}
}

// look sees what people did since the last look, and warms up one film if there
// is one. It reports whether to look again at once.
func (w *Watcher) look(ctx context.Context) bool {
	set, err := w.Load()
	if err != nil || !set.On {
		w.complain(err)
		w.eyes, w.last, w.asked = nil, nil, nil
		return false
	}
	playing, err := w.open(ctx, set)
	if ctx.Err() != nil {
		return false
	}
	w.complain(err)
	w.mu.Lock()
	w.blind = err != nil
	w.mu.Unlock()
	if err != nil || w.eyes == nil {
		w.eyes = nil
		return false
	}
	w.follow(ctx, playing)
	w.findArrivals(ctx)
	return len(playing) == 0 && w.warmOne(ctx, set.Limit)
}

// complain writes a problem to the log, once.
func (w *Watcher) complain(err error) {
	if err == nil {
		w.said = ""
	} else if text := err.Error(); text != w.said {
		w.said = text
		log.Print("croft can't warm up what's next: ", text)
	}
}

// open looks at the stack and asks what plays. Without an error, there are no
// eyes if the yes was for another stack.
func (w *Watcher) open(ctx context.Context, set Settings) ([]engine.Watched, error) {
	if w.eyes == nil || time.Since(w.opened) >= fresh {
		eyes, stack, err := w.Open(ctx)
		if err != nil {
			return nil, err
		}
		w.eyes, w.stack, w.opened = eyes, stack, time.Now()
	}
	if w.stack != set.Stack {
		w.eyes, w.last, w.asked = nil, nil, nil
		return nil, nil
	}
	if err := w.recall(ctx); err != nil {
		return nil, err
	}
	started := w.eyes.Started()
	err := w.change(ctx, func(s *State) {
		if s.Stack != w.stack {
			s.Stack, s.Films, s.Newest = w.stack, nil, nil
		}
		s.Films = slices.DeleteFunc(s.Films, func(f Film) bool { return time.Since(f.Added) > forgotten })
		for i, f := range s.Films {
			if started[f.Kept.In].After(f.Warmed) {
				s.Films[i].Gone = true
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return w.eyes.Playing(ctx)
}

func (w *Watcher) recall(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.state != nil {
		return nil
	}
	s, err := w.Recall(ctx)
	if err != nil {
		return err
	}
	s.spend(s.Reserved, time.Now()) // Nobody knows how far that read got.
	w.state = &s
	return nil
}

// change edits the state, and keeps it if it is different then.
func (w *Watcher) change(ctx context.Context, edit func(*State)) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	next := *w.state
	next.Films = slices.Clone(next.Films)
	edit(&next)
	if same(*w.state, next) {
		return nil
	}
	*w.state = next
	// What Croft has read counts, also when somebody stops Croft.
	return w.Remember(context.WithoutCancel(ctx), next)
}

func name(p engine.Watched) string { return p.Container + "/" + p.ID }

// follow compares what plays with the last look.
func (w *Watcher) follow(ctx context.Context, playing []engine.Watched) {
	now := map[string]engine.Watched{}
	for _, p := range playing {
		// Two people can watch the same film. The one who is ahead counts.
		if old, twice := now[name(p)]; p.ID != "" && (!twice || p.At > old.At) {
			now[name(p)] = p
		}
	}
	if w.asked == nil {
		w.asked = map[string]bool{}
	}
	if len(playing) > 0 {
		w.complain(w.change(ctx, func(s *State) {
			for i, f := range s.Films {
				s.Films[i].Gone = f.Gone || f.Kept.Fleeting
			}
			for _, p := range now {
				s.drop(p.Container, p.ID)
			}
		}))
	}
	for key, p := range now {
		if !p.Ending() || w.asked[key] {
			continue
		}
		next, err := w.eyes.After(ctx, p)
		w.asked[key] = err == nil || errors.Is(err, engine.ErrNoNeed)
		w.add(ctx, next, Next, err)
	}
	stopped := false
	for key, p := range w.last {
		if _, still := now[key]; still {
			continue
		}
		stopped = true
		delete(w.asked, key)
		if !p.Ending() {
			left, err := w.eyes.Stopped(ctx, p)
			w.add(ctx, left, Stopped, err)
		}
	}
	w.last = now
	if stopped {
		w.complain(w.change(ctx, func(s *State) {
			for i, f := range s.Films {
				s.Films[i].Due = f.Due || !f.Ready(time.Now())
			}
		}))
	}
}

func (w *Watcher) add(ctx context.Context, u engine.Upcoming, why Reason, err error) {
	if err == nil {
		err = w.change(ctx, func(s *State) { s.add(u, why, time.Now()) })
	}
	if !errors.Is(err, engine.ErrNoNeed) && ctx.Err() == nil {
		w.complain(err)
	}
}

func (w *Watcher) findArrivals(ctx context.Context) {
	if time.Since(w.arrived) < arrivals || !w.eyes.TakesRequests() {
		return
	}
	w.arrived = time.Now()
	w.mu.Lock()
	before := w.state.Newest
	w.mu.Unlock()
	films, now, err := w.eyes.Arrivals(ctx, before)
	if err != nil {
		w.complain(err)
		return
	}
	w.complain(w.change(ctx, func(s *State) {
		s.Newest = now
		for _, f := range slices.Backward(films) {
			s.add(f, Arrived, time.Now())
		}
	}))
}

// warmOne reads the first film that waits for it. It reports whether it did.
func (w *Watcher) warmOne(ctx context.Context, limit int64) bool {
	w.mu.Lock()
	w.state.roll(time.Now())
	s := *w.state
	i := slices.IndexFunc(s.Films, func(f Film) bool { return f.Due && f.Tries < mostTries })
	w.mu.Unlock()
	if i < 0 || full(s, limit) {
		return false
	}
	return w.read(ctx, s.Films[i])
}

// full reports whether the next film could go over the limit. A film can cost
// more than the last one, so this can still be a little late.
func full(s State, limit int64) bool {
	return limit > 0 && s.Used+max(least, s.Last) > limit
}

func (w *Watcher) read(ctx context.Context, f Film) bool {
	w.reading.Lock()
	defer w.reading.Unlock()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	w.mu.Lock()
	paused := w.paused > 0
	w.stop = stop
	w.mu.Unlock()
	// Somebody can have switched it off since the look began.
	if set, err := w.Load(); paused || err != nil || !set.On {
		return false
	}
	err := w.change(ctx, func(s *State) {
		s.Reserved = least
		film := s.film(f.Container, f.ID)
		film.Due = false
		film.Tries++
	})
	if err != nil {
		w.complain(err) // A read that Croft can't count is over the limit for all it knows.
		return false
	}
	go w.guard(ctx, w.eyes, stop)
	cost := int64(0)
	kept, err := w.eyes.Warm(ctx, f.Upcoming, func(n int64) {
		cost += n
		_ = w.change(ctx, func(s *State) { s.spend(n, time.Now()) })
	})
	if err != nil && ctx.Err() == nil && !errors.Is(err, engine.ErrNoNeed) {
		w.complain(err)
	}
	return w.change(ctx, func(s *State) {
		s.Reserved, s.Last = 0, cost
		film := s.film(f.Container, f.ID)
		switch {
		case err == nil:
			film.Warmed, film.Kept, film.Gone = time.Now(), kept, false
		case errors.Is(err, engine.ErrNoNeed):
			s.drop(f.Container, f.ID)
		case ctx.Err() != nil:
			film.Due = true
		}
	}) == nil
}

// guard stops a read as soon as something plays, or when Croft can't tell.
func (w *Watcher) guard(ctx context.Context, eyes Eyes, stop func()) {
	for ctx.Err() == nil {
		if playing, err := eyes.Playing(ctx); err != nil || len(playing) > 0 {
			stop()
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(soon):
		}
	}
}

// Pause keeps Croft from warming anything up until resume, because a second
// reader spoils a test. A read that is under way ends first.
func (w *Watcher) Pause() (resume func()) {
	w.mu.Lock()
	w.paused++
	w.halt()
	w.mu.Unlock()
	w.reading.Lock()
	defer w.reading.Unlock()
	return func() {
		w.mu.Lock()
		w.paused--
		w.mu.Unlock()
		w.hurry()
	}
}

func (w *Watcher) halt() {
	if w.stop != nil {
		w.stop()
	}
}

func (w *Watcher) hurry() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}
