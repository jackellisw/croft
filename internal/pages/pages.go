// Package pages finds out what the pages show besides a check, such as the
// history, the disks and the films. It can't change anything.
package pages

import (
	"context"
	"log"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/machine"
)

// Pages implements api.Pages.
type Pages struct {
	// Configure connects the engine to this machine. It never allows reading a film.
	Configure func() (engine.Config, error)
	// KeysFile is the file with keys that Croft was started with, if any.
	KeysFile string
	// Events lists the changes in the history, without the apps they are about.
	Events func(context.Context) ([]api.Event, error)
	// HasPassword reports whether somebody has set the Croft password.
	HasPassword func() (bool, error)
	// Reading is Configure for somebody who allowed Croft to read a film.
	Reading func() (engine.Config, error)
	// Plays lists what Croft saw playing, and Tests the speed tests, with the
	// newest first. Keep remembers a test.
	Plays func(context.Context) ([]Played, error)
	Tests func(context.Context) ([]SpeedTest, error)
	Keep  func(context.Context, SpeedTest) error
	// Machine says what this server is made of, with the disks of these numbers.
	Machine func(disks []string) machine.Machine
	// Mover finds a container that holds several apps.
	api.Mover
	// Trier compares two media servers.
	api.Trier
	// Owners lets a person sign in at an app's maker.
	api.Owners
	// Opener says which apps other devices at home can open.
	api.Opener
	// Warmer warms up what somebody is likely to play next.
	Warmer Warmer
	// Speeds looks at the settings that decide how fast films are, and Allowances
	// lists how many connections each usenet plan allows, as the person said.
	Speeds     func(context.Context) (engine.Speeds, error)
	Allowances func(context.Context) ([]Allowance, error)
	// Reference is the machine to compare with. It is nil until somebody has measured one.
	Reference *Reference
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
