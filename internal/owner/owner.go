// Package owner lets a person sign in at an app's maker, so that Croft can make the
// app theirs. The pack says which addresses that takes, and Croft calls no other. It
// calls them only while a page asks how the sign-in goes. See decision 48.
package owner

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// A State says how a sign-in goes.
type State string

// The states of a sign-in.
const (
	Waiting State = "waiting"
	Done    State = "done"
	// Late means that the person took too long, and Refused that the maker said no.
	Late    State = "late"
	Refused State = "refused"
	// Offline means that Croft can't reach the maker now. It can go on later.
	Offline State = "offline"
	// Paste means that the maker gave no code for the sign-in. The person can still
	// copy one there.
	Paste State = "paste"
	// Other means that the app belongs to another account.
	Other State = "other"
)

const (
	// Longest is how long a person can take to sign in, and Fresh how long Croft uses
	// what that gave. A code from the maker works for a few minutes.
	Longest = 10 * time.Minute
	Fresh   = 3 * time.Minute
	// callTime is for one call, and between is the least time between two of them.
	callTime = 10 * time.Second
	between  = time.Second
	most     = 64 << 10
)

// ErrOffline means that the maker can't be reached, and ErrGone that Croft knows
// nothing of a sign-in, or not any more. Neither has an address in it.
var (
	ErrOffline = errors.New("croft can't reach it now")
	ErrGone    = errors.New("this sign-in is too old")
	errAnswer  = errors.New("the answer makes no sense")
	errRefused = errors.New("it said no")
	errUnknown = errors.New("it doesn't know that")
)

