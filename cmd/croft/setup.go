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

// readBuilt returns the stack that Croft built in the folder before. It is nil if there is none.
func readBuilt(file string) (*setup.Stack, error) {
	data, err := os.ReadFile(file) //nolint:gosec // It is in the folder that the user names.
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	known, err := pack.Load(packs.FS)
	if err != nil {
		return nil, err
	}
	stack, err := setup.Written(data, known)
	if err != nil {
		return nil, fmt.Errorf("croft can't build on %s: %w", file, err)
	}
	return &stack, nil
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

// setUp builds the stack that a croft.yaml asks for, or changes it if it is there.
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
		built, err := readBuilt(stack.File())
		if err != nil {
			return change.Plan{}, err
		}
		if err := canBuild(ctx, cfg, stack, built); err != nil {
			return change.Plan{}, err
		}
		work, err := stack.Work(built)
		if err != nil {
			return change.Plan{}, err
		}
		finish = work.Finish
		return change.Build(change.Plan{
			Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done, Undone: work.Undone,
		}), nil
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
	if len(finish) == 0 {
		return 0
	}
	_, _ = fmt.Fprintln(out, "\nThis is left for you to do:")
	for _, say := range finish {
		_, _ = fmt.Fprintln(out, "  "+say)
	}
	return 0
}

// canBuild makes sure that the stack gets in nobody's way. built is the one that is there now, if any.
func canBuild(ctx context.Context, cfg engine.Config, stack setup.Stack, built *setup.Stack) error {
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
	containers, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return err
	}
	mine := stack.Containers()
	if built != nil {
		mine = append(mine, built.Containers()...)
	}
	var there, strangers []string
	for _, c := range containers {
		project := c.Compose != nil && c.Compose.Project == setup.Project
		inFolder := project && c.Compose.Dir == stack.Folder
		switch known := slices.Contains(mine, c.Name); {
		case known && !inFolder:
			there = append(there, c.Name)
		case project && !known:
			strangers = append(strangers, c.Name)
		}
	}
	if len(there) > 0 {
		errs = append(errs, fmt.Errorf("there are containers with these names already: %s. Croft doesn't take them over", strings.Join(there, ", ")))
	}
	if len(strangers) > 0 {
		// Compose would remove them, because they aren't in the file.
		errs = append(errs, fmt.Errorf("these containers are in a Compose project named %s, and Croft didn't put them there: %s", setup.Project, strings.Join(strangers, ", ")))
	}
	return errors.Join(errs...)
}
