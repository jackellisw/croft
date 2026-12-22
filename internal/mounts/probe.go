package mounts

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackellisw/croft/internal/helper"
)

// State is what Probe found at a path.
type State string

// The states Probe can report.
const (
	// Live means the folder opened.
	Live State = "live"
	// Dead means the program behind the mount has gone.
	Dead State = "dead"
	// Stuck means nothing came back in time.
	Stuck State = "stuck"
	// Missing means the path isn't there.
	Missing State = "missing"
	// Denied means Croft isn't allowed to look.
	Denied State = "denied"
	// Failed means something else went wrong.
	Failed State = "failed"
)

// The names of the hidden commands.
const (
	folderCommand = "probe-folder"
	linkCommand   = "probe-link"
)

// Probe opens the folder at path and lists at most one name.
func Probe(ctx context.Context, path string, timeout time.Duration) State {
	state, _ := ask(ctx, folderCommand, path, timeout)
	return state
}

// A Link is a symbolic link and where it points.
type Link struct{ Path, Target string }

// FirstLink returns the first link on the way to path, which can be a folder
// above it or path itself. It returns no Link if there is none. It doesn't go
// past the link. The Link means something only if the State is Live.
func FirstLink(ctx context.Context, path string, timeout time.Duration) (Link, State) {
	state, answer := ask(ctx, linkCommand, path, timeout)
	link, target, _ := strings.Cut(answer, separator)
	return Link{link, target}, state
}

// separator can't be part of a path.
const separator = "\x00"

func ask(ctx context.Context, command, path string, timeout time.Duration) (State, string) {
	out, err := helper.Ask(ctx, command, path, timeout)
	switch {
	case errors.Is(err, helper.ErrStuck):
		return Stuck, ""
	case err != nil:
		return Failed, ""
	}
	state, answer, _ := strings.Cut(out, separator)
	return State(state), answer
}

// Commands are the hidden commands this package needs.
var Commands = map[string]helper.Command{
	folderCommand: func(path string) string { return string(look(path)) },
	linkCommand: func(path string) string {
		link, state := firstLink(path)
		return strings.Join([]string{string(state), link.Path, link.Target}, separator)
	},
}

func firstLink(path string) (Link, State) {
	path = filepath.Clean(path)
	for i := 1; i <= len(path); i++ {
		if i < len(path) && path[i] != '/' {
			continue
		}
		target, err := os.Readlink(path[:i])
		if errors.Is(err, syscall.EINVAL) {
			continue // It exists, but it isn't a link.
		}
		return Link{path[:i], target}, stateOf(err)
	}
	return Link{}, Live
}

func look(path string) State {
	f, err := os.Open(path) //nolint:gosec // The path comes from Docker's mount list. Only a State is returned.
	if err == nil {
		_, err = f.Readdirnames(1)
		_ = f.Close()
	}
	return stateOf(err)
}

func stateOf(err error) State {
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return Live
	case errors.Is(err, syscall.ENOTCONN):
		return Dead
	case errors.Is(err, fs.ErrNotExist):
		return Missing
	case errors.Is(err, fs.ErrPermission):
		return Denied
	default:
		return Failed
	}
}
