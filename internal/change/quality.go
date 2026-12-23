package change

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// A sharing is one app giving its quality profiles to another.
type sharing struct {
	c Changer
	engine.Sharing
	step engine.Step
	e    engine.Entry
	in   visit
	// from is the app that has the profiles, and to the one that gets them. key is
	// what other apps send to that one.
	from, to engine.Door
	token    string
	key      string
	// source is where the profiles come from, and id the number that the first app
	// gave the second one.
	source any
	id     string
	// saved holds the parts that Croft chose in this run, and syncs counts how often
	// it asked for each.
	saved map[int]bool
	syncs map[int]int
}

// share does the step ShareQuality. Everything can be done twice. Croft looks
// before each call, and leaves what somebody chose alone. The stack works without
// this, so nothing here is a reason to stop.
func (c Changer) share(ctx context.Context, step engine.Step) error {
	transport := &http.Transport{} // Without a proxy: the apps are on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	e, how := *step.Entry, *step.Sharing
	entry := engine.Entry{App: e.App, Body: how.Login.Enter.Body, Asked: true, Login: &how.Login}
	s := &sharing{c: c, Sharing: how, step: step, e: e, saved: map[int]bool{}, syncs: map[int]int{}}
	s.in = visit{c: c, client: client, e: entry, hide: c.keys(entry, engine.Door{})}
	defer func() {
		if s.token != "" {
			s.in.leave(ctx, s.from)
		}
	}()

	yours := fmt.Sprintf("You can still connect %s in %s yourself", e.What, e.App)
	if err := s.phase(ctx, 1, s.connect); err != nil {
		return refused{fmt.Errorf("croft couldn't connect %s to %s: %w. %s", e.App, e.What, err, yours)}
	}
	for i, part := range s.Parts {
		if err := s.phase(ctx, 2, func(ctx context.Context) error { return s.send(ctx, i) }); err != nil {
			return refused{fmt.Errorf("%s didn't get %s from %s: %w. You can still sync that in %s yourself", e.What, part.What, e.App, err, e.App)}
		}
	}
	if s.Waits == nil {
		return nil
	}
	var wait string
	if err := s.phase(ctx, 1, func(ctx context.Context) error {
		answer, err := s.ask(ctx, s.to, e.What, s.Waits.Path)
		if err == nil {
			wait, err = s.Delay(answer)
		}
		return err
	}); err != nil {
		return refused{fmt.Errorf("croft couldn't see whether %s waits before it downloads something: %w", e.What, err)}
	}
	if wait != "" {
		return refused{fmt.Errorf("%s waits %s minutes before it downloads something new. You can change that in its delay profiles", e.What, wait)}
	}
	return nil
}

// phase tries a part of the work until it works, or the time for it is up.
func (s *sharing) phase(ctx context.Context, times time.Duration, try func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, times*s.c.Settle)
	defer cancel()
	return s.c.until(ctx, func() error {
		ctx, cancel := context.WithTimeout(ctx, settingTime)
		defer cancel()
		return try(ctx)
	})
}

// ask reads a list from one of the two apps.
func (s *sharing) ask(ctx context.Context, door engine.Door, app, path string) (any, error) {
	client := s.in.client
	client.CheckRedirect = engine.SameApp
	answer, _, err := list(ctx, client, door, engine.Entry{App: app, List: path})
	return answer, err
}

// connect signs in, and makes sure that the first app has the second one.
func (s *sharing) connect(ctx context.Context) error {
	if err := s.open(ctx); err != nil {
		return err
	}
	answer, err := s.ask(ctx, s.from, s.e.App, s.From.Path)
	if err != nil {
		return err
	}
	if s.source, err = s.From.Find(answer); err != nil {
		return err
	}
	if s.source == nil {
		return fmt.Errorf("%s has no quality profiles yet", s.e.App)
	}
	there, err := s.find(ctx)
	if err != nil || there {
		return err
	}
	if err := s.before(ctx); err != nil {
		return err
	}
	status, said, err := s.call(ctx, s.Add, nil)
	switch {
	case err != nil:
		return err
	case status >= 400 && status < 500 && status != http.StatusConflict && status != http.StatusTooManyRequests:
		return refused{fmt.Errorf("it answered with HTTP status %d%s", status, said)}
	case !good(status):
		return fmt.Errorf("it answered with HTTP status %d%s", status, said)
	}
	if there, err = s.find(ctx); err == nil && !there {
		err = fmt.Errorf("%s doesn't have it", s.e.App)
	}
	return err
}

// open finds both apps, and signs in to the first one.
func (s *sharing) open(ctx context.Context) error {
	if s.token != "" {
		return nil
	}
	to, err := s.c.Open(ctx, s.e.KeyOf)
	if err != nil {
		return err
	}
	from, err := s.c.Open(ctx, s.step.Container)
	if err != nil {
		return err
	}
	s.to, s.key = to, to.Key
	s.in.hide = append(s.in.hide, to.Key, to.Value, from.Key, from.Value)
	if _, err := s.ask(ctx, to, s.e.What, s.Has.Path); err != nil {
		return err // The other app has to answer first.
	}
	from.Header, from.Value = "", ""
	s.in.app, s.in.cookie = from.URL, ""
	token, err := s.in.enter(ctx, from)
	if err != nil {
		return err
	}
	from.Header, from.Value = s.Login.Header, strings.ReplaceAll(s.Login.Value, "{key}", token)
	s.from, s.token = from, token
	return nil
}

