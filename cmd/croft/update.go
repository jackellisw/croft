package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// update moves one app to its newest image. Without a name, it lists what is new.
func update(ctx context.Context, args []string, in *os.File, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	keysFile := flags.String("keys", "", "")
	noRead := flags.Bool("no-read", false, "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 1 {
		flags.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(ctx, stops...)
	defer stop()
	cfg, err := configure(*keysFile, false)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't check your stack:", err)
		return 2
	}
	if flags.NArg() == 0 {
		return listUpdates(ctx, cfg, out, errOut)
	}
	name := flags.Arg(0)
	again := func(ctx context.Context) (change.Plan, error) {
		u, err := planUpdate(ctx, cfg, name)
		if err != nil {
			return change.Plan{}, err
		}
		return change.Update(u, !*noRead), nil
	}
	plan, err := again(ctx)
	if no, ok := errors.AsType[engine.NoSignIn](err); ok {
		_, _ = fmt.Fprintf(out, "%v.\n\n", err)
		cfg.SignIns.Typed, err = askAll(in, out, []pack.Question{setup.AskSignIn(no.Pack)})
		if err == nil {
			plan, err = again(ctx)
		}
	}
	if errors.Is(err, engine.UpToDate) {
		_, _ = fmt.Fprintf(out, "There is nothing newer for %s.\n", name)
		return 0
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't update %s. %v.\n", name, err)
		return 2
	}
	return carryOut(ctx, desk.Work{Plan: plan, Again: again, Typed: cfg.SignIns.Typed}, *keysFile, in, out, errOut)
}

func planUpdate(ctx context.Context, cfg engine.Config, container string) (engine.Update, error) {
	if !containerName.MatchString(container) {
		return engine.Update{}, engine.Refusal("That isn't the name of a container")
	}
	copies, old, err := copiesFor(container)
	if err != nil {
		return engine.Update{}, err
	}
	return engine.PlanUpdate(ctx, cfg, docker.Hash, newer, container, copies, old)
}

// newer finds a newer image for an app in a stack that Croft built. That is the
// one in the app's pack, because the rig has tested it.
func newer(c docker.Container) (engine.Pinned, error) {
	const no = " is fixed to one exact image in your Compose file. Change it there to update"
	if c.Compose == nil || c.Compose.Project != setup.Project || len(c.Compose.Files) != 1 {
		return engine.Pinned{}, engine.Refusal(c.Name + no)
	}
	stack, err := readBuilt(c.Compose.Files[0])
	if err != nil || stack == nil || stack.File() != c.Compose.Files[0] {
		return engine.Pinned{}, engine.Refusal(c.Name + no)
	}
	known, err := pack.Load(packs.FS)
	if err != nil {
		return engine.Pinned{}, err
	}
	return stack.Newer(c.Name, known)
}

// copiesFor returns a new place for a copy of the container's data, and the
// places of the copies from earlier updates.
func copiesFor(container string) (fresh string, old []string, err error) {
	dir, err := stateDir()
	if err != nil {
		return "", nil, err
	}
	dir = filepath.Join(dir, "copies", container)
	updates, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", nil, err
	}
	last := 0
	for _, u := range updates {
		n, err := strconv.Atoi(u.Name())
		if err != nil {
			continue // Croft didn't make it.
		}
		last = max(last, n)
		folders, err := os.ReadDir(filepath.Join(dir, u.Name()))
		if err != nil {
			return "", nil, err
		}
		for _, f := range folders {
			folder := filepath.Join(dir, u.Name(), f.Name())
			if inside, err := os.ReadDir(folder); err == nil && len(inside) == 0 {
				continue // There is nothing left to delete.
			}
			old = append(old, folder)
		}
	}
	return filepath.Join(dir, strconv.Itoa(last+1)), old, nil
}

func listUpdates(ctx context.Context, cfg engine.Config, out, errOut io.Writer) int {
	list, err := findUpdates(ctx, cfg)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't check your stack:", err)
		return 2
	}
	for _, u := range list {
		switch {
		case u.Newer:
			_, _ = fmt.Fprintf(out, "%s has a newer image. To update it, run: croft update %s\n", u.App, u.Container)
		case u.Why == "":
			_, _ = fmt.Fprintf(out, "%s is up to date.\n", u.App)
		default:
			_, _ = fmt.Fprintln(out, u.Why)
		}
	}
	return 0
}

// findUpdates looks for a newer image for each app.
func findUpdates(ctx context.Context, cfg engine.Config) ([]api.Update, error) {
	report, err := engine.Check(ctx, cfg)
	if err != nil {
		return nil, err
	}
	list := []api.Update{}
	for _, a := range report.Apps {
		u := api.Update{Container: a.Container, App: a.Name, From: a.Version}
		next, err := planUpdate(ctx, cfg, a.Container)
		var no engine.Refusal
		var ask engine.NoSignIn
		switch {
		case err == nil:
			u.Newer, u.To = true, next.To
		case errors.Is(err, engine.UpToDate):
		case errors.As(err, &ask):
			u.Why = fmt.Sprintf("%v. To type it, run: croft update %s", err, a.Container)
			u.SignIn = new(desk.Account(setup.AskSignIn(ask.Pack)))
		case errors.As(err, &no):
			u.Why = fmt.Sprintf("Croft can't update %s. %v.", a.Name, no)
		default:
			u.Why = fmt.Sprintf("Croft couldn't find out about %s: %v.", a.Name, err)
		}
		list = append(list, u)
	}
	return list, nil
}

// undo takes back the last change that can be undone.
func undo(ctx context.Context, args []string, in *os.File, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("undo", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(ctx, stops...)
	defer stop()
	again, err := planUndo(ctx, *keysFile)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't read its history: %v.\n", err)
		return 2
	}
	plan, err := again(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't undo anything. %v.\n", err)
		return 2
	}
	return carryOut(ctx, desk.Work{Plan: plan, Again: again}, *keysFile, in, out, errOut)
}

// planUndo returns what makes the plan to take back the last change.
func planUndo(ctx context.Context, keysFile string) (func(context.Context) (change.Plan, error), error) {
	entries, err := readHistory(ctx)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (change.Plan, error) {
		plan, err := change.TakeBack(entries, time.Now())
		if err != nil {
			return change.Plan{}, err
		}
		if err := plan.Ready(); err != nil {
			return change.Plan{}, err
		}
		cfg, err := configure(keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		if plan.New {
			return plan, canTakeBack(ctx, cfg, plan)
		}
		if err := isOurs(ctx, cfg, plan); err != nil {
			return change.Plan{}, err
		}
		if plan.App == "" {
			// A setting and a file are compared again just before they change.
			return plan, engine.CanMakeAgain(ctx, cfg, docker.Hash, plan.Steps)
		}
		return plan, engine.CanUndo(ctx, cfg, docker.Hash, plan.App, plan.Newest, plan.Affects)
	}, nil
}

// isOurs makes sure that a plan stays inside the stack that Croft looks after.
// The change that it takes back can be from before a person chose another one.
func isOurs(ctx context.Context, cfg engine.Config, plan change.Plan) error {
	ours, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return err
	}
	all, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return err
	}
	in := func(list []docker.Container, name string) bool {
		return slices.ContainsFunc(list, func(c docker.Container) bool { return c.Name == name })
	}
	for _, step := range plan.Steps {
		if in(all, step.Container) && !in(ours, step.Container) {
			return engine.Refusal("The last change was in container " + step.Container + ", and Croft doesn't look after that one now. To see which stack it looks after, run: croft use")
		}
	}
	return nil
}
