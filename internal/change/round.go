package change

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// longRound is how long an app gets for something that depends on how much there is.
const longRound = time.Hour

// send makes the calls of a round. It looks before each try, so that nothing
// which is done already happens twice.
func (c Changer) send(ctx context.Context, step engine.Step) error {
	r := *step.Round
	limit := c.Settle
	if r.Long {
		limit = max(c.Settle, min(longRound, c.Longest))
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}
	sent := false
	var last error
	for {
		again, err := c.sendOnce(ctx, client, step.Container, r, &sent)
		if err == nil || !again {
			return err
		}
		if last == nil || ctx.Err() == nil {
			last = err // One that comes after the time is up says only that.
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(c.Pause):
		}
	}
}

// sendOnce tries once. again means that a moment later it could work, or that
// the app is still busy with it.
func (c Changer) sendOnce(ctx context.Context, client http.Client, container string, r engine.Round, sent *bool) (again bool, err error) {
	door, err := c.Open(ctx, container)
	if err != nil {
		return true, err
	}
	if r.Late != "" && door.Header == "" && door.Param == "" {
		return true, errors.New(r.Late)
	}
	v := visit{c: c, client: client, app: door.URL, e: engine.Entry{App: r.App}, hide: []string{door.Key, door.Value}}
	v.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	var item any
	if r.List != "" {
		answer, app, err := list(ctx, client, door, engine.Entry{App: r.App, List: r.List})
		if err != nil {
			return true, err
		}
		v.app = app
		if err := r.Safe(answer); err != nil {
			return false, err
		}
		if item, err = r.Entry(answer); err != nil {
			return true, err
		}
	}
	if !r.Finished(item) && !*sent {
		for _, call := range r.Send {
			if again, err := v.round(ctx, door, call, item); err != nil {
				return again, err
			}
		}
		*sent = true
		if len(r.Done) > 0 {
			return true, fmt.Errorf("%s didn't finish it in time, or it went wrong there", r.App)
		}
	}
	if len(r.Done) > 0 && !r.Finished(item) {
		return true, fmt.Errorf("%s didn't finish it in time, or it went wrong there", r.App)
	}
	for _, call := range r.Then {
		if again, err := v.round(ctx, door, call, item); err != nil {
			return again, err
		}
	}
	return false, nil
}

// round makes one call of a round. An app that says it is doing this already is fine.
func (v *visit) round(ctx context.Context, door engine.Door, call engine.Request, item any) (again bool, err error) {
	if call, err = call.WithKey(door.Key); err != nil {
		return true, err
	}
	if call, err = call.On(item); err != nil {
		return false, err
	}
	status, _, said, err := v.call(ctx, door, call)
	switch {
	case err != nil:
		return true, err
	case good(status) || status == http.StatusConflict:
		return false, nil
	}
	return status >= 500, fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
}

// film makes sure that a media server plays a film. It changes nothing.
func (c Changer) film(ctx context.Context, step engine.Step) error {
	if err := c.Plays(ctx, step.Container); err != nil {
		return unchanged{fmt.Errorf("croft couldn't play a film with %s: %w", step.Film.App, err)}
	}
	return nil
}
