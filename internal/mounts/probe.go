package mounts

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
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

// HelperCommand is the hidden command that runs Helper.
const HelperCommand = "probe-folder"

// Probe opens the folder at path and lists at most one name.
//
// A read from a dead mount can block for good, and nothing inside the process
// can cancel it. So Probe asks a second copy of this program to look, and
// stops waiting after timeout.
func Probe(ctx context.Context, path string, timeout time.Duration) State {
	self, err := os.Executable()
	if err != nil {
		return Failed
	}
	// The context doesn't own the helper, because waiting for a stuck process
	// to exit is what Probe must never do.
	cmd := exec.Command(self, HelperCommand, path) //nolint:gosec,noctx // It runs this same program, with no shell.
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return Failed
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			return Failed
		}
		return State(out.String())
	case <-timer.C:
	case <-ctx.Done():
	}
	_ = cmd.Process.Kill()
	return Stuck
}

// Helper looks at path and writes its State to w. It may never return.
func Helper(path string, w io.Writer) error {
	_, err := io.WriteString(w, string(look(path)))
	return err
}

func look(path string) State {
	f, err := os.Open(path) //nolint:gosec // The path comes from Docker's mount list. Only a State is returned.
	if err == nil {
		_, err = f.Readdirnames(1)
		_ = f.Close()
	}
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
