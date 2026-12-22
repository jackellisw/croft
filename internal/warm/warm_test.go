package warm

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

const megabyte = 1 << 20

// A stack is one that these tests can play films on. Time in it is made up.
type stack struct {
	mu       sync.Mutex
	name     string
	playing  []engine.Watched
	deaf     bool // The session list doesn't answer.
	why      string
	next     map[string]engine.Upcoming
	near     map[string]time.Duration
	new      []engine.Upcoming
	requests bool
	started  map[string]time.Time
	kept     engine.Kept
	cost     int64
	takes    time.Duration
	fails    error
	opens    int
	reads    []string
	halted   int

	set    Settings
	saved  State
	forget error
}

func newStack() *stack {
	return &stack{
		name: "media", kept: engine.Kept{In: "mount", For: time.Hour, Fleeting: true}, cost: 3 * megabyte, takes: time.Second,
		next: map[string]engine.Upcoming{}, near: map[string]time.Duration{}, started: map[string]time.Time{},
		set: Settings{Stack: "media", On: true},
	}
}

func (s *stack) Helps(context.Context) (bool, string) { return true, s.why }

func (s *stack) Playing(context.Context) ([]engine.Watched, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deaf {
		return nil, errors.New("it doesn't answer")
	}
	return slices.Clone(s.playing), nil
}

func (s *stack) Stopped(_ context.Context, w engine.Watched) (engine.Upcoming, error) {
	if w.At < w.Length/20 {
		return engine.Upcoming{}, engine.ErrNoNeed
	}
	return engine.Upcoming{Container: w.Container, ID: w.ID, Title: "Film " + w.ID, At: w.At}, nil
}

func (s *stack) After(_ context.Context, w engine.Watched) (engine.Upcoming, error) {
	if u, ok := s.next[w.ID]; ok {
		return u, nil
	}
	return engine.Upcoming{}, engine.ErrNoNeed
}

func (s *stack) TakesRequests() bool { return s.requests }

func (s *stack) Arrivals(_ context.Context, before map[string][]string) ([]engine.Upcoming, map[string][]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := map[string][]string{"films": {}}
	var films []engine.Upcoming
	for _, u := range s.new {
		now["films"] = append(now["films"], u.ID)
		if before != nil && !slices.Contains(before["films"], u.ID) {
			films = append(films, u)
		}
	}
	return films, now, nil
}

func (s *stack) Started() map[string]time.Time { return s.started }

func (s *stack) Warm(ctx context.Context, u engine.Upcoming, spent func(int64)) (engine.Kept, error) {
	s.mu.Lock()
	s.reads = append(s.reads, u.ID)
	s.mu.Unlock()
	spent(s.cost / 2)
	select {
	case <-ctx.Done():
		s.mu.Lock()
		s.halted++
		s.mu.Unlock()
		return engine.Kept{}, ctx.Err()
	case <-time.After(s.takes):
	}
	spent(s.cost - s.cost/2)
	return s.kept, s.fails
}

func (s *stack) links() Links {
	return Links{
		Open: func(context.Context) (Eyes, string, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.opens++
			return s, s.name, nil
		},
		Load:   func() (Settings, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.set, nil },
		Save:   func(set Settings) error { s.mu.Lock(); defer s.mu.Unlock(); s.set = set; return nil },
		Recall: func(context.Context) (State, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.saved, nil },
		Remember: func(_ context.Context, state State) error {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.forget == nil {
				s.saved = state
			}
			return s.forget
		},
	}
}

// play changes what plays, and lets Croft see it.
func (s *stack) play(now ...engine.Watched) {
	s.do(func() { s.playing = now })
	time.Sleep(often + time.Second)
	synctest.Wait()
}

func (s *stack) do(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *stack) read(t *testing.T, want ...string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Equal(s.reads, want) {
		t.Errorf("read %v, want %v", s.reads, want)
	}
}

func at(id string, minute, of int) engine.Watched {
	return engine.Watched{Container: "films", ID: id, At: time.Duration(minute) * time.Minute, Length: time.Duration(of) * time.Minute}
}

func episode(id string) engine.Upcoming {
	return engine.Upcoming{Container: "films", ID: id, Title: "Episode " + id, Series: "show"}
}

