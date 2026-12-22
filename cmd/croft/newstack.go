package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/setup"
)

// findChoices lists the apps that Croft can start, and says where the stack would go.
func findChoices(ctx context.Context, keysFile string) (api.Choices, error) {
	cfg, err := configure(keysFile, false)
	if err != nil {
		return api.Choices{}, err
	}
	containers, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return api.Choices{}, err
	}
	found := api.Choices{Folder: usualFolder()}
	found.Room = room(found.Folder)
	switch i := slices.IndexFunc(containers, func(c docker.Container) bool { return c.Compose != nil && c.Compose.Project == setup.Project }); {
	case i >= 0:
		list := setup.Stack{Folder: containers[i].Compose.Dir}.List()
		found.Why = fmt.Sprintf("Croft built a stack in %s already. To change it, edit %s and run croft setup with it.", containers[i].Compose.Dir, list)
	case os.Getuid() == 0:
		found.Why = "Croft runs as root now, and root would then own your films. Stop Croft, and start it as an ordinary user who can use Docker."
	}
	found.Apps, found.Accounts = desk.Offers(cfg.Packs)
	return found, nil
}

// planNew plans the stack that a person put together on the page.
func planNew(ctx context.Context, keysFile string, wanted api.Wanted) (desk.Work, error) {
	work := desk.Work{Typed: wanted.Typed}
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, err := configure(keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		stack, err := setup.New(setup.Wanted{
			Folder: wanted.Folder, User: fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), Timezone: timezone(), Apps: wanted.Apps,
		}, cfg.Packs)
		if err != nil {
			return change.Plan{}, no(err)
		}
		if err := stack.Take(wanted.Typed); err != nil {
			return change.Plan{}, no(err)
		}
		plan, finish, err := planStack(ctx, cfg, stack)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Finish = finish
		work.Review, err = desk.Review(stack)
		return plan, err
	}
	plan, err := work.Again(ctx)
	if err != nil {
		return desk.Work{}, err
	}
	work.Plan, work.Title, work.Why = plan, plan.Title, plan.Say
	return work, nil
}

// no turns everything that is wrong with somebody's choices into one answer.
func no(err error) error {
	var say []string
	for line := range strings.Lines(err.Error()) {
		if line = strings.TrimSpace(line); line != "" {
			say = append(say, strings.ToUpper(line[:1])+strings.TrimSuffix(line[1:], ".")+".")
		}
	}
	return api.Refusal(strings.Join(say, " "))
}

// nearest is the folder itself, or the first one above it that is there.
func nearest(folder string) string {
	for {
		if _, err := os.Stat(folder); err == nil || !errors.Is(err, os.ErrNotExist) || folder == "/" {
			return folder
		}
		folder = filepath.Dir(folder)
	}
}

const mayWrite = 2 // W_OK in access(2).

func canMake(folder string) error {
	at := nearest(folder)
	if err := syscall.Access(at, mayWrite); err != nil {
		return fmt.Errorf("you can't make %s, because you can't write in %s. Choose another folder, or make this one first with: sudo install -d -o %d -g %d '%s'", folder, at, os.Getuid(), os.Getgid(), folder)
	}
	return nil
}

func usualFolder() string {
	const usual = "/srv/media"
	home, err := os.UserHomeDir()
	if canMake(usual) == nil || err != nil {
		return usual
	}
	return filepath.Join(home, "media")
}

// room says how much space is free where the folder is, or would be.
func room(folder string) string {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(nearest(folder), &disk); err != nil || disk.Bsize <= 0 {
		return ""
	}
	free := float64(disk.Bavail) * float64(disk.Bsize) / 1e9
	if free >= 1000 {
		return fmt.Sprintf("%.1f TB free", free/1000)
	}
	return fmt.Sprintf("%.0f GB free", free)
}

// timezone is the name of this machine's time zone.
func timezone() string {
	link, _ := os.Readlink("/etc/localtime")
	_, zone, _ := strings.Cut(link, "zoneinfo/")
	for _, name := range []string{os.Getenv("TZ"), zone} {
		if _, err := time.LoadLocation(name); err == nil && name != "" && name != "Local" {
			return name
		}
	}
	return "Etc/UTC"
}

// planStack plans the way from what is in the stack's folder to the stack. It
// also returns what is left for the user to do.
func planStack(ctx context.Context, cfg engine.Config, stack setup.Stack) (change.Plan, []string, error) {
	built, err := readBuilt(stack.File())
	if err != nil {
		return change.Plan{}, nil, err
	}
	if err := canBuild(ctx, cfg, stack, built); err != nil {
		return change.Plan{}, nil, err
	}
	now, err := machine(ctx, cfg)
	if err != nil {
		return change.Plan{}, nil, err
	}
	work, err := stack.Work(built, now)
	if err != nil {
		return change.Plan{}, nil, err
	}
	return change.Build(change.Plan{
		Title: work.Title, Say: work.Say, Steps: work.Steps, Back: work.Back, Undo: work.Undo, Done: work.Done, Undone: work.Undone, Costs: work.Costs,
	}), work.Finish, nil
}
