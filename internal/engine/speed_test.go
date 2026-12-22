package engine_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
)

const filmSize = 40 << 20

const filmRules = `follow:
- kind: film
  call: newest
  each: items
  ids: {numbers: {at: id}}
  titles: [name]
  year: year
  file: path
  has: "Player has {item}."
  lacks: {say: "Player doesn't list {item}."}
`

// A read is a part of a film that something read.
type read struct {
	path        string
	first, last int64
}

// timed is a healthy stack with one streamed film and one on disk, where every
// read is written down.
type timed struct {
	*stack
	mu    sync.Mutex
	reads []read
}

func newTimed() *timed {
	s := &timed{stack: healthy()}
	s.checks = filmRules
	s.answers["/newest"] = `{"items":[{"id":1,"name":"Disk Film","path":"/library/b.mkv"},{"id":2,"name":"A Film","year":2010,"path":"/library/a/film.mkv"}]}`
	s.answers["/file/1"], s.answers["/file/2"] = "", ""
	s.film = s.serve(func(int64) time.Duration { return 0 })
	s.part = func(path string, offset, length int64) (mounts.Part, mounts.State) {
		s.note(path, offset, offset+length-1)
		return mounts.Part{First: time.Millisecond, Size: filmSize}, mounts.Live
	}
	return s
}

func (s *timed) note(path string, first, last int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads = append(s.reads, read{path, first, last})
}

// serve sends parts of a film. wait says how long the part at an offset takes.
func (s *timed) serve(wait func(offset int64) time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var first, last int64
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last); err != nil {
			http.Error(w, "no range", http.StatusBadRequest)
			return
		}
		s.note(r.URL.Path, first, last)
		time.Sleep(max(wait(first), 5*time.Millisecond))
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, filmSize))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.CopyN(w, zeros{}, last-first+1)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func (s *timed) measure(t *testing.T, before ...engine.Speed) (engine.Speed, error) {
	t.Helper()
	return engine.MeasureSpeed(t.Context(), s.config(t, s.packs(t)...), before)
}

func (s *timed) mustMeasure(t *testing.T, before ...engine.Speed) engine.Speed {
	t.Helper()
	got, err := s.measure(t, before...)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func sum(parts []engine.Share) (total time.Duration) {
	for _, p := range parts {
		total += p.Took
	}
	return total
}

func names(parts []engine.Share) string {
	var all []string
	for _, p := range parts {
		all = append(all, p.Name)
	}
	return strings.Join(all, " | ")
}

func TestSpeed(t *testing.T) {
	s := newTimed()
	s.film = s.serve(func(offset int64) time.Duration {
		if offset == 0 {
			return 80 * time.Millisecond
		}
		return 20 * time.Millisecond
	})
	got := s.mustMeasure(t)
	if got.Film != "A Film (2010)" || got.App != "Player" || got.Container != "films" || got.Place != "source" {
		t.Errorf("tested %+v", got)
	}
	// The first read and a later one are two numbers.
	if got.First < 80*time.Millisecond || got.Later < 20*time.Millisecond || got.Later >= got.First || got.Skip < 20*time.Millisecond || got.Slowest < got.Skip {
		t.Errorf("times are %+v", got)
	}
	if got.Mbit <= 0 {
		t.Errorf("the long read gave %v", got.Mbit)
	}
	if start := got.StartParts(); names(start) != "Provider | Player | Only the first time" || sum(start) != got.First {
		t.Errorf("start is %+v, and the whole is %s", start, got.First)
	}
	if skip := got.SkipParts(); names(skip) != "Provider | Player" || sum(skip) != got.Skip {
		t.Errorf("skip is %+v, and the whole is %s", skip, got.Skip)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reads[0] != (read{"/file/2", 0, 64<<10 - 1}) {
		t.Errorf("the first read was %+v, not the start of the film", s.reads[0])
	}
	if s.reads[1].path != "/file/2" {
		t.Errorf("the later read was not through the player: %+v", s.reads[1])
	}
	total := int64(0)
	for i, r := range s.reads {
		total += r.last - r.first + 1
		if r.first < 0 || r.last >= filmSize {
			t.Errorf("read %+v, which is outside the film", r)
		}
		for _, other := range s.reads[:i] {
			if r.first <= other.last && other.first <= r.last {
				t.Errorf("read the same place twice: %+v and %+v", other, r)
			}
		}
	}
	if len(s.reads) != 9 || total != got.Read {
		t.Errorf("%d reads of %d bytes in all, and Croft says %d", len(s.reads), total, got.Read)
	}
	for _, call := range s.calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Errorf("sent %s", call)
		}
	}
	for _, r := range s.reads {
		if strings.HasPrefix(r.path, "/srv") && r.path != "/srv/mnt/remote/a/film.mkv" {
			t.Errorf("read %s on this machine", r.path)
		}
	}
}