// run starts a Croft on the stack, with made up time.
func run(t *testing.T, s *stack, test func(w *Watcher)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		start(t, s, test)
	})
}

func start(t *testing.T, s *stack, test func(w *Watcher)) {
	t.Helper()
	w := New(s.links())
	ctx, stop := context.WithCancel(t.Context())
	var done sync.WaitGroup
	done.Go(func() { w.Run(ctx) })
	synctest.Wait()
	test(w)
	stop()
	done.Wait()
}

// list shows the films as the page does: their IDs, and "+" for a ready one.
func list(t *testing.T, w *Watcher) string {
	t.Helper()
	got, err := w.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var films []string
	for _, f := range got.Films {
		mark := ""
		if f.Ready(time.Now()) {
			mark = "+"
		}
		films = append(films, fmt.Sprintf("%s %s%s", f.Reason, f.ID, mark))
	}
	return strings.Join(films, ", ")
}

func shows(t *testing.T, w *Watcher, want string) {
	t.Helper()
	if got := list(t, w); got != want {
		t.Errorf("shows %q, want %q", got, want)
	}
}

func TestNextEpisode(t *testing.T) {
	s := newStack()
	s.next["3"] = episode("4")
	run(t, s, func(w *Watcher) {
		s.play(at("3", 20, 40))
		shows(t, w, "")
		s.play(at("3", 38, 40))
		shows(t, w, "next 4") // It waits while the episode ends.
		s.read(t)
		s.play()
		shows(t, w, "next 4+")
		s.read(t, "4")
		s.play(at("4", 1, 40))
		shows(t, w, "")
	})
}

func TestStoppedFilm(t *testing.T) {
	s := newStack()
	run(t, s, func(w *Watcher) {
		s.play(at("1", 1, 90))
		s.play()
		shows(t, w, "") // Somebody only had a look.
		s.play(at("1", 40, 90))
		s.play()
		shows(t, w, "stopped 1+")
		s.play(at("1", 89, 90))
		s.play()
		shows(t, w, "") // It has been seen.
		s.read(t, "1")
	})
}

func TestArrivals(t *testing.T) {
	s := newStack()
	s.requests, s.new = true, []engine.Upcoming{{Container: "films", ID: "old"}}
	run(t, s, func(w *Watcher) {
		shows(t, w, "")
		s.do(func() { s.new = append([]engine.Upcoming{{Container: "films", ID: "new"}}, s.new...) })
		time.Sleep(arrivals + often)
		shows(t, w, "arrived new+")
		time.Sleep(3 * arrivals)
		s.read(t, "new")
	})
}

// Time alone never makes Croft read a film.
func TestNeverOnATimer(t *testing.T) {
	s := newStack()
	run(t, s, func(w *Watcher) {
		time.Sleep(48 * time.Hour)
		s.read(t)
		s.play(at("1", 40, 90))
		s.play()
		shows(t, w, "stopped 1+")
		time.Sleep(2 * time.Hour)
		shows(t, w, "stopped 1") // The mount keeps it for an hour.
		s.read(t, "1")
		// Somebody watches something else for a bit, so people are there again.
		s.play(at("2", 1, 90))
		s.play()
		shows(t, w, "stopped 1+")
		s.read(t, "1", "1")
		time.Sleep(8 * 24 * time.Hour)
		shows(t, w, "")
	})
}

func TestNotTwiceWhileWarm(t *testing.T) {
	s := newStack()
	s.kept.Fleeting = false
	run(t, s, func(w *Watcher) {
		s.play(at("1", 40, 90))
		s.play()
		s.play(at("2", 1, 90)) // This doesn't push out what is kept on a large disk.
		shows(t, w, "stopped 1+")
		s.play()
		shows(t, w, "stopped 1+")
		s.read(t, "1")
	})
}

func TestPushedOut(t *testing.T) {
	s := newStack()
	run(t, s, func(w *Watcher) {
		s.play(at("1", 40, 90))
		s.play()
		s.play(at("2", 1, 90))
		shows(t, w, "stopped 1")
		s.play()
		shows(t, w, "stopped 1+")
		// A restart can empty any cache.
		s.do(func() { s.started = map[string]time.Time{"mount": time.Now()} })
		time.Sleep(fresh + often)
		shows(t, w, "stopped 1")
		s.read(t, "1", "1")
	})
}

