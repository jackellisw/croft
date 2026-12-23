package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"

	"github.com/jackellisw/croft/internal/engine"
)

// Search makes the plan that has an app search for one item again. Nothing can
// take a search back, so the plan has no way back either.
func Search(step engine.Step) Plan {
	s := step.Search
	return sign(Plan{
		Title: "Search again for " + s.Item + ".",
		Say:   "It counts towards the daily limit at your search sites, and can start a download.",
		Steps: []engine.Step{step},
		Undo:  "Can't be undone. You can remove a download in " + s.App + ".",
		Done:  s.App + " took the search. Croft doesn't know yet whether it finds anything.",
	})
}

// seek asks an app to search for one item. It makes sure first that the app
// still means the same item by its number. It sends the search once, whatever
// the answer is, because each one uses up a limit.
func (c Changer) seek(ctx context.Context, step engine.Step) error {
	ctx, cancel := context.WithTimeout(ctx, settingTime)
	defer cancel()
	s := step.Search
	door, err := c.Open(ctx, step.Container)
	if err != nil {
		return unchanged{err}
	}
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}
	app, err := still(ctx, client, door, *s)
	if err != nil {
		return unchanged{err}
	}
	body, err := json.Marshal(s.Body)
	if err != nil {
		return unchanged{err}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	maybe := fmt.Sprintf("%s may have started the search, so look there before you try again", s.App)
	res, err := send(ctx, client, door, http.MethodPost, app+s.Path, body, false)
	if err != nil {
		if at, ok := errors.AsType[*net.OpError](err); ok && at.Op == "dial" {
			return unchanged{err}
		}
		return fmt.Errorf("%w. %s", err, maybe)
	}
	defer func() { _ = res.Body.Close() }()
	switch code := res.StatusCode; {
	case code >= 500:
		return fmt.Errorf("%s answered with HTTP status %d%s. %s", s.App, code, complaint(res.Body, door.Key, door.Value), maybe)
	case code < 200 || code > 299:
		return unchanged{fmt.Errorf("%s didn't accept it, and answered with HTTP status %d%s", s.App, code, complaint(res.Body, door.Key, door.Value))}
	}
	var answer any
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&answer); err != nil {
		return fmt.Errorf("croft doesn't understand the answer from %s. %s", s.App, maybe)
	}
	if ok, why := s.Accepted(answer); !ok {
		if why != "" {
			why = ". It says " + quote(why, door.Key, door.Value)
		}
		return fmt.Errorf("%s didn't take the search%s", s.App, why)
	}
	return nil
}

// still looks the item up again, and returns the app's address.
func still(ctx context.Context, client http.Client, door engine.Door, s engine.Search) (string, error) {
	gone := fmt.Errorf("%s doesn't have %s any more", s.App, s.Item)
	res, err := send(ctx, client, door, http.MethodGet, door.URL+s.Read, nil, false)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", gone
	default:
		return "", fmt.Errorf("%s answered with HTTP status %d", s.App, res.StatusCode)
	}
	var answer any
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large ID must not turn into 1e+06.
	if err := numbers.Decode(&answer); err != nil {
		return "", fmt.Errorf("croft doesn't understand the answer from %s", s.App)
	}
	if !s.Still(answer) {
		return "", gone
	}
	return base(res, s.Read), nil
}
