package mounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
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

// The hidden commands that run Helper.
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

// ask runs a second copy of this program to look at path.
//
// A read from a dead mount can block for good, and nothing inside the process
// can cancel it. So ask lets the copy get stuck, and stops waiting after timeout.
func ask(ctx context.Context, command, path string, timeout time.Duration) (State, string) {
	self, err := os.Executable()
	if err != nil {
		return Failed, ""
	}
	// The context doesn't own the helper, because waiting for a stuck process
	// to exit is what ask must never do.
	cmd := exec.Command(self, command, path) //nolint:gosec,noctx // It runs this same program, with no shell.
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return Failed, ""
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			return Failed, ""
		}
		state, target, _ := strings.Cut(out.String(), separator)
		return State(state), target
	case <-timer.C:
	case <-ctx.Done():
	}
	_ = cmd.Process.Kill()
	return Stuck, ""
}

// Helper runs the hidden command in args and writes its answer to w. It may
// never return. It reports false if args hold some other command.
func Helper(args []string, w io.Writer) (bool, error) {
	if len(args) != 2 {
		return false, nil
	}
	var err error
	switch args[0] {
	case folderCommand:
		_, err = io.WriteString(w, string(look(args[1])))
	case linkCommand:
		link, state := firstLink(args[1])
		_, err = io.WriteString(w, strings.Join([]string{string(state), link.Path, link.Target}, separator))
	default:
		return false, nil
	}
	return true, err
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
