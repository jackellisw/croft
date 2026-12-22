package pages

import (
	"context"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
)

// Settings says whether there is a password, and which apps have a key.
func (p Pages) Settings(ctx context.Context) (api.Settings, error) {
	set, err := p.HasPassword()
	if err != nil {
		return api.Settings{}, err
	}
	cfg, err := p.Configure()
	if err != nil {
		return api.Settings{}, err
	}
	found, err := engine.Keys(ctx, cfg)
	if err != nil {
		return api.Settings{}, err
	}
	s := api.Settings{Password: set, Keys: []api.AppKey{}}
	for _, k := range found {
		s.Keys = append(s.Keys, api.AppKey{App: k.Container, Pack: k.Pack, Name: k.Name, State: string(k.State), Where: k.Where})
	}
	return s, nil
}
