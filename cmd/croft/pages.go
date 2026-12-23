package main

import (
	"context"
	"path/filepath"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	hardware "github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/owner"
	"github.com/jackellisw/croft/internal/pages"
)

// newPages connects the pages to this machine.
func newPages(keysFile string, warmer pages.Warmer, visits *owner.Desk) (pages.Pages, error) {
	reference, err := pages.OwnReference()
	if err != nil {
		return pages.Pages{}, err
	}
	fullKeysFile := keysFile // An agent can start Croft in another folder.
	if keysFile != "" {
		if fullKeysFile, err = filepath.Abs(keysFile); err != nil {
			return pages.Pages{}, err
		}
	}
	return pages.Pages{
		KeysFile:  fullKeysFile,
		Warmer:    warmer,
		Mover:     mover{keysFile},
		Trier:     trier{keysFile},
		Owners:    owners{keysFile, visits},
		Opener:    opener{keysFile},
		Reference: reference,
		Machine:   hardware.Read,
		Reading: func() (engine.Config, error) {
			const readMedia = true
			return configure(keysFile, readMedia)
		},
		Plays:  func(ctx context.Context) ([]pages.Played, error) { return seen[pages.Played](ctx, seenPlays) },
		Speeds: func(ctx context.Context) (engine.Speeds, error) { return speeds(ctx, keysFile) },
		Allowances: func(ctx context.Context) ([]pages.Allowance, error) {
			return seen[pages.Allowance](ctx, seenPlans)
		},
		Tests: func(ctx context.Context) ([]pages.SpeedTest, error) { return seen[pages.SpeedTest](ctx, seenSpeed) },
		Keep: func(ctx context.Context, test pages.SpeedTest) error {
			dir, err := stateDir()
			if err != nil {
				return err
			}
			return history.See(ctx, dir, seenSpeed, test.At.Format(time.RFC3339Nano), test, mostSpeed)
		},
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
	}, nil
}

// seen returns what Croft remembers of a kind, with the newest first.
func seen[T any](ctx context.Context, kind string) ([]T, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	return history.Seen[T](ctx, dir, kind)
}
