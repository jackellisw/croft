package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/door"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/owner"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// owners lets a person sign in at an app's maker, and implements api.Owners.
type owners struct {
	keysFile string
	visits   *owner.Desk
}

// unsigned is the app of a stack that waits for somebody to sign in.
type unsigned struct {
	cfg   engine.Config
	stack setup.Stack
	pack  pack.Pack
	// done means that Croft gave it to the person already.
	done bool
}

func (u unsigned) container() string { return u.stack.Container(u.pack) }

// Owned and Mine make it an owner.Server.
func (u unsigned) Owned(ctx context.Context) (bool, error) {
	return engine.Owned(ctx, u.cfg, u.container())
}

func (u unsigned) Mine(ctx context.Context, token string) (bool, error) {
	return engine.IsOwner(ctx, u.cfg, u.container(), token)
}

// waitsForOwner finds the app that waits. It is nil if none does.
func waitsForOwner(ctx context.Context, keysFile string) (*unsigned, error) {
	cfg, err := configure(keysFile, false)
	if err != nil {
		return nil, err
	}
	there, err := standing(ctx, cfg)
	if err != nil || there == nil {
		return nil, err
	}
	entries, err := past(ctx)
	if err != nil {
		return nil, err
	}
	step := change.Unclaimed(entries, there.File())
	if step == nil {
		return nil, nil
	}
	i := slices.IndexFunc(there.Apps, func(p pack.Pack) bool { return p.HasOwner() && there.Container(p) == step.Container })
	if i < 0 {
		return nil, nil // Somebody took it out of the stack.
	}
	return &unsigned{cfg, *there, there.Apps[i], change.Claimed(entries, step.Container)}, nil
}

func past(ctx context.Context) ([]history.Entry, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	entries, _, err := history.Read(ctx, dir)
	return entries, err
}

// claimed reports whether Croft gave the app in a container its owner before.
func claimed(ctx context.Context, container string) bool {
	entries, err := past(ctx)
	if err != nil {
		log.Print("croft can't read its history: ", err)
	}
	return change.Claimed(entries, container)
}

// Owner says which app waits, and what Croft does once somebody has signed in.
func (o owners) Owner(ctx context.Context) (*api.Owner, error) {
	u, err := waitsForOwner(ctx, o.keysFile)
	if err != nil || u == nil {
		return nil, err
	}
	work, err := planOwner(ctx, o.keysFile, o.visits)
	if err != nil {
		return nil, err
	}
	how, takes := u.pack.Run.Owner, u.pack.Run.Takes
	return &api.Owner{
		Container: u.container(), Pack: u.pack.ID, Name: u.pack.Name, Button: how.Button, Say: how.Say, Signed: u.done, Parts: slices.Compact(work.Parts),
		Code: api.OwnerCode{ID: engine.OwnerCode, Name: how.Paste.Name, Note: how.Paste.Say, Link: takes.Link, Pattern: takes.Pattern, Wrong: how.Paste.Wrong, Late: takes.Late},
	}, nil
}

const nobodyWaits api.Refusal = "Nothing waits for you to sign in any more."

// OpenOwner begins a sign-in.
func (o owners) OpenOwner(ctx context.Context) (api.OwnerVisit, error) {
	u, err := waitsForOwner(ctx, o.keysFile)
	if err != nil {
		return api.OwnerVisit{}, err
	}
	if u == nil {
		return api.OwnerVisit{}, nobodyWaits
	}
	id, page, err := o.visits.Open(ctx, u.pack)
	switch {
	case errors.Is(err, owner.ErrOffline):
		return api.OwnerVisit{State: string(owner.Offline)}, nil
	case err != nil:
		log.Print("croft couldn't begin a sign-in: ", err)
		return api.OwnerVisit{State: string(owner.Paste)}, nil
	}
	return api.OwnerVisit{Visit: id, Page: page, State: string(owner.Waiting)}, nil
}

// AskOwner says how a sign-in goes.
func (o owners) AskOwner(ctx context.Context, visit string) (api.OwnerVisit, error) {
	state, err := o.visits.Ask(ctx, visit, server{o.keysFile})
	return api.OwnerVisit{Visit: visit, State: string(state)}, err
}

