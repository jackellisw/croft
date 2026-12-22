package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/warm"
)

// A Warmer warms up what's next. A warm.Watcher does.
type Warmer interface {
	Status(ctx context.Context) (warm.Status, error)
	Set(ctx context.Context, on bool, limit int64) error
	// Pause keeps it from reading until resume.
	Pause() (resume func())
}

const gigabyte = 1_000_000_000

// limits are the ones on the page, in GB a day.
var limits = []int{0, 1, 5}

// Warm says how the warm up is doing.
func (p Pages) Warm(ctx context.Context) (api.Warm, error) {
	s, err := p.Warmer.Status(ctx)
	if err != nil {
		return api.Warm{}, err
	}
	found := api.Warm{
		Shown: s.Streams, Can: s.Cant == "", Line: warmLine(s), Used: usedLine(s), Films: []api.WarmFilm{},
		WarmWish: api.WarmWish{On: s.On, Limit: int(s.Limit / gigabyte)},
	}
	for _, f := range s.Films {
		found.Films = append(found.Films, api.WarmFilm{Title: f.Title, Why: reason(f), Ready: f.Ready(time.Now())})
	}
	return found, nil
}

// SetWarm switches the warm up on or off.
func (p Pages) SetWarm(ctx context.Context, wish api.WarmWish) (api.Warm, error) {
	if !slices.Contains(limits, wish.Limit) {
		return api.Warm{}, api.Refusal("Choose one of the limits on the page.")
	}
	err := p.Warmer.Set(ctx, wish.On, int64(wish.Limit)*gigabyte)
	var no engine.Refusal
	if errors.As(err, &no) {
		return api.Warm{}, api.Refusal(no)
	} else if err != nil {
		return api.Warm{}, err
	}
	return p.Warm(ctx)
}

func warmLine(s warm.Status) string {
	switch {
	case s.Cant != "":
		return s.Cant
	case !s.On:
		return "Loads the start early, so it plays at once"
	case s.Blind:
		return "Waits, because Croft can't see what plays"
	default:
		return "Waits while something plays"
	}
}

func usedLine(s warm.Status) string {
	used := fmt.Sprintf("%d MB used today", (s.Used+999_999)/1_000_000)
	if s.Used >= gigabyte/10 {
		used = strconv.FormatFloat(float64((s.Used+gigabyte/20)/(gigabyte/10))/10, 'f', -1, 64) + " GB used today"
	}
	if s.Full {
		return used + ", goes on tomorrow"
	}
	return used
}

func reason(f warm.Film) string {
	switch f.Reason {
	case warm.Next:
		return "Next episode"
	case warm.Arrived:
		return "Arrived from a request"
	default:
		if f.Near {
			return "You stopped near " + clock(f.At)
		}
		return "You stopped at " + clock(f.At)
	}
}

// clock shows a place in a film the way that a player does.
func clock(at time.Duration) string {
	s := int(at.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
