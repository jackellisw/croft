package main

import (
	"context"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// An opener implements api.Opener. It reads only the Compose file.
type opener struct{ keysFile string }

func (o opener) Open(ctx context.Context) (api.Opening, error) {
	found := api.Opening{Apps: []api.OpenApp{}, Stay: []api.OpenApp{}}
	cfg, err := configure(o.keysFile, false)
	if err != nil {
		return found, err
	}
	stack, err := standing(ctx, cfg)
	if err != nil {
		found.Why = no(err).Error()
		return found, nil
	}
	if stack == nil {
		found.Why = notOurs
		return found, nil
	}
	for _, p := range stack.Closed() {
		found.Apps = append(found.Apps, api.OpenApp{Container: stack.Container(p), Pack: p.ID, Name: p.Name})
	}
	for _, p := range stack.Apps {
		if why := stack.CanOpen(p); why != "" {
			found.Stay = append(found.Stay, api.OpenApp{Container: stack.Container(p), Pack: p.ID, Name: p.Name, Why: why})
		}
	}
	return found, nil
}

// planOpen plans to give the apps a login, and then to open them to the home network.
func planOpen(ctx context.Context, keysFile string, ask api.Ask) (desk.Work, error) {
	var work desk.Work
	work.Forget = func() { clear(ask.Typed); clear(work.Typed) }
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, there, err := builtHere(ctx, keysFile)
		if err != nil {
			return change.Plan{}, err
		}
		if len(there.Closed()) == 0 {
			return change.Plan{}, api.Refusal("Every app that Croft can open is open already.")
		}
		stack, err := there.OpenAll(cfg.Packs)
		if err != nil {
			return change.Plan{}, no(err)
		}
		known, err := packs.Known()
		if err != nil {
			return change.Plan{}, err
		}
		if err := stack.Take(ask.Typed, known); err != nil {
			return change.Plan{}, no(err)
		}
		plan, finish, err := planStack(ctx, cfg, &stack)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Finish, work.Typed, work.GoOn = finish, stack.Handed(ask.Typed), "croft setup "+stack.List()
		work.Parts = setup.OpenParts(plan.Steps)
		work.Stops, err = stack.Restarts(*there)
		return plan, err
	}
	return planned(ctx, &work)
}
