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
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// PaceNames is what a person calls each pace.
var PaceNames = map[pack.Pace]string{pack.Fastest: "Fastest", pack.Balanced: "Balanced", pack.Light: "Light"}

// Speed makes the plan that gives the apps the settings of a pace. report says
// how each app restarts.
func Speed(report engine.Report, now engine.Speeds, pace pack.Pace) (Plan, error) {
	name, ok := PaceNames[pace]
	if !ok {
		return Plan{}, engine.Refusal("Croft doesn't know that speed setting")
	}
	steps, restart := now.To(pace)
	if len(steps) == 0 {
		if len(now.Unseen) > 0 {
			return Plan{}, engine.Refusal("Croft can't see the settings of " + strings.Join(now.Unseen, " and ") + " now")
		}
		if !now.Changes {
			return Plan{}, engine.Refusal("your apps have no speed setting that Croft can change")
		}
		return Plan{}, engine.Refusal("Everything that Croft can change is on " + name + " already")
	}
	p := Plan{Title: "Switch to " + name + ".", Steps: steps, Done: "Your apps are on " + name + ".", Undone: "The speed settings are as they were."}
	if slices.ContainsFunc(now.Rows, func(r engine.SpeedRow) bool { return r.Why != "" && !slices.Contains(r.Fits, pace) }) {
		p.Done = "What Croft can change is on " + name + "."
	}
	for _, container := range restart {
		i := slices.IndexFunc(report.Apps, func(a engine.App) bool { return a.Container == container })
		if i < 0 {
			return Plan{}, engine.Refusal("Croft doesn't know the app in container " + container)
		}
		if len(report.Apps[i].Restart) == 0 {
			return Plan{}, report.Apps[i].NoRestart
		}
		for _, step := range report.Apps[i].Restart {
			if !slices.Contains(p.Affects, step.Container) {
				p.Steps, p.Affects = append(p.Steps, step), append(p.Affects, step.Container)
			}
		}
	}
	p.Say = stops(p.Affects)
	if len(now.Unseen) > 0 {
		p.Say = strings.TrimSpace(p.Say + " Croft can't see the settings of " + strings.Join(now.Unseen, " and ") + " now, so those stay.")
	}
	return tuned(p)
}

func stops(affects []string) string {
	if len(affects) == 0 {
		return ""
	}
	return "What plays now stops for a moment."
}

func tuned(p Plan) (Plan, error) {
	back, ok := engine.Undo(p.Steps)
	if !ok {
		return Plan{}, errors.New("croft doesn't know how to take this back")
	}
	p.Back, p.Undo = back, "To put the old values back, run: croft undo"
	return sign(p), nil
}

// Connections makes the plan that shares what a usenet plan allows between the
// apps that use the provider.
func Connections(now engine.Speeds, host string, allowed int) (Plan, error) {
	steps, err := now.Share(host, allowed)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{
		Title: fmt.Sprintf("Use the %d connections of your plan.", allowed), Steps: steps, Provider: host, Allowed: allowed,
		Done: fmt.Sprintf("Your apps use %d connections.", allowed), Undone: "The connections are as they were.",
	}
	if len(now.Hidden) > 0 {
		p.Say = "Croft can't see how many connections " + strings.Join(now.Hidden, " and ") + " uses. If it has this provider too, choose a lower number."
	}
	if len(steps) == 0 {
		return p, engine.Refusal(fmt.Sprintf("Your apps use %d connections already", allowed))
	}
	return tuned(p)
}

// tune changes one value in an app's own settings. It reads the settings again
// first and afterwards, because some apps accept a change that they don't make.
func (c Changer) tune(ctx context.Context, step engine.Step) error {
	limit := settingTime
	if step.Tuning.New {
		limit = max(limit, c.Settle)
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		again, err := c.tuneOnce(ctx, step)
		if err == nil || !again {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(c.Pause):
		}
	}
}

// stays reports whether a step has nothing to do, because its setting has the
// new value already, or one that a person chose. In a plan for a pace, Croft
// stops then. But a new app and an undo have more to do, and that value stays.
func stays(plan Plan, step engine.Step, err error) (left string, ok bool) {
	switch {
	case step.Do != engine.Tune || plan.Undoes == 0 && !step.Tuning.New:
		return "", false
	case errors.Is(err, engine.ErrOther):
		return fmt.Sprintf("Croft left the %s of %s as it is, because somebody has set it.", step.Tuning.Name, step.Tuning.App), true
	default:
		return "", errors.Is(err, engine.ErrAlready)
	}
}

// tuneOnce tries once. again means that a moment later it could work.
func (c Changer) tuneOnce(ctx context.Context, step engine.Step) (again bool, err error) {
	t := step.Tuning
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}
	door, err := c.Open(ctx, step.Container)
	if err != nil {
		return t.New, unchanged{err}
	}
	answer, app, err := settings(ctx, client, door, *t)
	if err != nil {
		return t.New, unchanged{err}
	}
	body, err := t.Edit(answer)
	if err != nil {
		return false, unchanged{err}
	}
	last := client
	last.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := send(ctx, last, door, t.Method, app+t.Path, body, t.Form)
	if err != nil {
		return false, err // The app may have changed it without saying so.
	}
	defer func() { _ = res.Body.Close() }()
	said := complaint(res.Body, door.Key, door.Value)
	switch code := res.StatusCode; {
	case code == http.StatusConflict:
		return true, unchanged{fmt.Errorf("somebody else is changing the settings of %s", t.App)}
	case code >= 500:
		return false, fmt.Errorf("%s answered with HTTP status %d%s", t.App, code, said)
	case code < 200 || code > 299:
		err := fmt.Errorf("%s didn't accept it, and answered with HTTP status %d%s", t.App, code, said)
		// An app can save a value, and only then find out that it can't use it.
		if now, _, failed := settings(ctx, client, door, *t); failed != nil || t.Done(now) {
			return false, err
		}
		return false, unchanged{err}
	}
	if answer, _, err = settings(ctx, client, door, *t); err != nil {
		return false, err
	}
	if !t.Done(answer) {
		return false, fmt.Errorf("%s answered%s, but the %s didn't change to %s", t.App, said, t.Name, t.Will)
	}
	return false, nil
}

// settings asks an app for its settings. It also returns the app's address.
func settings(ctx context.Context, client http.Client, door engine.Door, t engine.Tuning) (answer any, app string, err error) {
	res, err := send(ctx, client, door, http.MethodGet, door.URL+t.Read, nil, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s answered with HTTP status %d", t.App, res.StatusCode)
	}
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large number must come back as it was.
	if err := numbers.Decode(&answer); err != nil {
		return nil, "", fmt.Errorf("croft doesn't understand the answer from %s", t.App)
	}
	return answer, base(res, t.Read), nil
}
