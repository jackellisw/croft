package change

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

const maxAnswer = 8 << 20

// set changes one setting in an app. It reads the entry again first, and sends
// it back with only that value changed.
func (c Changer) set(ctx context.Context, step engine.Step) error {
	s := step.Setting
	door, err := c.Open(ctx, step.Container)
	if err != nil {
		return err
	}
	key := ""
	if s.KeyOf != "" {
		other, err := c.Open(ctx, s.KeyOf)
		if err != nil {
			return err
		}
		if key = other.Key; key == "" {
			return fmt.Errorf("croft can't read the key of container %s any more", s.KeyOf)
		}
	}
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}

	res, err := send(ctx, client, door, http.MethodGet, door.URL+s.Read, nil)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered with HTTP status %d", s.App, res.StatusCode)
	}
	var answer any
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large number must come back as it was.
	if err := numbers.Decode(&answer); err != nil {
		return fmt.Errorf("croft doesn't understand the answer from %s", s.App)
	}
	path, body, err := s.Edit(answer, key)
	if err != nil {
		return err
	}
	// The app may have sent Croft to a folder below its address.
	at := *res.Request.URL
	at.Path, at.RawPath, at.RawQuery = "", "", ""
	base := at.String() + strings.TrimSuffix(res.Request.URL.Path, s.Read)

	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	saved, err := send(ctx, client, door, http.MethodPut, base+path, body)
	if err != nil {
		return err
	}
	defer func() { _ = saved.Body.Close() }()
	if saved.StatusCode < 200 || saved.StatusCode > 299 {
		return fmt.Errorf("%s didn't accept it, and answered with HTTP status %d%s", s.App, saved.StatusCode, complaint(saved.Body, door.Key, door.Value, key))
	}
	return nil
}

func send(ctx context.Context, client http.Client, door engine.Door, method, address string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("the app's address isn't valid")
	}
	if door.Header != "" {
		req.Header.Set(door.Header, door.Value)
	}
	if method == http.MethodPut {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := client.Do(req)
	if err != nil {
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
	if many, ok := answer.([]any); ok && len(many) > 0 {
		answer = many[0]
	}
	about, _ := answer.(map[string]any)
	for _, name := range []string{"errorMessage", "message"} {
		text, _ := about[name].(string)
		for _, key := range keys {
			if key != "" {
				text = strings.ReplaceAll(text, key, "(hidden)")
			}
		}
		if text != "" {
			return fmt.Sprintf(" and %.200q", text)
		}
	}
	return ""
}

// settingTime is how long an app gets for one change. Some test the new
// connection first.
const settingTime = time.Minute