func TestSpeedWithoutTheMount(t *testing.T) {
	for name, part := range map[string]func(string, int64, int64) (mounts.Part, mounts.State){
		"not allowed": func(string, int64, int64) (mounts.Part, mounts.State) { return mounts.Part{}, mounts.Denied },
		"another file": func(string, int64, int64) (mounts.Part, mounts.State) {
			return mounts.Part{First: 1, Size: 7}, mounts.Live
		},
		"not faster at all": func(string, int64, int64) (mounts.Part, mounts.State) {
			return mounts.Part{First: time.Minute, Size: filmSize}, mounts.Live
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTimed()
			s.part = part
			got := s.mustMeasure(t)
			if skip := got.SkipParts(); names(skip) != "Provider and Player" || sum(skip) != got.Skip {
				t.Errorf("skip is %+v", skip)
			}
			if start := got.StartParts(); !strings.HasPrefix(names(start), "Provider and Player") || sum(start) != got.First {
				t.Errorf("start is %+v", start)
			}
			if !slices.ContainsFunc(got.Notes, func(n string) bool { return strings.Contains(n, "together") }) {
				t.Errorf("nothing says why the two are together: %q", got.Notes)
			}
		})
	}
}

// Only a first read that is slower shows that starting costs something extra.
func TestSpeedOfAFastStart(t *testing.T) {
	got := engine.Speed{App: "Player", Behind: []string{"Provider"}, Mount: 10, First: 30, Later: 50, Skip: 40}
	if parts := got.StartParts(); names(parts) != "Provider | Player" || sum(parts) != 30 {
		t.Errorf("got %+v", parts)
	}
	got.Mount = 35
	if parts := got.StartParts(); names(parts) != "Provider and Player" || sum(parts) != 30 {
		t.Errorf("got %+v", parts)
	}
}

func TestSpeedPicksTheFilm(t *testing.T) {
	s := newTimed()
	s.answers["/newest"] = `{"items":[{"id":3,"name":"Newest","path":"/library/a/3.mkv"},{"id":1,"name":"Disk Film","path":"/library/b.mkv"},{"id":2,"name":"A Film","path":"/library/a/film.mkv"},{"id":4,"name":"Old Film","path":"/library/a/4.mkv"}]}`
	s.answers["/file/3"], s.answers["/file/4"] = "", ""
	first := s.mustMeasure(t)
	if first.Film != "A Film" {
		t.Errorf("picked %q, not the first streamed film after the newest", first.Film)
	}
	second := s.mustMeasure(t, first)
	third := s.mustMeasure(t, second, first)
	if second.Film != "Old Film" || third.Film != "Newest" {
		t.Errorf("then picked %q and %q, not films that it hadn't read", second.Film, third.Film)
	}
	fourth := s.mustMeasure(t, third, second, first)
	if !slices.ContainsFunc(fourth.Notes, func(n string) bool { return strings.Contains(n, "earlier test") }) {
		t.Errorf("nothing says that an earlier test read the same start: %q", fourth.Notes)
	}
}

func TestSpeedFromDisk(t *testing.T) {
	s := newTimed()
	s.containers = s.containers[:1]
	s.table = s.table[:1]
	s.answers["/newest"] = `{"items":[{"id":1,"name":"Disk Film","path":"/library/b.mkv"}]}`
	got := s.mustMeasure(t)
	if got.Film != "Disk Film" || got.Place != engine.Disk || names(got.SkipParts()) != "Disk | Player" {
		t.Errorf("got %+v", got)
	}
}

// Croft can't see what happened before the test, so it never calls a start cold.
func TestSpeedSaysWhetherItWasQuiet(t *testing.T) {
	has := func(got engine.Speed, text string) bool {
		return slices.ContainsFunc(got.Notes, func(n string) bool { return strings.Contains(n, text) })
	}
	s := newTimed()
	if got := s.mustMeasure(t); !has(got, "can't tell whether") {
		t.Errorf("got %q", got.Notes)
	}
	if got := s.mustMeasure(t, engine.Speed{At: time.Now().Add(-time.Minute)}); !has(got, "a few minutes before") || has(got, "can't tell whether") {
		t.Errorf("just after another test: %q", got.Notes)
	}
	s.extraCalls = "  sessions: {get: /sessions, effect: none}\n"
	s.checks += playingRules
	s.answers["/sessions"] = `[{"device":"TV","how":"file","film":{"kind":"video","name":"A Film"}}]`
	if got := s.mustMeasure(t); !has(got, "was already playing") || has(got, "can't tell whether") {
		t.Errorf("while a film plays: %q", got.Notes)
	}
}