// find looks for the second app in the list of the first one.
func (s *sharing) find(ctx context.Context) (bool, error) {
	answer, err := s.ask(ctx, s.from, s.e.App, s.e.List)
	if err != nil {
		return false, err
	}
	item, err := s.e.Find(answer)
	if err != nil || item == nil {
		return false, err
	}
	s.id, err = engine.IDOf(item)
	return err == nil, err
}

// before gets the setting right that decides what a new app starts with.
func (s *sharing) before(ctx context.Context) error {
	b := s.Before
	if b == nil {
		return nil
	}
	look := func() (any, bool, error) {
		status, answer, said, err := s.in.call(ctx, s.from, b.Read)
		if err == nil && !good(status) {
			err = fmt.Errorf("%s answered with HTTP status %d%s", s.e.App, status, said)
		}
		if err != nil {
			return nil, false, err
		}
		right, err := b.Right(answer)
		return answer, right, err
	}
	answer, right, err := look()
	if err != nil || right {
		return err
	}
	status, said, err := s.call(ctx, b.Save, answer)
	if err == nil && !good(status) {
		err = fmt.Errorf("%s answered with HTTP status %d%s", s.e.App, status, said)
	}
	if err != nil {
		return err
	}
	if _, right, err = look(); err == nil && !right {
		err = fmt.Errorf("%s didn't keep a setting", s.e.App)
	}
	return err
}

// call fills in one of the calls and makes it. answer has the values that the
// body keeps from before.
func (s *sharing) call(ctx context.Context, r engine.Request, answer any) (status int, said string, err error) {
	if len(r.Body) > 0 {
		// What an app said comes last, so that nothing in it counts as a placeholder.
		if r.Body, err = (engine.Entry{App: s.e.App, KeyOf: s.e.KeyOf}).WithKey(r.Body, s.key); err != nil {
			return 0, "", err
		}
		if answer != nil {
			r.Body, err = (engine.Entry{App: s.e.App, Asked: true}).Fill(r.Body, nil, answer)
		} else {
			r.Body, err = (engine.Entry{App: s.e.App}).With(r.Body, s.source)
		}
		if err != nil {
			return 0, "", err
		}
	}
	in := s.in
	in.e.Asked = false // Nothing that the person typed goes into these.
	status, _, said, err = in.call(ctx, s.from, r.For(s.id))
	return status, said, err
}

// errBusy means that an app is still sending something.
var errBusy = errors.New("it isn't finished yet")

// send makes sure that the second app has one of the parts. Croft chooses what
// goes there only if nobody has chosen anything.
func (s *sharing) send(ctx context.Context, at int) error {
	part := s.Parts[at]
	answer, err := s.ask(ctx, s.from, s.e.App, s.State.Path)
	if err != nil {
		return err
	}
	now, err := s.Progress(answer, s.id, part)
	if err != nil {
		return err
	}
	if now.Busy {
		return errBusy
	}
	if now.New && now.Done && !s.saved[at] {
		return refused{fmt.Errorf("somebody took that out in %s", s.e.App)}
	}
	if now.New {
		if status, said, err := s.call(ctx, part.Save, nil); err != nil || !good(status) {
			return s.no(status, said, err)
		}
		s.saved[at] = true
	}
	if now.Done && !now.Failed && (!now.New || s.syncs[at] > 0) {
		lacks, err := s.lacks(ctx, at)
		if err != nil || lacks == "" {
			return err
		}
		if !s.saved[at] {
			return refused{fmt.Errorf("%s has no profile called %s", s.e.What, lacks)}
		}
	}
	if s.syncs[at] == engine.MostSyncs {
		return refused{fmt.Errorf("%s tried %d times, and it didn't work", s.e.App, engine.MostSyncs)}
	}
	status, said, err := s.call(ctx, part.Sync, nil)
	if err != nil || !good(status) && status != http.StatusConflict {
		return s.no(status, said, err)
	}
	if status != http.StatusConflict { // Otherwise it is at work already.
		s.syncs[at]++
	}
	return errBusy
}

func (s *sharing) no(status int, said string, err error) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("%s answered with HTTP status %d%s", s.e.App, status, said)
}

// lacks returns a profile that the second app should have by now and doesn't. If
// somebody chose what goes there, only the one for this stack counts.
func (s *sharing) lacks(ctx context.Context, at int) (string, error) {
	if at > 0 {
		return "", nil
	}
	answer, err := s.ask(ctx, s.to, s.e.What, s.Has.Path)
	if err != nil {
		return "", err
	}
	if s.saved[at] {
		return s.Lacks(answer, s.Profiles)
	}
	return s.Lacks(answer, []string{s.Chosen})
}
