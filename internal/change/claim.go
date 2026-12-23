package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// errUnsigned means that nobody has signed in yet, so the rest of the plan waits.
var errUnsigned = errors.New("nobody has signed in yet")

// claim makes a new app belong to the person who signed in. It never takes over an
// app that belongs to somebody else.
func (c Changer) claim(ctx context.Context, step engine.Step) error {
	ctx, cancel := context.WithTimeout(ctx, c.Settle)
	defer cancel()
	sent := false
	var last error
	for {
		done, err := c.claimOnce(ctx, step, &sent)
		if done {
			return err
		}
		if ctx.Err() == nil || last == nil {
			last = err // Later than that, it only tells that the time is up.
		}
		select {
		case <-ctx.Done():
			if last == nil {
				last = fmt.Errorf("%s has an owner, but Croft can't use its key yet", step.Claim.App)
			}
			return refused{last}
		case <-time.After(c.Pause):
		}
	}
}

// claimOnce goes one step on. A code works once, so sent remembers that Croft used it.
func (c Changer) claimOnce(ctx context.Context, step engine.Step, sent *bool) (done bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, settingTime)
	defer cancel()
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}
	door, err := c.Open(ctx, step.Container)
	if err != nil {
		return false, err
	}
	how := *step.Claim
	open := door
	open.Header, open.Value = "", ""
	answer, app, err := list(ctx, client, open, engine.Entry{App: how.App, List: how.List})
	if err != nil {
		return false, err
	}
	owned, err := how.Owned(answer)
	if err != nil {
		return false, err
	}
	code := c.Typed[engine.OwnerCode]
	mine := *sent || c.Typed[engine.OwnerIsMe] != "" || c.Ours != nil && c.Ours(step.Container)
	switch {
	case owned && mine:
		if door.Value == "" {
			return false, nil // It is about to write its key down.
		}
		_, _, err := list(ctx, client, door, engine.Entry{App: how.App, List: how.Mine})
		return err == nil, err
	case owned && code != "":
		return true, refused{fmt.Errorf("%s belongs to somebody already, so Croft left it alone", how.App)}
	case code == "":
		return true, errUnsigned
	case *sent:
		return true, refused{errors.New(how.Late)}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	*sent = true
	res, err := send(ctx, client, open, http.MethodPost, app+how.Address(code), nil, false)
	if err != nil {
		return false, err // It may have worked, and the next look tells.
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case good(res.StatusCode):
		return false, nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return true, refused{fmt.Errorf("%s didn't let Croft in, and answered with HTTP status %d", how.App, res.StatusCode)}
	default:
		return true, refused{errors.New(how.Late)}
	}
}

// Claimed reports whether Croft made the app in a container somebody's, in this stack
// or an earlier try. Then that somebody is the person who approved it.
func Claimed(entries []history.Entry, container string) bool {
	return slices.ContainsFunc(entries, func(e history.Entry) bool {
		var p Plan
		if json.Unmarshal(e.Plan, &p) != nil {
			return false
		}
		at := slices.IndexFunc(p.Steps, func(s engine.Step) bool { return s.Do == engine.ClaimApp && s.Container == container })
		return at >= 0 && e.Step > at
	})
}

// Unclaimed returns the step that waits for a person to sign in, if the last change
// to the stack with this Compose file left one.
func Unclaimed(entries []history.Entry, compose string) *engine.Step {
	if !Unfinished(entries, compose) {
		return nil
	}
	for _, e := range entries { // The newest comes first, and it is one that Croft left.
		var p Plan
		if json.Unmarshal(e.Plan, &p) != nil || !p.New {
			continue
		}
		if i := slices.IndexFunc(p.Steps, func(s engine.Step) bool { return s.Do == engine.ClaimApp }); i >= 0 {
			return &p.Steps[i]
		}
		return nil
	}
	return nil
}

// Rest passes a person's yes to a plan on to another one that only finishes it. Each
// of its steps has to be one that the person read and approved.
func Rest(whole, part Plan, yes *approval.Approval) (*approval.Approval, bool) {
	if len(part.Steps) == 0 || slices.ContainsFunc(part.Steps, func(step engine.Step) bool {
		return !slices.ContainsFunc(whole.Steps, func(other engine.Step) bool { return sameStep(step, other) })
	}) {
		return nil, false
	}
	return yes.For(whole.ID, part.ID), true
}

func sameStep(a, b engine.Step) bool {
	text := func(s engine.Step) string {
		if s.Entry != nil {
			e := *s.Entry
			e.Again = false // It only says that Croft may have done this before.
			s.Entry = &e
		}
		data, err := json.Marshal(s)
		if err != nil {
			return ""
		}
		return string(data)
	}
	return text(a) != "" && text(a) == text(b)
}