func TestFilmThatIsPushedOutAgainAndAgain(t *testing.T) {
	s := newStack()
	run(t, s, func(*Watcher) {
		s.play(at("1", 40, 90))
		s.play()
		for range 10 {
			s.play(at("2", 1, 90))
			s.play()
		}
		s.read(t, "1", "1", "1", "1", "1")
	})
}

func TestStopsWhileSomethingPlays(t *testing.T) {
	s := newStack()
	s.takes = time.Minute
	run(t, s, func(w *Watcher) {
		s.play(at("1", 40, 90))
		s.do(func() { s.playing = nil })
		time.Sleep(often + 5*time.Second) // The read is under way.
		s.read(t, "1")
		s.do(func() { s.playing = []engine.Watched{at("2", 1, 90)} })
		time.Sleep(soon + time.Millisecond)
		synctest.Wait()
		s.do(func() {
			if s.halted != 1 {
				t.Errorf("halted %d reads", s.halted)
			}
		})
		shows(t, w, "stopped 1")
		time.Sleep(time.Hour)
		s.read(t, "1")
		s.play()
		time.Sleep(time.Minute)
		shows(t, w, "stopped 1+")
		s.read(t, "1", "1")
	})
}

// Croft can't tell what plays, so something could.
func TestWaitsWithoutAnAnswer(t *testing.T) {
	s := newStack()
	s.takes = time.Minute
	run(t, s, func(w *Watcher) {
		s.play(at("1", 40, 90))
		s.do(func() { s.playing = nil })
		time.Sleep(often + 5*time.Second)
		s.do(func() { s.deaf = true })
		time.Sleep(time.Hour)
		if got, err := w.Status(t.Context()); err != nil || !got.Blind {
			t.Errorf("got %+v, %v", got, err)
		}
		s.read(t, "1")
		s.do(func() { s.deaf = false })
		time.Sleep(2 * time.Minute)
		s.read(t, "1", "1")
		shows(t, w, "stopped 1+")
	})
}

