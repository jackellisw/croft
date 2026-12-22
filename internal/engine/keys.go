package engine

import (
	"context"
	"maps"
	"slices"
	"sync"
)

// KeyState is how Croft gets on with an app's key.
type KeyState string

// The states.
const (
	// KeyFound means that Croft reads it from the app's own settings.
	KeyFound KeyState = "found"
	// KeySaved means that a person gave it to Croft.
	KeySaved   KeyState = "saved"
	KeyMissing KeyState = "missing"
	KeyRefused KeyState = "refused"
)

// An AppKey says whether Croft has a key for an app. It never holds the key.
type AppKey struct {
	App
	State KeyState
	// Where says where a person finds one.
	Where string
}

// Keys tries the key of every app that wants one. An app that doesn't answer
// can't refuse a key, so its state only says where the key is from.
func Keys(ctx context.Context, cfg Config) ([]AppKey, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return nil, err
	}
	found := make([]*AppKey, len(p.apps))
	var all sync.WaitGroup
	for i, a := range p.apps {
		all.Go(func() { found[i] = p.stateOfKey(ctx, a) })
	}
	all.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list := []AppKey{}
	for _, k := range found {
		if k != nil {
			list = append(list, *k)
		}
	}
	return list, nil
}

// stateOfKey returns nil if the app answers without a key.
func (p planner) stateOfKey(ctx context.Context, a app) *AppKey {
	call, ok := a.pack.KeyedCall()
	if !ok {
		return nil
	}
	c := p.newClient(a)
	key := c.key(ctx)
	_, failed := c.ask(ctx, call)
	k := &AppKey{App: a.shown(), State: KeySaved, Where: a.whereKey()}
	switch {
	case key.key == "" && failed == nil:
		return nil
	case key.key == "":
		k.State = KeyMissing
	case failed != nil && failed.refused:
		k.State = KeyRefused
	case key.own:
		k.State = KeyFound
	}
	return k
}

// TryKey asks the app in a container something that needs a key. It returns nil
// if the app takes this one. The answer is a Refusal if it doesn't, or if the
// app needs no key from a person.
func TryKey(ctx context.Context, cfg Config, container, key string) error {
	saved := cfg.Keys[container] != ""
	cfg.Keys = maps.Clone(cfg.Keys)
	if cfg.Keys == nil {
		cfg.Keys = map[string]string{}
	}
	delete(cfg.Keys, container)
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == container })
	if i < 0 {
		return Refusal("Croft doesn't know an app in that container")
	}
	a := p.apps[i]
	call, ok := a.pack.KeyedCall()
	if !ok {
		return Refusal(a.name + " doesn't need a key")
	}
	if !saved { // With one, a person may want to replace it.
		k := p.stateOfKey(ctx, a)
		if k == nil {
			return Refusal(a.name + " answers without a key")
		}
		if k.State == KeyFound {
			return Refusal("Croft reads the key from " + a.name + "'s own settings, so it needs none from you")
		}
	}
	p.cfg.Keys[container] = key
	_, failed := p.newClient(a).ask(ctx, call)
	switch {
	case failed == nil:
		return nil
	case failed.refused:
		return Refusal(a.name + " doesn't accept that key. Croft didn't save it")
	default:
		return Refusal("Croft can't ask " + a.name + " whether the key works, so it didn't save it. " + shorten(clean(failed.reason)))
	}
}
