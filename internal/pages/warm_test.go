package pages

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/warm"
)

type fakeWarmer struct {
	warm.Status
	set    []warm.Settings
	paused int
	no     error
}

func (f *fakeWarmer) Pause() func() { f.paused++; return func() { f.paused-- } }

type warmer struct{ *fakeWarmer }

func (w warmer) Status(context.Context) (warm.Status, error) { return w.fakeWarmer.Status, nil }
func (w warmer) Set(_ context.Context, on bool, limit int64) error {
	w.set = append(w.set, warm.Settings{On: on, Limit: limit})
	return w.no
}

func TestWarmWords(t *testing.T) {
	for _, tt := range []struct {
		status     warm.Status
		line, used string
	}{
		{warm.Status{}, "Loads the start early, so it plays at once", "0 MB used today"},
		{warm.Status{On: true, Used: 1}, "Waits while something plays", "1 MB used today"},
		{warm.Status{On: true, Used: 12_400_000}, "Waits while something plays", "13 MB used today"},
		{warm.Status{On: true, Used: 249_000_000}, "Waits while something plays", "0.2 GB used today"},
		{warm.Status{On: true, Used: 999_000_000, Full: true}, "Waits while something plays", "1 GB used today, goes on tomorrow"},
		{warm.Status{On: true, Blind: true, Used: 5_120_000_000}, "Waits, because Croft can't see what plays", "5.1 GB used today"},
		{warm.Status{On: true, Cant: "Mount keeps nothing of what was read"}, "Mount keeps nothing of what was read", "0 MB used today"},
	} {
		got, err := Pages{Warmer: warmer{&fakeWarmer{Status: tt.status}}}.Warm(t.Context())
		if err != nil || got.Line != tt.line || got.Used != tt.used || got.Can != (tt.status.Cant == "") || got.On != tt.status.On {
			t.Errorf("got %+v, %v, want %q and %q", got, err, tt.line, tt.used)
		}
	}
}

func TestWarmFilms(t *testing.T) {
	now := time.Now()
	film := func(why warm.Reason, at time.Duration, near bool) warm.Film {
		return warm.Film{Upcoming: engine.Upcoming{Title: "A", At: at, Near: near}, Reason: why}
	}
	ready, old, gone := film(warm.Next, 0, false), film(warm.Arrived, 0, false), film(warm.Stopped, 372*time.Second, false)
	ready.Warmed, old.Warmed, gone.Warmed = now, now.Add(-2*time.Hour), now
	old.Kept.For, gone.Gone = time.Hour, true
	got, err := Pages{Warmer: warmer{&fakeWarmer{Status: warm.Status{Films: []warm.Film{ready, old, gone, film(warm.Stopped, 3723*time.Second, true)}}}}}.Warm(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []api.WarmFilm{
		{Title: "A", Why: "Next episode", Ready: true},
		{Title: "A", Why: "Arrived from a request"},
		{Title: "A", Why: "You stopped at 6:12"},
		{Title: "A", Why: "You stopped near 1:02:03"},
	} {
		if got.Films[i] != want {
			t.Errorf("got %+v, want %+v", got.Films[i], want)
		}
	}
}

func TestSetWarm(t *testing.T) {
	f := &fakeWarmer{}
	p := Pages{Warmer: warmer{f}}
	var no api.Refusal
	if _, err := p.SetWarm(t.Context(), api.WarmWish{On: true, Limit: 3}); !errors.As(err, &no) || len(f.set) != 0 {
		t.Errorf("a limit that isn't on the page: %v, %v", err, f.set)
	}
	if _, err := p.SetWarm(t.Context(), api.WarmWish{On: true, Limit: 5}); err != nil || f.set[0] != (warm.Settings{On: true, Limit: 5e9}) {
		t.Errorf("got %v, %v", err, f.set)
	}
	f.no = engine.Refusal("Mount keeps nothing.")
	if _, err := p.SetWarm(t.Context(), api.WarmWish{On: true}); !errors.As(err, &no) || string(no) != "Mount keeps nothing." {
		t.Errorf("got %v", err)
	}
}
