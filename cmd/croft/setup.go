package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

func readWanted(file string) (setup.Stack, error) {
	data, err := os.ReadFile(file) //nolint:gosec // The user names their own file.
	if err != nil {
		return setup.Stack{}, err
	}
	known, err := pack.Load(packs.FS)
	if err != nil {
		return setup.Stack{}, err
	}
	return setup.Read(data, known)
}

// compose prints the Compose file for what a croft.yaml asks for. It changes
// nothing, and it doesn't talk to Docker.
func compose(args []string, out, errOut io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprint(errOut, usage)
		return 2
	}
	stack, err := readWanted(args[0])
	var file []byte
	if err == nil {
		file, err = stack.Compose()
	}
	if err == nil {
		_, err = out.Write(file)
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't write a Compose file from %s.\n%v\n", args[0], err)
		return 2
	}
	for _, note := range stack.Notes() {
		_, _ = fmt.Fprintln(errOut, note)
	}
	return 0
}

// setUp builds the stack that a croft.yaml asks for.
func setUp(ctx context.Context, args []string, in *os.File, out, errOut io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprint(errOut, usage)
		return 2
	}
	ctx, stop := signal.NotifyContext(ctx, stops...)
	defer stop()
	var finish []string
	again := func(ctx context.Context) (change.Plan, error) {
		stack, err := readWanted(args[0])
		if err != nil {
			return change.Plan{}, err
		}
		cfg, err := configure("", false)
		if err != nil {
			return change.Plan{}, err
		}
		if err := canBuild(ctx, cfg, stack); err != nil {
			return change.Plan{}, err
		}
		steps, err := stack.Steps()
		if err != nil {
			return change.Plan{}, err
		}
		if finish, err = stack.Finish(); err != nil {
			return change.Plan{}, err
		}
		return change.Build(stack.Folder, steps, stack.Back()), nil
	}
	plan, err := again(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't build this stack.\n%v\n", err)
		return 2
	}
	code := carryOut(ctx, plan, again, "", in, out, errOut)
	if code != 0 {
		return code
	}
	_, _ = fmt.Fprintln(out, "\nThis is left for you to do:")
	for _, say := range finish {
		_, _ = fmt.Fprintln(out, "  "+say)
	}
	return 0
}

// canBuild makes sure that a new stack gets in nobody's way.
func canBuild(ctx context.Context, cfg engine.Config, stack setup.Stack) error {
	var errs []error
	if me := os.Getuid(); me != 0 {
		groups, err := os.Getgroups()
		if err != nil {
			return err
		}
		if stack.UID != me || stack.GID != os.Getgid() && !slices.Contains(groups, stack.GID) {
			errs = append(errs, fmt.Errorf("you are user %d and group %d, so Croft can't make files for user %d and group %d. Change user, or run Croft as that user", me, os.Getgid(), stack.UID, stack.GID))
		}
	}
	for _, d := range stack.Details() {
		if _, err := os.Stat(d.File); err != nil {
			errs = append(errs, errors.New(d.Say))
		}
	}
	text, err := stack.Compose()
	if err != nil {
		return err
	}
	if err := change.SameFile(stack.File(), string(text)); err != nil {
		errs = append(errs, err)
	}
	containers, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return err
	}
	var there []string
	for _, c := range containers {
		mine := c.Compose != nil && c.Compose.Dir == stack.Folder
		if slices.Contains(stack.Containers(), c.Name) && !mine {
			there = append(there, c.Name)
		}
	}
	if len(there) > 0 {
		errs = append(errs, fmt.Errorf("there are containers with these names already: %s. Croft builds only new stacks", strings.Join(there, ", ")))
	}
	return errors.Join(errs...)
}
