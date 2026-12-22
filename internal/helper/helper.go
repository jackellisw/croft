// Package helper asks a second copy of Croft to touch files that could block.
//
// A read from a dead mount can block for good, and nothing inside the process
// can cancel it. So Croft lets the copy get stuck, and stops waiting.
package helper

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"time"
)

// ErrStuck means no answer came back in time.
var ErrStuck = errors.New("nothing came back in time")

// A Command does one hidden job. It takes one argument and returns the answer.
type Command func(arg string) string

// Ask runs command in a second copy of this program and returns what it wrote.
// Other users can see arg, so it must not hold a secret. The answer can.
func Ask(ctx context.Context, command, arg string, timeout time.Duration) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	// The context doesn't own the copy, because waiting for a stuck process to
	// exit is what Ask must never do.
	cmd := exec.Command(self, command, arg) //nolint:gosec,noctx // It runs this same program, with no shell.
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return out.String(), err
	case <-timer.C:
	case <-ctx.Done():
	}
	_ = cmd.Process.Kill()
	return "", ErrStuck
}

// Serve runs the hidden command in args and writes its answer to w. It may
// never return. It reports false if args hold some other command.
func Serve(args []string, w io.Writer, sets ...map[string]Command) (bool, error) {
	if len(args) != 2 {
		return false, nil
	}
	for _, set := range sets {
		if run, ok := set[args[0]]; ok {
			_, err := io.WriteString(w, run(args[1]))
			return true, err
		}
	}
	return false, nil
}
