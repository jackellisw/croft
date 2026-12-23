package approval

import (
	"context"
	"errors"
	"sync"
	"time"
)

const (
	// tries is how many wrong passwords in a row are fine. After that, each one
	// costs a wait.
	tries = 5
	wait  = 30 * time.Second
	// strangers is how many wrong ones all the devices that haven't signed in may
	// send together. After that, they get another one every refill. One device
	// alone can't use them up, because of the wait.
	strangers = 30
	refill    = 10 * time.Second
	// forget is how long a wrong one counts.
	forget = 10 * time.Minute
)

// Who types a password. The zero value is somebody on the machine itself.
type Who struct {
	Name string
	// Stranger means that nobody has signed in there yet.
	Stranger bool
}

type whoKey struct{}

// As says who sent a request.
func As(ctx context.Context, who Who) context.Context {
	return context.WithValue(ctx, whoKey{}, who)
}

func from(ctx context.Context) Who {
	who, _ := ctx.Value(whoKey{}).(Who)
	return who
}

// Guesses makes guessing the password slow, wherever it is typed. Each sender
// waits for its own mistakes, so a stranger can't lock the owner out. The zero
// value is ready.
type Guesses struct {
	mu sync.Mutex
	by map[Who]*mistakes
	// level is how many wrong ones the strangers have used, as of then.
	level float64
	then  time.Time
}

type mistakes struct {
	wrong int
	last  time.Time
}

// Try calls check, unless this sender has to wait. It counts a wrong password.
// Only one runs at a time, so many guesses at once don't get past the count.
func (g *Guesses) Try(ctx context.Context, now time.Time, check func() error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	who := from(ctx)
	g.level = max(0, g.level-float64(now.Sub(g.then))/float64(refill))
	g.then = now
	for other, m := range g.by {
		if now.Sub(m.last) > forget {
			delete(g.by, other)
		}
	}
	m := g.by[who]
	if m != nil && m.wrong >= tries && now.Before(m.last.Add(wait)) || who.Stranger && g.level > strangers-1 {
		return ErrTooOften
	}
	err := check()
	switch {
	case err == nil:
		delete(g.by, who)
	case errors.Is(err, ErrWrong):
		if m == nil {
			if g.by == nil {
				g.by = map[Who]*mistakes{}
			}
			m = &mistakes{}
			g.by[who] = m
		}
		m.wrong++
		m.last = now
		if who.Stranger {
			g.level++
		}
	}
	return err
}
