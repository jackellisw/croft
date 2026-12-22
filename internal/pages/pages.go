// Package pages finds out what the pages show besides a check, such as the
// history, the disks and the films. It can't change anything.
package pages

import (
	"context"
	"log"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
)

// Pages implements api.Pages.
type Pages struct {
	// Configure connects the engine to this machine. It never allows reading a film.
	Configure func() (engine.Config, error)
	// Events lists the changes in the history, without the apps they are about.
	Events func(context.Context) ([]api.Event, error)
	// HasPassword reports whether somebody has set the Croft password.
	HasPassword func() (bool, error)
}

// Activity lists what Croft changed. Without Docker, there is still a history.
func (p Pages) Activity(ctx context.Context) ([]api.Event, error) {
	events, err := p.Events(ctx)
	if err != nil || len(events) == 0 {
		return events, err
	}
	apps, err := p.apps(ctx)
	if err != nil {
		log.Print("croft can't tell which apps the history is about: ", err)
	}
	for i, e := range events {
		for _, a := range apps {
			if a.Container == e.App {
				events[i].Pack = a.Pack
			}
		}
	}
	return events, nil
}

func (p Pages) apps(ctx context.Context) ([]engine.App, error) {
	cfg, err := p.Configure()
	if err != nil {
		return nil, err
	}
	return engine.Apps(ctx, cfg)
}