// What comes from the maker goes into addresses, so it has to look harmless.
var (
	plain  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	secret = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{8,}$`) // An answer is never longer than most.
)

// A Server is the app that the sign-in is for.
type Server interface {
	// Owned reports whether it belongs to somebody, and Mine whether that is the
	// person with this token.
	Owned(ctx context.Context) (bool, error)
	Mine(ctx context.Context, token string) (bool, error)
}

// A Desk keeps the one sign-in that somebody is in the middle of. A new one takes its place.
type Desk struct {
	// Transport is for a test. Without it, Croft uses the usual one.
	Transport http.RoundTripper
	// Now is the clock. Without it, that is the real one.
	Now func() time.Time

	mu  sync.Mutex
	now *visit
}

// A visit has secrets, so nothing prints it.
type visit struct {
	id, client string
	how        pack.Owner
	takes      *regexp.Regexp
	// pin and code are the maker's names for the sign-in.
	pin, code     string
	began, called time.Time
	state         State
	// token is the person's. It is here only between two calls.
	token string
	// typed is what the plan needs, from the moment got.
	typed map[string]string
	got   time.Time
	timer *time.Timer
}

func (d *Desk) time() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Open begins a sign-in. It returns the name of it, and the page where the person
// signs in.
func (d *Desk) Open(ctx context.Context, p pack.Pack) (id, page string, err error) {
	if !p.HasOwner() || p.Run.Takes == nil {
		return "", "", fmt.Errorf("nobody signs in for %s", p.Name)
	}
	takes, err := regexp.Compile(p.Run.Takes.Pattern)
	if err != nil {
		return "", "", err
	}
	v := &visit{id: rand.Text(), client: rand.Text(), how: *p.Run.Owner, takes: takes, began: d.time(), state: Waiting}
	answer, err := d.call(ctx, v, v.how.Ask, "")
	if err != nil {
		return "", "", err
	}
	var ok bool
	if v.pin, ok = text(answer, v.how.Ask.ID, plain); !ok {
		return "", "", errAnswer
	}
	if v.code, ok = text(answer, v.how.Ask.Code, plain); !ok {
		return "", "", errAnswer
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.drop()
	d.now = v
	v.timer = time.AfterFunc(Longest, func() { d.Forget(v.id) }) // Also if nobody ever asks again.
	return v.id, v.fill(v.how.Page), nil
}

// Ask looks how a sign-in goes. It returns an error only if it knows nothing of it.
func (d *Desk) Ask(ctx context.Context, id string, server Server) (State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v := d.now
	if v == nil || v.id != id {
		return Late, nil // Croft forgets a sign-in after a while.
	}
	switch {
	case v.state != Waiting && v.state != Offline:
		return v.state, nil
	case d.time().Sub(v.began) >= Longest:
		return d.over(v, Late), nil
	case d.time().Sub(v.called) < between:
		return v.state, nil // A page can ask as often as it wants.
	}
	v.called = d.time()
	if v.token == "" {
		answer, err := d.call(ctx, v, v.how.Look, "")
		switch {
		case errors.Is(err, errUnknown):
			return d.wait(v, Waiting), nil // The maker says this too before it has noted the sign-in.
		case errors.Is(err, errRefused), errors.Is(err, errAnswer):
			return d.over(v, Refused), nil
		case err != nil:
			return d.wait(v, Offline), nil
		}
		token, there := engine.Lookup(answer, v.how.Look.Token)
		if !there || token == nil || token == "" {
			return d.wait(v, Waiting), nil
		}
		var ok bool
		if v.token, ok = text(answer, v.how.Look.Token, secret); !ok {
			return d.over(v, Refused), nil
		}
	}
	return d.signed(ctx, v, server), nil
}

// signed goes on once the person has signed in.
func (d *Desk) signed(ctx context.Context, v *visit, server Server) State {
	owned, err := server.Owned(ctx)
	if err != nil {
		return d.wait(v, Waiting) // The app may still be busy with its start.
	}
	if owned {
		mine, err := server.Mine(ctx, v.token)
		switch {
		case err != nil:
			return d.wait(v, Waiting)
		case !mine:
			return d.over(v, Other)
		}
		return d.done(v, map[string]string{engine.OwnerIsMe: "yes"})
	}
	answer, err := d.call(ctx, v, v.how.Trade, v.token)
	if errors.Is(err, ErrOffline) {
		return d.wait(v, Offline)
	}
	if err != nil {
		return d.over(v, Paste)
	}
	code, ok := text(answer, v.how.Trade.Code, v.takes)
	if !ok {
		return d.over(v, Paste)
	}
	return d.done(v, map[string]string{engine.OwnerCode: code})
}

func (d *Desk) wait(v *visit, state State) State {
	v.state = state
	return state
}

// over ends a sign-in. Whatever it knew is gone.
func (d *Desk) over(v *visit, state State) State {
	v.token, v.pin, v.code, v.typed, v.state = "", "", "", nil, state
	return state
}

func (d *Desk) done(v *visit, typed map[string]string) State {
	d.over(v, Done)
	v.typed, v.got = typed, d.time()
	return Done
}

// Take returns what a plan needs from a sign-in that is done. It stays until Forget,
// because the plan may not begin.
func (d *Desk) Take(id string) (map[string]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if v := d.now; v == nil || v.id != id || v.state != Done || d.time().Sub(v.got) >= Fresh {
		return nil, ErrGone
	}
	typed := map[string]string{}
	for name, value := range d.now.typed {
		typed[name] = value
	}
	return typed, nil
}

// Forget ends a sign-in, if it is still the one that Croft knows.
func (d *Desk) Forget(id string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.now != nil && d.now.id == id {
		d.drop()
	}
}

func (d *Desk) drop() {
	if d.now == nil {
		return
	}
	if d.now.timer != nil {
		d.now.timer.Stop()
	}
	clear(d.now.typed)
	d.over(d.now, Late)
	d.now = nil
}

// call asks the maker something that the pack describes. Its errors never have an
// address or an answer in them.
func (d *Desk) call(ctx context.Context, v *visit, m pack.MakerCall, token string) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, callTime)
	defer cancel()
	address := v.fill(m.Address())
	if len(m.Query) > 0 {
		query := url.Values{}
		for name, value := range m.Query {
			query.Set(name, value)
		}
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, m.Method(), address, nil)
	if err != nil || req.URL.Scheme != "https" {
		return nil, errAnswer
	}
	for name, value := range v.how.Headers {
		req.Header.Set(name, strings.ReplaceAll(value, "{client}", v.client))
	}
	req.Header.Set("User-Agent", "Croft") // Without a version, or anything else about this machine.
	if token != "" {
		req.Header.Set(m.Header, token)
	}
	client := http.Client{Transport: d.Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req) //nolint:gosec // Only a pack decides where this goes.
	if err != nil {
		return nil, ErrOffline
	}
	defer func() { _ = res.Body.Close() }()
	switch status := res.StatusCode; {
	case status == http.StatusNotFound:
		return nil, errUnknown
	case status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return nil, ErrOffline
	case status != http.StatusOK && status != http.StatusCreated:
		return nil, errRefused
	}
	numbers := json.NewDecoder(io.LimitReader(res.Body, most))
	numbers.UseNumber()
	var answer any
	if err := numbers.Decode(&answer); err != nil {
		return nil, errAnswer
	}
	return answer, nil
}

// fill puts the names of the sign-in into an address. The maker's are plain, and the
// loader makes sure that none of them is in the host.
func (v *visit) fill(address string) string {
	return strings.NewReplacer("{client}", v.client, "{id}", v.pin, "{code}", v.code).Replace(address)
}

// text reads a value that looks like it should.
func text(answer any, at string, like *regexp.Regexp) (string, bool) {
	found, ok := engine.Lookup(answer, at)
	if !ok || found == nil {
		return "", false
	}
	s := fmt.Sprint(found)
	return s, like.MatchString(s)
}
