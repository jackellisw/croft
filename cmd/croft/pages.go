package main

import (
	"context"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pages"
)

// newPages connects the pages to this machine.
func newPages(keysFile string) pages.Pages {
	return pages.Pages{
		Configure: func() (engine.Config, error) {
			const readMedia = false
			return configure(keysFile, readMedia)
		},
		HasPassword: func() (bool, error) {
			file, err := passwordFile()
			if err != nil {
				return false, err
			}
			return approval.Exists(file)
		},
		Events: func(ctx context.Context) ([]api.Event, error) {
			dir, err := stateDir()
			if err != nil {
				return nil, err
			}
			entries, changing, err := history.Read(ctx, dir)
			if err != nil {
				return nil, err
			}
			return desk.Events(entries, changing, time.Now()), nil
		},
	}
}
