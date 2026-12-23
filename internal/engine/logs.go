package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/jackellisw/croft/internal/hide"
)

// Logs returns the last lines that an app wrote, without the secrets that
// Croft knows or recognises. It reads only the logs of apps that Croft knows.
func Logs(ctx context.Context, cfg Config, container string, lines int) ([]string, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == container })
	if i < 0 {
		return nil, fmt.Errorf("croft doesn't know an app in a container called %q", container)
	}
	h, _ := p.forOthers(ctx)
	return p.logs(ctx, p.apps[i], lines, h)
}

func (p planner) logs(ctx context.Context, a app, lines int, h *hide.Hider) ([]string, error) {
	found, err := p.cfg.Docker.Logs(ctx, a.container.ID, lines)
	if err != nil {
		return nil, err
	}
	found = h.Lines(found)
	for i := range found {
		found[i] = shorten(found[i])
	}
	return found, nil
}

// forOthers hides what nobody outside this server may read: every key, because
// an app's log can quote the key of any app it talks to, and the names of the
// services that the person pays for. unnamed lists the apps that should know
// those names and didn't say them.
func (p planner) forOthers(ctx context.Context) (h *hide.Hider, unnamed []string) {
	keys := slices.Collect(maps.Values(p.cfg.Keys))
	for _, a := range p.apps {
		if a.pack.API != nil {
			keys = append(keys, p.findKey(ctx, a).key, p.keyForApps(ctx, a))
		}
	}
	services, unnamed := p.services(ctx)
	return hide.New(keys, services), unnamed
}
