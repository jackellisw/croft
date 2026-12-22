package engine

import (
	"context"
	"encoding/json"

	"github.com/jackellisw/croft/internal/pack"
)

// A Recheck makes one app look at itself again. Without it, what the app says
// about itself can be hours old. The engine only says how, and never sends it.
type Recheck struct {
	Container, App string
	// Post is the path, and Body what to send there. Get is the path of the
	// answer that can be old.
	Get, Post string
	Body      []byte

	follow pack.Call
	must   *pack.Test
}

// Rechecks lists the calls that the packs of the running apps have for this.
func Rechecks(ctx context.Context, cfg Config) ([]Recheck, error) {
	containers, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return nil, err
	}
	apps, _ := recognise(containers, cfg.Packs)
	var list []Recheck
	for _, a := range apps {
		if !a.container.State.Running {
			continue
		}
		seen := map[string]bool{}
		for _, k := range a.pack.Checks {
			if k.Refresh == "" || seen[k.Refresh] {
				continue
			}
			seen[k.Refresh] = true
			call := a.pack.Calls[k.Refresh]
			body, err := json.Marshal(call.Body)
			if err != nil {
				return nil, err
			}
			list = append(list, Recheck{Container: a.container.Name, App: a.name, Get: a.pack.Calls[k.Call].Get, Post: call.Post, Body: body, follow: a.pack.Calls[call.Done.Call], must: call.Done.Must})
		}
	}
	return list, nil
}

// Follow returns the path that says how far the app is. answer is what the app
// said when it was asked to look again.
func (r Recheck) Follow(answer any) (string, error) { return fillPath(r.follow.Get, answer) }

// Finished reports whether the app has looked at everything.
func (r Recheck) Finished(answer any) bool { return test(r.must, answer) == yes }
