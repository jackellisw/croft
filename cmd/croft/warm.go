package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/warm"
)

const seenWarm = "warm"

// newWarmer connects the warm up to this machine. It reads no film before
// somebody has switched it on.
func newWarmer(keysFile string) *warm.Watcher {
	return warm.New(warm.Links{
		Open: func(ctx context.Context) (warm.Eyes, string, error) {
			// Of all that a Scout does, only Warm reads a film. The Watcher calls that
			// if the switch is on.
			const readMedia = true
			cfg, err := configure(keysFile, readMedia)
			if err != nil {
				return nil, "", err
			}
			scout, err := engine.NewScout(ctx, cfg)
			if err != nil {
				return nil, "", err
			}
			socket, err := docker.SocketFromEnv()
			if err != nil {
				return nil, "", err
			}
			stack, _, err := chosen(ctx, docker.New(socket))
			if stack == "" {
				stack = everything
			}
			return scout, stack, err
		},
		Load: loadWarm,
		Save: func(s warm.Settings) error {
			file, err := warmFile()
			if err != nil {
				return err
			}
			return writeSettings(file, s)
		},
		Recall: func(ctx context.Context) (warm.State, error) {
			states, err := seen[warm.State](ctx, seenWarm)
			if err != nil || len(states) == 0 {
				return warm.State{}, err
			}
			return states[0], nil
		},
		Remember: func(ctx context.Context, s warm.State) error {
			dir, err := stateDir()
			if err != nil {
				return err
			}
			return history.See(ctx, dir, seenWarm, "", s, 1)
		},
	})
}

func warmFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "croft", "warm.json"), err
}

func loadWarm() (warm.Settings, error) {
	file, err := warmFile()
	if err != nil {
		return warm.Settings{}, err
	}
	text, err := os.ReadFile(file) //nolint:gosec // Croft chose this file.
	if errors.Is(err, os.ErrNotExist) {
		return warm.Settings{}, nil // Nobody has said yes.
	}
	if err != nil {
		return warm.Settings{}, err
	}
	var s warm.Settings
	if err := json.Unmarshal(text, &s); err != nil {
		return warm.Settings{}, fmt.Errorf("croft can't read %s: %w", file, err)
	}
	return s, nil
}