// server finds the app only once somebody has signed in for it.
type server struct{ keysFile string }

func (s server) find(ctx context.Context) (*unsigned, error) {
	u, err := waitsForOwner(ctx, s.keysFile)
	if err == nil && u == nil {
		err = nobodyWaits
	}
	return u, err
}

func (s server) Owned(ctx context.Context) (bool, error) {
	u, err := s.find(ctx)
	if err != nil {
		return false, err
	}
	return u.Owned(ctx)
}

func (s server) Mine(ctx context.Context, token string) (bool, error) {
	u, err := s.find(ctx)
	if err != nil {
		return false, err
	}
	return u.Mine(ctx, token)
}

// planOwner plans what waited for the person to sign in, and whatever else is left of
// that setup.
func planOwner(ctx context.Context, keysFile string, visits *owner.Desk) (desk.Work, error) {
	var work desk.Work
	visit := ""
	work.Forget = func() { visits.Forget(visit) }
	work.Again = func(ctx context.Context) (change.Plan, error) {
		u, err := waitsForOwner(ctx, keysFile)
		if err != nil {
			return change.Plan{}, err
		}
		if u == nil {
			return change.Plan{}, nobodyWaits
		}
		stack := u.stack
		stack.SignedIn()
		plan, finish, err := planStack(ctx, u.cfg, &stack)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Finish, work.GoOn, work.Parts = finish, "croft setup "+stack.List(), stack.OwnerParts(plan.Steps)
		work.Answers = func(typed map[string]string) (map[string]string, error) {
			switch {
			case typed["visit"] != "":
				got, err := visits.Take(typed["visit"])
				if err != nil {
					return nil, api.Refusal("Your sign-in is too old. Sign in again.")
				}
				visit = typed["visit"]
				return got, nil
			case typed[engine.OwnerCode] != "":
				code, err := setup.OwnerCode(u.pack, typed[engine.OwnerCode])
				if err != nil {
					return nil, no(err)
				}
				return map[string]string{engine.OwnerCode: code}, nil
			case u.done:
				return map[string]string{}, nil
			default:
				return nil, api.Refusal(fmt.Sprintf("Sign in to %s first.", u.pack.Name))
			}
		}
		return plan, nil
	}
	return planned(ctx, &work)
}

// atHome is where other devices at home find this machine. Without it, Croft tells no
// app such an address.
func atHome() []string {
	found, err := door.Home()
	if err != nil {
		log.Print("croft can't tell this machine's address at home: ", err)
	}
	var list []string
	for _, a := range found {
		list = append(list, a.String())
	}
	return list
}

// Connected asks each app in the stack that Croft built what it is connected to.
func (o owners) Connected(ctx context.Context) ([]api.Connected, error) {
	found := []api.Connected{}
	cfg, err := configure(o.keysFile, false)
	if err != nil {
		return found, err
	}
	stack, err := standing(ctx, cfg)
	if err != nil || stack == nil {
		return found, err
	}
	steps, err := stack.Wired()
	if err != nil {
		return found, err
	}
	look, err := engine.NewComparer(ctx, cfg)
	if err != nil {
		return found, err
	}
	for _, p := range stack.Apps {
		one := api.Connected{App: stack.Container(p), To: []string{}, Missing: []string{}, Added: []string{}}
		if p.Run.Shortcut != nil {
			one.Shortcut = &api.Shortcut{Say: p.Run.Shortcut.Say, Path: p.Run.Shortcut.Path}
		}
		for _, step := range steps {
			if step.Container == one.App {
				has, err := look.Has(ctx, step)
				note(&one, step, has && err == nil)
			}
		}
		one.To = slices.DeleteFunc(one.To, func(to string) bool { return slices.Contains(one.Missing, to) })
		found = append(found, one)
	}
	return found, nil
}

func note(one *api.Connected, step engine.Step, has bool) {
	add := func(list *[]string, name string) {
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	switch to := step.Entry.KeyOf; {
	case to != "" && has:
		add(&one.To, to)
	case to != "":
		add(&one.Missing, to)
	case has && !step.Entry.Set:
		add(&one.Added, step.Entry.What)
	}
}
