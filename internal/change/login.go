package change

import (
	"cmp"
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

// shut are the containers in which Croft got no login. One with false in it is
// an app that surely has one.
type shut map[string]bool

// blocks reports whether a step needs a login that Croft didn't get.
func (s shut) blocks(step engine.Step) bool {
	return step.Entry != nil && slices.ContainsFunc(step.Entry.Needs, func(name string) bool { return s[name] })
}

// A missed is a step that the rest of the stack works without. say is why it
// didn't work, and todo what the person does now. Both can be empty.
type missed struct {
	say, todo string
	// fine means that there is only something to say.
	fine bool
}

// attempt does a step, unless it needs a login that Croft didn't get. It returns
// what is left if the rest of the stack works without the step.
func (c Changer) attempt(ctx context.Context, step engine.Step, closed shut) (*missed, error) {
	if closed.blocks(step) {
		return new(closed.skip(step)), nil
	}
	if step.Do == engine.OpenUp {
		return c.openUp(ctx, step, closed)
	}
	err := c.do(ctx, step)
	if there, ok := errors.AsType[already](err); ok {
		closed[step.Container] = false
		return &missed{say: there.Error() + ".", fine: true}, nil
	}
	if no, ok := errors.AsType[refused](err); ok {
		return new(closed.miss(step, no)), nil
	}
	if err == nil && step.Entry != nil && step.Entry.Login != nil {
		closed[step.Container] = false
	}
	return nil, err
}

// already is an error about an app that has a login which Croft can't try out.
type already struct{ error }

// miss says what a step that didn't work leaves to the person. It also
// remembers a login that Croft didn't get.
func (s shut) miss(step engine.Step, no refused) missed {
	e := step.Entry
	said := no.Error()
	say := strings.ToUpper(said[:1]) + strings.TrimSuffix(said[1:], ".") + "."
	if step.File != nil {
		return missed{say: say} // The app itself says what a person can do.
	}
	if step.Claim != nil {
		s[step.Container] = true
		return missed{say: say, todo: step.Claim.SignInFirst()}
	}
	if e.Login != nil {
		s[step.Container] = true
		return missed{say: say, todo: e.Login.Else}
	}
	if step.Sharing != nil {
		return missed{say: say} // It says already what a person can do.
	}
	return missed{say: say + " You can still add it in " + e.App + " yourself."}
}

// skip is miss for a step that Croft doesn't even try. What a person does about
// the login of an app covers the rest of that app.
func (s shut) skip(step engine.Step) missed {
	e := step.Entry
	switch {
	case e.Login != nil:
		s[step.Container] = true
		return missed{todo: e.Login.Else}
	case s[step.Container], step.Sharing != nil:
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
	there, app, err := hasLogin(ctx, client, door, e)
	if err != nil {
		return err
	}
	if l.Enter.Path == "" {
		return c.setLogin(ctx, client, door, step, there, app)
	}
	if there && l.Key != nil && keyed.Header != "" {
		if keys, _, err := list(ctx, client, keyed, engine.Entry{App: e.App, List: cmp.Or(l.Key.List, e.List)}); err == nil && keys != nil {
			return nil // Croft did all this before.
		}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	in := visit{c: c, client: client, app: app, e: e, hide: c.keys(e, keyed)}
	if e.KeyOf != "" {
		other, err := c.Open(ctx, e.KeyOf)
		if err != nil {
			return err
		}
		in.key, in.hide = other.Key, append(in.hide, other.Key)
	}
	token := ""
	if there {
		if token, err = in.enter(ctx, door); err != nil {
			return err
		}
	} else if token, err = in.make(ctx, door); err != nil {
		return err
	}
	if l.Key != nil {
		if err := in.makeKey(ctx, door, step.Container, token); err != nil {
			return err
		}
	}
	client.CheckRedirect = engine.SameApp
	if there, _, err = hasLogin(ctx, client, door, e); err == nil && !there {
		err = refused{fmt.Errorf("%s took your login, but it isn't set up now", e.App)}
	}
	return err
}

// hasLogin reports whether an app has a login. It also returns the app's address.
func hasLogin(ctx context.Context, client http.Client, door engine.Door, e engine.Entry) (there bool, app string, err error) {
	if e.List == "" {
		return false, door.URL, nil // Only the call that makes one can tell.
	}
	if known := e.Login.Known; known != nil {
		door.Header, door.Value = "Authorization", basicAuth(*known)
	}
	if !e.Login.Closed {
		answer, app, err := list(ctx, client, door, e)
		if err != nil {
			return false, "", err
		}
		item, err := e.Find(answer)
		return item != nil, app, err
	}
	res, err := send(ctx, client, door, http.MethodGet, door.URL+e.List, nil, false)
	if err != nil {
		return false, "", err
	}
	defer func() { _ = res.Body.Close() }()
	to, _ := res.Location()
	switch {
	case good(res.StatusCode), e.Login.FirstPage != "" && to != nil && res.StatusCode < 400 && strings.HasSuffix(to.Path, e.Login.FirstPage):
		return false, base(res, e.List), nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return true, base(res, e.List), nil
	}
	return false, "", fmt.Errorf("%s answered with HTTP status %d", e.App, res.StatusCode)
}

// A visit is what the calls for one login share. hide lists what must never be
// in a message.
type visit struct {
	c      Changer
	client http.Client
	app    string
	e      engine.Entry
	hide   []string
	// cookie is what the app gave Croft when it signed in, if the app uses one.
	cookie string
	// said is the app's answer to the call that signs in. Croft's own key can need it.
	said any
	// browser keeps the cookies for the calls that send back a form of a page.
	browser *http.Client
	// key is the one of the app that knows the login, if it goes by that.
	key string
}

// call makes one call. The answer is nil if it isn't JSON.
func (v *visit) call(ctx context.Context, door engine.Door, r engine.Request) (status int, answer any, said string, err error) {
	var body []byte
	if len(r.Body) > 0 {
		if body, err = v.e.Fill(r.Body, v.c.Typed, v.said); err != nil {
			return 0, nil, "", refused{err}
		}
		if body, err = v.e.WithKey(body, v.key); err != nil {
			return 0, nil, "", err
		}
	}
	if r.Page {
		return v.page(ctx, door, r, body)
	}
	if r.Sheet != "" {
		status, said, err = v.sheet(ctx, door, r, body)
		return status, nil, said, err
	}
	return v.send(ctx, door, r, body)
}

// send is call for a request that is filled in.
func (v *visit) send(ctx context.Context, door engine.Door, r engine.Request, body []byte) (status int, answer any, said string, err error) {
	extras, err := v.extras(r)
	if err != nil {
		return 0, nil, "", err
	}
	res, err := send(ctx, v.client, door, r.Method, v.app+r.Path, body, r.Form, extras)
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

// opens is call for one that opens a session. It waits for the answer even if the
// time for the rest is up, because Croft can't end a session that it doesn't know.
func (v *visit) opens(ctx context.Context, door engine.Door, r engine.Request) (status int, answer any, said string, err error) {
	if err := ctx.Err(); err != nil {
		return 0, nil, "", err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settingTime)
	defer cancel()
	return v.call(ctx, door, r)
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
	first := v.call
	if l.Cookie != "" {
		first = v.opens // The app signs in whoever makes the login.
	}
	status, _, said, err := first(ctx, door, v.e.Call())
	switch {
	case err != nil:
		return "", err
	case good(status):
	case status == l.Taken:
		// Croft may have come this far before. Otherwise somebody was faster.
		if token, err = v.enter(ctx, door); err != nil {
			if _, no := errors.AsType[refused](err); !no {
				err = fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
			} else if v.e.List != "" && status != http.StatusForbidden && status != http.StatusConflict {
				// Any other status can also be about a name that the app doesn't take.
				if there, _, bad := hasLogin(ctx, v.client, door, v.e); bad == nil && !there {
					err = refused{fmt.Errorf("%s didn't accept your login, and answered with HTTP status %d%s", v.e.App, status, said)}
				}
			}
			return "", err
		}
	case status < 500:
		return "", refused{fmt.Errorf("%s didn't accept your login, and answered with HTTP status %d%s", v.e.App, status, said)}
	default:
		return "", fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
	}
	for _, r := range l.Then {
		then := func() error { return v.must(ctx, door, r) }
		if l.Known != nil { // Another try of it all would find the new login, and leave this out.
			err = v.c.until(ctx, then)
		} else {
			err = then()
		}
		if err != nil {
			return "", err
		}
	}
	if token = cmp.Or(token, v.cookie); token != "" || l.Through {
		return token, nil
	}
	if token, err = v.enter(ctx, door); err != nil {
		if _, no := errors.AsType[refused](err); no {
			err = refused{fmt.Errorf("%s didn't take your login, so Croft can't sign in with it", v.e.App)}
		}
	}
	return token, err
}

// enter signs in with what the person typed. If the app says no, the login that
// is there is somebody else's.
func (v *visit) enter(ctx context.Context, door engine.Door) (token string, err error) {
	l := v.e.Login
	door.Header, door.Value = "", ""
	if l.As != "" {
		door.Header, door.Value = cmp.Or(l.AsHeader, l.Header), l.As
	}
	status, answer, said, err := v.opens(ctx, door, l.Enter)
	switch {
	case err != nil:
		return "", err
	case status >= 500 || status == http.StatusTooManyRequests:
		return "", fmt.Errorf("%s answered with HTTP status %d%s", v.e.App, status, said)
	case !good(status):
		return "", refused{fmt.Errorf("%s has another login already, so Croft left it as it is. If you didn't make it, somebody else was faster", v.e.App)}
	case l.Cookie != "" && v.cookie == "":
		return "", fmt.Errorf("%s let Croft in, but gave it no session", v.e.App)
	case l.Token == "":
		return v.cookie, nil
	}
	v.said = answer
	if token, err = engine.TextAt(answer, l.Token); err == nil {
		v.hide = append(v.hide, token)
	}
	return token, err
}

// makeKey gets Croft's own key with the token, and keeps it. Then it signs out.
func (v *visit) makeKey(ctx context.Context, door engine.Door, container, token string) error {
	l := v.e.Login
	door.Header, door.Value = l.Header, strings.ReplaceAll(l.Value, "{key}", token)
	defer v.leave(ctx, door)
	key, err := v.newKey(ctx, door)
	switch {
	case err != nil:
		return err
	case key == "":
		return fmt.Errorf("%s made no key for Croft", v.e.App)
	}
	if err = v.c.Keep(container, key); err != nil {
		err = fmt.Errorf("croft couldn't keep its key for %s: %w", v.e.App, err)
	}
	if err != nil && l.Key.List == "" {
		return refused{err} // Each new try would leave one more key behind.
	}
	return err
}

// leave makes what Croft got when it signed in worthless. If that doesn't work,
// nobody has it any more once this ends.
func (v *visit) leave(ctx context.Context, door engine.Door) {
	if v.e.Login.Leave == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settingTime) // Also when the time for the rest is up.
	defer cancel()
	_, _, _, _ = v.call(ctx, door, *v.e.Login.Leave)
}

// newKey makes Croft's own key, or finds the one from before if the app shows it.
func (v *visit) newKey(ctx context.Context, door engine.Door) (string, error) {
	l := v.e.Login
	if l.Key.List == "" {
		made := l.Key.Make
		made.Body = []byte(withRandom(string(made.Body))) // Two keys can't have the same name.
		status, answer, said, err := v.call(ctx, door, made)
		if err != nil {
			return "", err
		}
		if !good(status) {
			return "", fmt.Errorf("%s made no key for Croft, and answered with HTTP status %d%s", v.e.App, status, said)
		}
		key, err := engine.TextAt(answer, l.Key.At)
		if err != nil {
			return "", refused{fmt.Errorf("%s made a key for Croft, but didn't show it", v.e.App)}
		}
		return key, nil
	}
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
	return key, err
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
