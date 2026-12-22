package warm

import (
	"context"
	"reflect"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// Status is what the page shows.
type Status struct {
	// Streams is false if there is nothing here to warm up.
	Streams bool
	// Cant says why a warm up can't help. It is empty if it can.
	Cant string
	On   bool
	// Blind means that Croft can't see what plays, so it waits.
	Blind bool
	Limit int64
	// Used is what Croft read today, and Full means that it goes on tomorrow.
	Used  int64
	Full  bool
	Films []Film
}

// Status says how the warm up is doing. It reads no film.
func (w *Watcher) Status(ctx context.Context) (Status, error) {
	v, err := w.view(ctx)
	if err != nil {
		return Status{}, err
	}
	set, err := w.Load()
	if err != nil {
		return Status{}, err
	}
	if err := w.recall(ctx); err != nil {
		return Status{}, err
	}
	found := Status{Streams: v.streams, Cant: v.why}
	if set.Stack == v.stack {
		found.On, found.Limit = set.On, set.Limit
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.state.roll(time.Now())
	found.Used = w.state.Used
	if found.On {
		found.Blind, found.Full = w.blind, full(*w.state, set.Limit)
		if w.state.Stack == v.stack {
			found.Films = append(found.Films, w.state.Films...)
		}
	}
	return found, nil
}

// view looks at the stack, but not each time that the page asks.
func (w *Watcher) view(ctx context.Context) (view, error) {
	w.mu.Lock()
	v := w.seen
	w.mu.Unlock()
	if !v.at.IsZero() && time.Since(v.at) < fresh {
		return v, nil
	}
	eyes, stack, err := w.Open(ctx)
	if err != nil {
		return view{}, err
	}
	v = view{at: time.Now(), stack: stack}
	v.streams, v.why = eyes.Helps(ctx)
	if ctx.Err() != nil {
		return view{}, ctx.Err()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.seen = v
	return v, nil
}

// Set switches the warm up on or off. Switching it on is the yes to read films.
func (w *Watcher) Set(ctx context.Context, on bool, limit int64) error {
	v, err := w.view(ctx)
	if err != nil {
		return err
	}
	if on && !v.streams {
		return engine.Refusal("There are no streamed films to warm up here.")
	}
	if on && v.why != "" {
		return engine.Refusal(v.why + ".")
	}
	return w.save(Settings{Stack: v.stack, On: on, Limit: limit})
}

// StartOn switches it on for a stack that Croft just set up, and whose review
// said so.
func (w *Watcher) StartOn(stack string) error { return w.save(Settings{Stack: stack, On: true}) }

func (w *Watcher) save(set Settings) error {
	if err := w.Save(set); err != nil {
		return err
	}
	w.mu.Lock()
	w.seen = view{}
	if !set.On {
		w.halt()
	}
	w.mu.Unlock()
	w.hurry()
	return nil
}

func same(a, b State) bool { return reflect.DeepEqual(a, b) }