func TestLimit(t *testing.T) {
	s := newStack()
	s.cost, s.set.Limit, s.kept.Fleeting = 6*megabyte, 14*megabyte, false
	run(t, s, func(w *Watcher) {
		// The made up time starts at midnight UTC, so noon is far from the end of any day.
		noon(t)
		for _, id := range []string{"1", "2", "3"} {
			s.play(at(id, 40, 90))
			s.play()
		}
		// Two films cost 12 MB. A third one would go over 14.
		s.read(t, "1", "2")
		status := func() Status {
			got, err := w.Status(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		if got := status(); got.Used != 12*megabyte || !got.Full {
			t.Errorf("got %+v", got)
		}
		// The next day starts again, with the film that waited.
		time.Sleep(13 * time.Hour)
		s.read(t, "1", "2", "3")
		if got := status(); got.Used != 6*megabyte || got.Full {
			t.Errorf("got %+v", got)
		}
	})
}

func noon(t *testing.T) {
	t.Helper()
	now := time.Now()
	y, m, d := now.Date()
	time.Sleep(time.Date(y, m, d+1, 12, 0, 0, 0, now.Location()).Sub(now))
	synctest.Wait()
}

// A read across midnight counts on the day that each part came.
func TestLimitAcrossMidnight(t *testing.T) {
	s := newStack()
	s.cost, s.takes = 10*megabyte, 2*time.Minute
	run(t, s, func(w *Watcher) {
		noon(t)
		time.Sleep(12*time.Hour - time.Minute - 2*often)
		s.play(at("1", 40, 90))
		s.play()
		if today(time.Now()) == today(time.Now().Add(time.Minute)) {
			t.Fatal("it isn't just before midnight")
		}
		time.Sleep(5 * time.Minute)
		got, err := w.Status(t.Context())
		if err != nil || got.Used != 5*megabyte {
			t.Errorf("got %+v, %v", got, err)
		}
		shows(t, w, "stopped 1+")
	})
}

func TestRestart(t *testing.T) {
	s := newStack()
	s.set.Limit = 7 * megabyte
	synctest.Test(t, func(t *testing.T) {
		noon(t)
		start(t, s, func(w *Watcher) {
			s.play(at("1", 40, 90))
			s.play()
			shows(t, w, "stopped 1+")
		})
		start(t, s, func(w *Watcher) {
			time.Sleep(time.Minute)
			shows(t, w, "stopped 1+")
			s.play(at("2", 40, 90))
			s.play()
			// It has used 3 of 7 MB, and a film can cost 4.
			s.read(t, "1", "2")
			s.play(at("3", 40, 90))
			s.play()
			s.read(t, "1", "2")
		})
		// Croft was cut off during a read, and nobody knows how far it got.
		s.saved.Reserved = least
		start(t, s, func(w *Watcher) {
			if got, err := w.Status(t.Context()); err != nil || got.Used != 10*megabyte {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	})
}

func TestOffReadsNothing(t *testing.T) {
	for name, change := range map[string]func(*stack){
		"off":                 func(s *stack) { s.set.On = false },
		"for another stack":   func(s *stack) { s.set.Stack = "other" },
		"no room to remember": func(s *stack) { s.forget = errors.New("the disk is full") },
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack()
			change(s)
			run(t, s, func(w *Watcher) {
				s.play(at("1", 40, 90))
				s.play()
				s.read(t)
				got, err := w.Status(t.Context())
				if err != nil || got.On != (s.forget != nil) {
					t.Errorf("got %+v, %v", got, err)
				}
			})
		})
	}
}

func TestSwitch(t *testing.T) {
	s := newStack()
	s.set, s.takes = Settings{}, time.Hour
	run(t, s, func(w *Watcher) {
		if err := w.Set(t.Context(), true, 5e9); err != nil {
			t.Fatal(err)
		}
		if want := (Settings{Stack: "media", On: true, Limit: 5e9}); s.set != want {
			t.Errorf("saved %+v", s.set)
		}
		s.play(at("1", 40, 90))
		s.play()
		time.Sleep(time.Minute)
		s.read(t, "1")
		// Switching it off ends the read at once.
		if err := w.Set(t.Context(), false, 5e9); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if s.halted != 1 {
			t.Error("it went on reading")
		}
		s.why = "The mount keeps nothing of what was read"
		time.Sleep(fresh)
		var no engine.Refusal
		if err := w.Set(t.Context(), true, 0); !errors.As(err, &no) || string(no) != s.why+"." || s.set.On {
			t.Errorf("got %v", err)
		}
	})
}

// A speed test must have the mount for itself.
func TestPause(t *testing.T) {
	s := newStack()
	s.takes = time.Minute
	run(t, s, func(w *Watcher) {
		s.play(at("1", 40, 90))
		s.do(func() { s.playing = nil })
		time.Sleep(often + 5*time.Second)
		resume := w.Pause()
		s.do(func() {
			if s.halted != 1 {
				t.Error("the read still ran")
			}
		})
		time.Sleep(time.Hour)
		s.read(t, "1")
		resume()
		time.Sleep(2 * time.Minute)
		s.read(t, "1", "1")
		shows(t, w, "stopped 1+")
	})
}

func TestReadThatFails(t *testing.T) {
	s := newStack()
	s.fails = errors.New("it broke")
	run(t, s, func(w *Watcher) {
		s.play(at("1", 40, 90))
		s.play()
		time.Sleep(time.Hour)
		shows(t, w, "stopped 1")
		s.read(t, "1")
		// It is on disk now, so there is nothing to do.
		s.do(func() { s.fails = engine.ErrNoNeed })
		s.play(at("2", 1, 90))
		s.play()
		shows(t, w, "")
	})
}

func TestListStaysShort(t *testing.T) {
	var s State
	s.add(episode("4"), Next, time.Now())
	s.add(episode("5"), Next, time.Now())
	if len(s.Films) != 1 || s.Films[0].ID != "5" {
		t.Errorf("a series is there twice: %+v", s.Films)
	}
	for i := range 9 {
		s.add(engine.Upcoming{Container: "films", ID: fmt.Sprint("film", i)}, Stopped, time.Now())
	}
	if len(s.Films) != mostFilms || s.Films[0].ID != "film8" {
		t.Errorf("got %+v", s.Films)
	}
}
