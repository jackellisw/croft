package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// recheckTime is how long an app gets to look at itself again. It may call its
// indexers for that.
const recheckTime = 30 * time.Second

// Recheck makes an app look at itself again, and waits until it has. This needs
// no approval, because it changes nothing. But the app can send its own
// notifications, so a person has to ask for it.
func Recheck(ctx context.Context, open func(context.Context, string) (engine.Door, error), r engine.Recheck, pause time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, recheckTime)
	defer cancel()
	door, err := open(ctx, r.Container)
	if err != nil {
		return err
	}
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}
	// The app may live in a folder below its address. Only a GET finds that out.
	res, err := send(ctx, client, door, http.MethodGet, door.URL+r.Get, nil, false)
	if err != nil {
		return err
	}
	_ = res.Body.Close()
	at := base(res, r.Get)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	answer, err := say(ctx, client, door, http.MethodPost, at+r.Post, r.Body)
	if err != nil {
		return err
	}
	path, err := r.Follow(answer)
	if err != nil {
		return errors.New("croft doesn't understand its answer")
	}
	for !r.Finished(answer) {
		select {
		case <-ctx.Done():
			return errors.New("it took too long")
		case <-time.After(pause):
		}
		if answer, err = say(ctx, client, door, http.MethodGet, at+path, nil); err != nil {
			return err
		}
	}
	return nil
}

func say(ctx context.Context, client http.Client, door engine.Door, method, address string, body []byte) (any, error) {
	res, err := send(ctx, client, door, method, address, body, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return nil, fmt.Errorf("it answered with HTTP status %d", res.StatusCode)
	}
	var answer any
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large ID must not turn into 1e+06.
	if err := numbers.Decode(&answer); err != nil {
		return nil, errors.New("croft doesn't understand its answer")
	}
	return answer, nil
}
