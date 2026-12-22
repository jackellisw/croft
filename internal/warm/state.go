package warm

import (
	"slices"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

const (
	// mostFilms is how many films Croft keeps an eye on.
	mostFilms = 5
	// mostTries is how often Croft reads one of them. It ends the reading of a
	// film that nobody goes on with, while others keep pushing it out.
	mostTries = 5
	// forgotten is when nobody will go on with it.
	forgotten = 7 * 24 * time.Hour
	// near is how far apart two places can be that one read makes ready.
	near = time.Minute
)

// A Reason is what somebody did, so that Croft expects a film to play.
type Reason string

// The reasons.
const (
	Next    Reason = "next"
	Stopped Reason = "stopped"
	Arrived Reason = "arrived"
)

// A Film is one that somebody is likely to play.
type Film struct {
	engine.Upcoming
	Reason Reason    `json:"reason"`
	Added  time.Time `json:"added"`
	// Warmed is when Croft last read it. It is zero if it never did.
	Warmed time.Time   `json:"warmed,omitzero"`
	Kept   engine.Kept `json:"kept"`
	// Gone means that something can have pushed it out since.
	Gone bool `json:"gone,omitempty"`
	// Due means that somebody did something since the last read.
	Due   bool `json:"due,omitempty"`
	Tries int  `json:"tries,omitempty"`
}

// Ready reports whether Croft read the film, and it can still be at hand.
func (f Film) Ready(now time.Time) bool {
	return !f.Warmed.IsZero() && !f.Gone && (f.Kept.For == 0 || now.Before(f.Warmed.Add(f.Kept.For)))
}

func (f Film) is(container, id string) bool { return f.Container == container && f.ID == id }

// State is what Croft remembers, also after a restart. It never says who watched.
type State struct {
	Stack string `json:"stack"`
	// Day is the one that Used is about, on the clock of this machine.
	Day  string `json:"day"`
	Used int64  `json:"used"`
	// Reserved is for a read that isn't over. If Croft is cut off, it counts as used.
	Reserved int64 `json:"reserved,omitempty"`
	// Last is what the last film of this day cost.
	Last  int64  `json:"last,omitempty"`
	Films []Film `json:"films"`
	// Newest has the IDs of what was new at the last look, by container.
	Newest map[string][]string `json:"newest,omitempty"`
}

func today(now time.Time) string { return now.Format(time.DateOnly) }

// roll starts a new day.
func (s *State) roll(now time.Time) {
	if s.Day != today(now) {
		s.Day, s.Used, s.Last = today(now), 0, 0
	}
}

// spend counts bytes on the day that they were read.
func (s *State) spend(n int64, now time.Time) {
	s.roll(now)
	s.Used += n
	s.Reserved = max(0, s.Reserved-n)
}

// add puts a film first, because of what somebody just did.
func (s *State) add(u engine.Upcoming, why Reason, now time.Time) {
	f := Film{Upcoming: u, Reason: why, Added: now, Due: true}
	for _, old := range s.Films {
		if old.is(u.Container, u.ID) && old.Ready(now) && (old.At-u.At).Abs() <= near {
			f.Warmed, f.Kept, f.Tries, f.Due = old.Warmed, old.Kept, old.Tries, false
		}
	}
	s.Films = slices.DeleteFunc(s.Films, func(old Film) bool {
		return old.is(u.Container, u.ID) || old.Container == u.Container && u.Series != "" && old.Series == u.Series
	})
	s.Films = append([]Film{f}, s.Films...)
	s.Films = s.Films[:min(len(s.Films), mostFilms)]
}

func (s *State) drop(container, id string) {
	s.Films = slices.DeleteFunc(s.Films, func(f Film) bool { return f.is(container, id) })
}

func (s *State) film(container, id string) *Film {
	if i := slices.IndexFunc(s.Films, func(f Film) bool { return f.is(container, id) }); i >= 0 {
		return &s.Films[i]
	}
	return nil
}
