package pages

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Catalog lists every app that Croft knows. It needs Docker, because an app
// that is installed must not look as if it isn't.
func (p Pages) Catalog(ctx context.Context) ([]api.CatalogApp, error) {
	cfg, err := p.Configure()
	if err != nil {
		return nil, err
	}
	installed, err := engine.Apps(ctx, cfg)
	if err != nil {
		return nil, err
	}
	list := []api.CatalogApp{}
	for _, known := range cfg.Packs {
		a := api.CatalogApp{
			Pack: known.ID, Name: known.Name, What: known.What, Group: known.Group(), Support: api.ChecksOnly,
			Installed: slices.ContainsFunc(installed, func(a engine.App) bool { return a.Pack == known.ID }),
		}
		if known.Starts() {
			a.Support = api.SetsUp
			a.Usual = known.Run.Choice != nil && known.Run.Choice.Usual
		}
		list = append(list, a)
	}
	slices.SortFunc(list, func(a, b api.CatalogApp) int {
		return cmp.Or(
			slices.Index(pack.Groups, a.Group)-slices.Index(pack.Groups, b.Group),
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return list, nil
}
