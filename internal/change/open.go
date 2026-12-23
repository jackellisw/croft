package change

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// setLogin gives an app a login that Croft can't sign in with to try it out. It
// leaves one that is there already alone.
func (c Changer) setLogin(ctx context.Context, client http.Client, door engine.Door, step engine.Step, there bool, app string) error {
	e, l := *step.Entry, *step.Entry.Login
	has := already{fmt.Errorf("%s has a login already, so Croft left it as it is", e.App)}
	var answer any
	var err error
	if e.List != "" && !l.Closed {
		if answer, _, err = list(ctx, client, door, e); err != nil {
			return err
		}
		mine, err := e.FindNow(answer)
		if err != nil {
			return err
		}
		if there && mine != nil && len(l.Now) > 0 {
			c.Tell(e.App + " has a login with that name already, so Croft left its password as it is.")
			return nil
		}
	}
	if there {
		return has
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	in := visit{c: c, client: client, app: app, e: e, hide: c.keys(e, door)}
	for _, r := range l.Before {
		if err := in.must(ctx, door, r); err != nil {
			return err
		}
	}
	body, err := e.WithCode(e.Body, door.Code)
	if err != nil {
		return err
	}
	if body, err = e.Fill(body, c.Typed, nil); err != nil {
		return refused{err}
	}
	if e.Method() == http.MethodPut {
		if body, err = engine.Over(answer, body); err != nil {
			return err
		}
	}
	status, _, said, err := in.send(ctx, door, e.Call(), body)
	taken := l.Taken != 0 && status == l.Taken
	switch {
	case err != nil:
		return err
	case good(status), taken:
	case status >= 500:
		return fmt.Errorf("%s answered with HTTP status %d%s", e.App, status, said)
	default:
		return refused{fmt.Errorf("%s didn't accept your login, and answered with HTTP status %d%s", e.App, status, said)}
	}
	for _, r := range l.Then { // Croft may have been cut off before these.
		if err := in.must(ctx, door, r); err != nil {
			return err
		}
	}
	if taken {
		return has
	}
	return c.tookLogin(ctx, client, step)
}

// tookLogin makes sure that an app has the login that it accepted. It can make
// itself a new key at that moment, so Croft reads that again.
func (c Changer) tookLogin(ctx context.Context, client http.Client, step engine.Step) error {
	e := *step.Entry
	if e.List == "" {
		return nil
	}
	client.CheckRedirect = engine.SameApp
	var why error
	for {
		door, err := c.Open(ctx, step.Container)
		var answer, mine any
		if err == nil {
			answer, _, err = list(ctx, client, door, e)
		}
		if err == nil {
			mine, err = e.FindNow(answer)
		}
		switch {
		case err == nil && mine != nil:
			return nil
		case err == nil:
			err = fmt.Errorf("%s took your login, but it doesn't have one now", e.App)
		}
		if why == nil || ctx.Err() == nil { // The time can run out during a call, and that says less.
			why = err
		}
		select {
		case <-ctx.Done():
			return refused{why} // A second try would find Croft's own login, and take it for somebody else's.
		case <-time.After(c.Pause):
		}
	}
}

// openUp opens each app to the network that is sure to ask for a login. The
// others stay on this machine, and that is no reason to stop.
func (c Changer) openUp(ctx context.Context, step engine.Step, closed shut) (*missed, error) {
	o := step.Opening
	var ports, left []string
	for _, g := range o.Gates {
		no, known := closed[g.Container]
		if !no && c.asks(ctx, g, known) {
			ports = append(ports, g.Ports...)
		} else {
			left = append(left, g.App)
		}
	}
	if len(ports) > 0 {
		if err := openPorts(*o, ports); err != nil {
			return nil, err
		}
	}
	if len(left) == 0 {
		return nil, nil
	}
	them, open := "it", "opens"
	if len(left) > 1 {
		them, open = "they", "open"
	}
	return &missed{
		say:  fmt.Sprintf("%s still %s only on the server itself, because Croft isn't sure that %s would ask for a login.", engine.Names(left), open, them),
		todo: "Choose a login in " + engine.Names(left) + ". Then choose Open on my network on its page in Croft.",
	}, nil
}

// closes reports whether a step opens only apps in which Croft got no login, or
// is the start of the stack right after that.
func (s shut) closes(steps []engine.Step, at int) bool {
	if steps[at].Do == engine.ComposeAll && at > 0 {
		at--
	}
	o := steps[at].Opening
	return o != nil && !slices.ContainsFunc(o.Gates, func(g engine.Gate) bool { return !s[g.Container] })
}

func openPorts(o engine.Opening, ports []string) error {
	now, err := os.ReadFile(o.Path)
	if err != nil {
		return unchanged{err}
	}
	if !engine.Sealed(now) {
		return unchanged{fmt.Errorf("someone changed %s in the meantime", o.Path)}
	}
	return replace(engine.File{Path: o.Path, Text: engine.Opened(string(now), ports), UID: o.UID, GID: o.GID}, 0o644)
}

// asks reports whether an app has a login and gives nothing to a stranger. known
// means that Croft made the login, or saw it, in this plan.
func (c Changer) asks(ctx context.Context, g engine.Gate, known bool) bool {
	if !known && g.Has.List == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, c.Settle)
	defer cancel()
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}
	for {
		sure, err := c.refusesStrangers(ctx, client, g, known)
		if sure || errors.Is(err, errNoLogin) {
			return sure
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(c.Pause): // It may still be starting.
		}
	}
}

var errNoLogin = errors.New("it has no login")

func (c Changer) refusesStrangers(ctx context.Context, client http.Client, g engine.Gate, known bool) (bool, error) {
	door, err := c.Open(ctx, g.Container)
	if err != nil {
		return false, err
	}
	stranger := engine.Door{URL: door.URL, Host: door.Host}
	if !known {
		asks := door
		if g.Has.Login.Closed {
			asks = stranger // With a key, such an app answers as if it had no login.
		}
		there, _, err := hasLogin(ctx, client, asks, g.Has)
		if err != nil {
			return false, err
		}
		if !there {
			return false, errNoLogin
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := send(ctx, client, stranger, http.MethodGet, stranger.URL+g.Try, nil, false)
	if err != nil {
		return false, err
	}
	defer func() { _ = res.Body.Close() }()
	return g.Refuses(res), nil
}
