package change

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

const (
	maxAnswer = 8 << 20
	// settingTime is how long an app gets for one change. Some test the new
	// connection first.
	settingTime = time.Minute
)

// set changes one setting in an app. It reads the entry again first, and sends
// it back with only that value changed.
func (c Changer) set(ctx context.Context, step engine.Step) error {
	s := step.Setting
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}

	door, address, body, key, err := c.prepare(ctx, client, step)
	if err != nil {
		return unchanged{err}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := send(ctx, client, door, http.MethodPut, address, body, false)
	if err != nil {
		return err // The app may have changed it without saying so.
	}
	defer func() { _ = res.Body.Close() }()
	switch {
	case res.StatusCode >= 200 && res.StatusCode <= 299:
		return nil
	case res.StatusCode >= 500:
		return fmt.Errorf("%s answered with HTTP status %d%s", s.App, res.StatusCode, complaint(res.Body, door.Key, door.Value, key))
	default:
		return unchanged{fmt.Errorf("%s didn't accept it, and answered with HTTP status %d%s", s.App, res.StatusCode, complaint(res.Body, door.Key, door.Value, key))}
	}
}

// prepare finds the app, reads the entry and makes the changed one. It changes nothing.
func (c Changer) prepare(ctx context.Context, client http.Client, step engine.Step) (door engine.Door, address string, body []byte, key string, err error) {
	s := step.Setting
	fail := func(err error) (engine.Door, string, []byte, string, error) { return engine.Door{}, "", nil, "", err }
	if door, err = c.Open(ctx, step.Container); err != nil {
		return fail(err)
	}
	if s.KeyOf != "" {
		other, err := c.Open(ctx, s.KeyOf)
		if err != nil {
			return fail(err)
		}
		if key = other.Key; key == "" {
			return fail(fmt.Errorf("croft can't read the key of container %s any more", s.KeyOf))
		}
	}
	res, err := send(ctx, client, door, http.MethodGet, door.URL+s.Read, nil, false)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("%s answered with HTTP status %d", s.App, res.StatusCode))
	}
	var answer any
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large number must come back as it was.
	if err := numbers.Decode(&answer); err != nil {
		return fail(fmt.Errorf("croft doesn't understand the answer from %s", s.App))
	}
	path, body, err := s.Edit(answer, key)
	if err != nil {
		return fail(err)
	}
	return door, base(res, s.Read) + path, body, key, nil
}

// base is the app's address. The app may have sent Croft to a folder below the
// one that Croft asked, and then that is part of it.
func base(res *http.Response, path string) string {
	path, _, _ = strings.Cut(path, "?")
	at := *res.Request.URL
	at.Path, at.RawPath, at.RawQuery = "", "", ""
	return at.String() + strings.TrimSuffix(res.Request.URL.Path, path)
}

// send makes one call. form turns the JSON in body into a web form, and extras
// are headers that only this call has.
func send(ctx context.Context, client http.Client, door engine.Door, method, address string, body []byte, form bool, extras ...map[string]string) (*http.Response, error) {
	if form {
		var err error
		if body, err = engine.WebForm(body); err != nil {
			return nil, err
		}
	}
	req, err := newRequest(ctx, door, method, address, body)
	if err != nil {
		return nil, err
	}
	switch {
	case form:
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	case method != http.MethodGet:
		req.Header.Set("Content-Type", "application/json")
	}
	for _, all := range extras {
		for name, value := range all {
			req.Header.Set(name, value)
		}
	}
	return do(client, req)
}

// newRequest is a call with what the app wants to see before it answers.
func newRequest(ctx context.Context, door engine.Door, method, address string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the app's address isn't valid")
	}
	req.Host = door.Host
	req.Header.Set("Accept", "application/json") // Some apps answer in XML unless they are asked.
	if door.Header != "" {
		req.Header.Set(door.Header, door.Value)
	}
	if door.Param != "" {
		query := req.URL.Query()
		query.Set(door.Param, door.Value)
		req.URL.RawQuery = query.Encode()
	}
	return req, nil
}

func do(client http.Client, req *http.Request) (*http.Response, error) {
	res, err := client.Do(req)
	if err != nil {
		if at, ok := errors.AsType[*url.Error](err); ok {
			err = at.Err // The address can have a key in it.
		}
		return nil, fmt.Errorf("the app didn't answer: %w", err)
	}
	return res, nil
}

// complaint finds the app's own words about a request that it refused. It
// looks only at the messages, because the rest can repeat what Croft sent.
func complaint(body io.Reader, keys ...string) string {
	var answer any
	if err := json.NewDecoder(io.LimitReader(body, maxAnswer)).Decode(&answer); err != nil {
		return ""
	}
	return about(answer, keys...)
}

// about is complaint for an answer that Croft has read already.
func about(answer any, keys ...string) string {
	if many, ok := answer.([]any); ok && len(many) > 0 {
		answer = many[0]
	}
	says, _ := answer.(map[string]any)
	for _, name := range []string{"errorMessage", "message", "error"} {
		if text, _ := says[name].(string); text != "" {
			return " and " + quote(text, keys...)
		}
	}
	return ""
}

// quote repeats what an app said, without the keys.
func quote(text string, keys ...string) string {
	// The longest goes first, because it can have another one in it.
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	for _, key := range keys {
		if key != "" {
			text = strings.ReplaceAll(text, key, "(hidden)")
		}
	}
	return fmt.Sprintf("%.200q", text)
}
