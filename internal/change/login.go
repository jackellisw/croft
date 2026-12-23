package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
)

// shut are the containers in which Croft got no login.
type shut map[string]bool

// blocks reports whether a step needs a login that Croft didn't get.
func (s shut) blocks(step engine.Step) bool {
	return step.Entry != nil && slices.ContainsFunc(step.Entry.Needs, func(name string) bool { return s[name] })
}

// A missed is a step that the rest of the stack works without. say is why it
// didn't work, and todo what the person does now. Both can be empty.
type missed struct{ say, todo string }

// attempt does a step, unless it needs a login that Croft didn't get. It returns
// what is left if the rest of the stack works without the step.
func (c Changer) attempt(ctx context.Context, step engine.Step, closed shut) (*missed, error) {
	if closed.blocks(step) {
		return new(closed.skip(step)), nil
	}
	err := c.do(ctx, step)
	if no, ok := errors.AsType[refused](err); ok {
		return new(closed.miss(step, no)), nil
	}
	return nil, err
}

// miss says what a step that didn't work leaves to the person. It also
// remembers a login that Croft didn't get.
func (s shut) miss(step engine.Step, no refused) missed {
	e := step.Entry
	said := no.Error()
	say := strings.ToUpper(said[:1]) + said[1:] + "."
	if e.Login != nil {
		s[step.Container] = true
		return missed{say, e.Login.Else}
	}
	return missed{say + " You can still add it in " + e.App + " yourself.", ""}
}

// skip is miss for a step that Croft doesn't even try. What a person does about
// the login of an app covers the rest of that app.
func (s shut) skip(step engine.Step) missed {
	e := step.Entry
	switch {
	case e.Login != nil:
		s[step.Container] = true
		return missed{todo: e.Login.Else}
	case s[step.Container]:
		return missed{}
	default:
		return missed{say: fmt.Sprintf("Croft couldn't add %s to %s without that login. You can still add it in %s yourself.", e.What, e.App, e.App)}
	}
}