// One app at a time may send more than it was asked for, or never stop.
func TestSpeedStops(t *testing.T) {
	engine.LimitSpeed(t, 100*time.Millisecond, 2*time.Second)
	t.Run("an app that ignores ranges", func(t *testing.T) {
		s := newTimed()
		sent := make(chan int64, 1)
		s.film = func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			n, _ := io.CopyN(w, zeros{}, 1<<30)
			sent <- n
		}
		if _, err := s.measure(t); !errors.As(err, new(engine.Refusal)) {
			t.Errorf("got %v", err)
		}
		if n := <-sent; n > 32<<20 {
			t.Errorf("took %d bytes", n)
		}
	})
	t.Run("an app that sends too much", func(t *testing.T) {
		s := newTimed()
		s.film = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", filmSize))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = io.CopyN(w, zeros{}, 1<<30)
		}
		if got := s.mustMeasure(t); got.Read > filmSize {
			t.Errorf("read %d bytes", got.Read)
		}
	})
	t.Run("a long read that is slow", func(t *testing.T) {
		s := newTimed()
		small := s.film
		s.film = func(w http.ResponseWriter, r *http.Request) {
			var first, last int64
			_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last)
			if last-first < 1<<20 {
				small(w, r)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, filmSize))
			w.WriteHeader(http.StatusPartialContent)
			for r.Context().Err() == nil {
				_, _ = io.CopyN(w, zeros{}, 64<<10)
				w.(http.Flusher).Flush()
				time.Sleep(5 * time.Millisecond)
			}
		}
		if got := s.mustMeasure(t); got.Mbit <= 0 || got.Mbit > 200 {
			t.Errorf("got %v Mbit/s", got.Mbit)
		}
	})
	t.Run("a film that never comes", func(t *testing.T) {
		s := newTimed()
		s.film = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
		start := time.Now()
		if _, err := s.measure(t); !errors.As(err, new(engine.Refusal)) {
			t.Errorf("got %v", err)
		}
		if took := time.Since(start); took > 10*time.Second {
			t.Errorf("it took %s", took)
		}
	})
}

// A long read that breaks off gives no number, and the other numbers stay.
func TestSpeedOfABrokenLongRead(t *testing.T) {
	s := newTimed()
	small := s.film
	s.film = func(w http.ResponseWriter, r *http.Request) {
		var first, last int64
		_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last)
		if last-first < 1<<20 {
			small(w, r)
			return
		}
		panic(http.ErrAbortHandler)
	}
	got := s.mustMeasure(t)
	if got.Mbit != 0 || got.First == 0 || !slices.ContainsFunc(got.Notes, func(n string) bool { return strings.Contains(n, "long read") }) {
		t.Errorf("got %+v", got)
	}
}

func TestSpeedCantTest(t *testing.T) {
	tests := []struct {
		name string
		sick func(*timed)
		want string
	}{
		{"no media server", func(s *timed) { s.containers = s.containers[1:] }, "Croft found no media server to test with."},
		{"a stopped media server", func(s *timed) { s.containers[0]["State"] = map[string]any{"Running": false} }, "Player isn't running."},
		{"no films", func(s *timed) { s.answers["/newest"] = `{"items":[]}` }, "Player has no films yet."},
		{"no key", func(s *timed) { s.key = "" }, "Croft needs a key for Player."},
		{"films in a place that Croft can't see", func(s *timed) {
			s.answers["/newest"] = `{"items":[{"id":1,"name":"A","path":"/elsewhere/a.mkv"}]}`
		}, "Croft couldn't find a film to test with."},
		{"a small film", func(s *timed) { s.film = nil; s.answers["/file/1"], s.answers["/file/2"] = "short", "short" }, "The films that Croft tried are too small to test with."},
		{"a film that doesn't open", func(s *timed) {
			s.film = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }
		}, "Player couldn't read A Film (2010). It answered with HTTP status 500."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTimed()
			tt.sick(s)
			if _, err := s.measure(t); err == nil || err.Error() != tt.want {
				t.Errorf("got %v, want %s", err, tt.want)
			}
		})
	}
}

func TestSpeedStoppedByThePerson(t *testing.T) {
	s := newTimed()
	ctx, stop := context.WithCancel(t.Context())
	s.film = func(_ http.ResponseWriter, r *http.Request) { stop(); <-r.Context().Done() }
	if _, err := engine.MeasureSpeed(ctx, s.config(t, s.packs(t)...), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

func TestSpeedNeedsAYes(t *testing.T) {
	s := newTimed()
	s.media = false
	if _, err := s.measure(t); err == nil || len(s.calls) != 0 {
		t.Errorf("got %v after the calls %q", err, s.calls)
	}
}
