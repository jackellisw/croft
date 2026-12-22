package pages

import (
	"context"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Storage says where the stack keeps its films, and how much room there is.
func (p Pages) Storage(ctx context.Context) (api.Storage, error) {
	cfg, err := p.Configure()
	if err != nil {
		return api.Storage{}, err
	}
	found, err := engine.StorageOf(ctx, cfg)
	if err != nil {
		return api.Storage{}, err
	}
	s := api.Storage{Disks: []api.Disk{}, Folders: []api.Folder{}}
	for _, d := range found.Disks {
		s.Disks = append(s.Disks, api.Disk{Path: d.Path, Used: d.Used, Free: d.Free})
	}
	for _, f := range found.Places {
		folder := api.Folder{Path: f.Path, Name: f.Name, Disk: f.Disk, Health: healthOf(f.Status), Line: f.Say, Apps: f.Containers}
		if f.Low {
			folder.Health = api.Warning
		}
		s.Folders = append(s.Folders, folder)
	}
	return s, nil
}

// healthOf turns the answer to a question into what the page shows. Whatever
// Croft didn't check is unknown.
func healthOf(s pack.Status) api.Health {
	switch s {
	case pack.OK:
		return api.OK
	case pack.Broken:
		return api.Broken
	default:
		return api.Unknown
	}
}