// login makes the first login of an app, and Croft's key with it. It can stop
// after any call, and go on from there the next time.
func (c Changer) login(ctx context.Context, client http.Client, door engine.Door, step engine.Step) error {
	e, l := *step.Entry, *step.Entry.Login
	keyed := door
	if l.Key != nil {
		door.Header, door.Value = "", "" // A key that Croft has already may be from an app that was there before.
	}
	answer, app, err := list(ctx, client, door, e)
	if err != nil {
		return err
	}
	there, err := e.Find(answer)
	if err != nil {
		return err
	}
	if there != nil && l.Key != nil && keyed.Header != "" {
		if keys, _, err := list(ctx, client, keyed, engine.Entry{App: e.App, List: l.Key.List}); err == nil && keys != nil {
			return nil // Croft did all this before.
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	in := visit{c: c, client: client, app: app, e: e, hide: c.keys(e, keyed)}
	token := ""
	if there != nil {
		if token, err = in.enter(ctx, door); err != nil {
			return err
		}
	} else if token, err = in.make(ctx, door); err != nil {
		return err
	}
	if l.Key != nil {
		if err := in.key(ctx, door, step.Container, token); err != nil {
			return err
		}
	}
	client.CheckRedirect = engine.SameApp
	if answer, _, err = list(ctx, client, door, e); err != nil {
		return err
	}
	if there, err = e.Find(answer); err == nil && there == nil {
		err = refused{fmt.Errorf("%s took your login, but it isn't set up now", e.App)}
	}
	return err
}

// A visit is what the calls for one login share. hide lists what must never be
// in a message.
type visit struct {
	c      Changer
	client http.Client
	app    string
	e      engine.Entry
	hide   []string
}

// call makes one call. The answer is nil if it isn't JSON.
func (v *visit) call(ctx context.Context, door engine.Door, r engine.Request) (status int, answer any, said string, err error) {
	var body []byte
	if len(r.Body) > 0 {
		if body, err = v.e.Fill(r.Body, v.c.Typed, nil); err != nil {
			return 0, nil, "", refused{err}
		}
	}
	res, err := send(ctx, v.client, door, r.Method, v.app+r.Path, body, false)
	if err != nil {
		return 0, nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	if !good(res.StatusCode) {
		return res.StatusCode, nil, complaint(res.Body, v.hide...), nil
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&answer)
	return res.StatusCode, answer, "", nil
}

func good(status int) bool { return status >= 200 && status <= 299 }

// must is call for one that has to work.
func (v *visit) must(ctx context.Context, door engine.Door, r engine.Request) error {
	status, _, said, err := v.call(ctx, door, r)
	if err == nil && !good(status) {
		err = fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
	}
	return err
}

// make makes the login, and does what the app wants around that. It returns a
// token if it had to sign in to see whose login is there.
func (v *visit) make(ctx context.Context, door engine.Door) (token string, err error) {
	l := v.e.Login
	for _, r := range l.Before {
		if err := v.must(ctx, door, r); err != nil {
			return "", err
		}
	}
	status, _, said, err := v.call(ctx, door, engine.Request{Method: v.e.Method(), Path: v.e.Address(), Body: v.e.Body})
	switch {
	case err != nil:
		return "", err
	case good(status):
	case status == l.Taken:
		// Croft may have come this far before. Otherwise somebody was faster.
		if token, err = v.enter(ctx, door); err != nil {
			if _, no := errors.AsType[refused](err); !no {
				err = fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
			}
			return "", err
		}
	case status < 500:
		return "", refused{fmt.Errorf("%s didn't accept your login, and answered with HTTP status %d%s", v.e.App, status, said)}
	default:
		return "", fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
	}
	for _, r := range l.Then {
		if err := v.must(ctx, door, r); err != nil {
			return "", err
		}
	}
	if token == "" && l.Token != "" {
		return v.enter(ctx, door)
	}
	return token, nil
}

// enter signs in with what the person typed. If the app says no, the login that
// is there is somebody else's.
func (v *visit) enter(ctx context.Context, door engine.Door) (token string, err error) {
	l := v.e.Login
	door.Header, door.Value = "", ""
	if l.As != "" {
		door.Header, door.Value = l.Header, l.As
	}
	status, answer, said, err := v.call(ctx, door, l.Enter)
	switch {
	case err != nil:
		return "", err
	case status >= 500:
		return "", fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
	case !good(status):
		return "", refused{fmt.Errorf("%s has another login already, so Croft left it as it is. If you didn't make it, somebody else was faster", v.e.App)}
	case l.Token == "":
		return "", nil
	}
	if token, err = engine.TextAt(answer, l.Token); err == nil {
		v.hide = append(v.hide, token)
	}
	return token, err
}

// key gets Croft's own key with the token, and keeps it. Then it signs out.
func (v *visit) key(ctx context.Context, door engine.Door, container, token string) error {
	l := v.e.Login
	door.Header, door.Value = l.Header, strings.ReplaceAll(l.Value, "{key}", token)
	find := func() (string, error) {
		answer, _, err := list(ctx, v.client, door, engine.Entry{App: v.e.App, List: l.Key.List})
		if err != nil {
			return "", err
		}
		return l.Key.Find(answer)
	}
	key, err := find()
	if err == nil && key == "" {
		if err = v.must(ctx, door, l.Key.Make); err == nil {
			key, err = find()
		}
	}
	switch {
	case err != nil:
		return err
	case key == "":
		return fmt.Errorf("%s made no key for Croft", v.e.App)
	}
	if err := v.c.Keep(container, key); err != nil {
		return fmt.Errorf("croft couldn't keep its key for %s: %w", v.e.App, err)
	}
	if l.Leave != nil {
		_, _, _, _ = v.call(ctx, door, *l.Leave) // Croft has what it needs, and the token is gone when this ends.
	}
	return nil
}

// chosen fills in what Croft picks from the app's answer to Choose.
func (c Changer) chosen(ctx context.Context, client http.Client, door engine.Door, app string, e engine.Entry, key string, body []byte) ([]byte, error) {
	ask, err := e.WithKey(e.Choose.Body, key)
	if err != nil {
		return nil, err
	}
	res, err := send(ctx, client, door, http.MethodPost, app+e.Choose.Post, ask, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if !good(res.StatusCode) {
		return nil, fmt.Errorf("%s answered with HTTP status %d%s", e.App, res.StatusCode, complaint(res.Body, append(c.keys(e, door), key)...))
	}
	var answer any
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber()
	if err := numbers.Decode(&answer); err != nil {
		return nil, fmt.Errorf("croft doesn't understand the answer from %s", e.App)
	}
	item, err := e.Choose.Pick(answer)
	if err != nil {
		return nil, err
	}
	return engine.FillChosen(body, item)
}

// switched makes sure that an entry which is there is on. Some apps add one
// switched off.
func (c Changer) switched(ctx context.Context, client http.Client, door engine.Door, e engine.Entry) error {
	client.CheckRedirect = engine.SameApp
	answer, app, err := list(ctx, client, door, e)
	if err != nil {
		return err
	}
	there, err := e.Find(answer)
	if err != nil {
		return err
	}
	if there == nil {
		return fmt.Errorf("%s doesn't have %s", e.App, e.What)
	}
	address, body, err := e.SwitchedOn(there)
	if err != nil || address == "" {
		return err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := send(ctx, client, door, http.MethodPut, app+address, body, false)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if !good(res.StatusCode) {
		return c.no(e, res, door)
	}
	return nil
}
