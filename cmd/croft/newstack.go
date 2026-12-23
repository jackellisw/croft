package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	hardware "github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/pages"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// findChoices lists the apps that Croft can start, and says where the stack would go.
func findChoices(ctx context.Context, keysFile string) (api.Choices, error) {
	cfg, err := configure(keysFile, false)
	if err != nil {
		return api.Choices{}, err
	}
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return api.Choices{}, err
	}
	found := api.Choices{Folder: usualFolder(containers)}
	found.Room = room(found.Folder)
	here, free := hardware.Read(devices(found.Folder)), freeAt(found.Folder)
	found.Machine, found.Fits = pages.Describe(here), string(pages.Fits(here, free))
	switch i := slices.IndexFunc(containers, func(c docker.Container) bool { return c.Compose != nil && c.Compose.Project == setup.Project }); {
	case i >= 0:
		list := setup.Stack{Folder: containers[i].Compose.Dir}.List()
		found.Why = fmt.Sprintf("Croft built a stack in %s already. To change it, edit %s and run croft setup with it.", containers[i].Compose.Dir, list)
	case os.Getuid() == 0:
		found.Why = "Croft runs as root now, and root would then own your films. Stop Croft, and start it as an ordinary user who can use Docker."
	}
	known, err := packs.Known()
	if err != nil {
		return api.Choices{}, err
	}
	found.Apps, found.Accounts = desk.Offers(cfg.Packs, known, func(p pack.Pack) bool {
		in, err := cfg.SignIns.For(p, p.Run.Image)
		return in != nil && err == nil
	})
	found.Quality = desk.Quality(cfg.Packs)
	return found, nil
}

// planNew plans the stack that a person put together on the page.
func planNew(ctx context.Context, keysFile string, wanted api.Wanted) (desk.Work, error) {
	var work desk.Work
	work.Forget = func() { clear(wanted.Typed); clear(work.Typed) }
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, err := configure(keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		there, err := standing(ctx, cfg)
		if err != nil {
			return change.Plan{}, no(err)
		}
		var stack setup.Stack
		apps, quality := setup.WithQuality(wanted.Apps, wanted.Quality, cfg.Packs)
		if there != nil && there.Folder == wanted.Folder {
			stack, err = there.Choosing(quality).With(apps, pack.Pace(wanted.Speed), cfg.Packs)
		} else {
			stack, err = setup.New(setup.Wanted{
				Folder: wanted.Folder, User: fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), Timezone: timezone(), Apps: apps, Speed: pack.Pace(wanted.Speed), Quality: quality,
			}, cfg.Packs)
		}
		if err == nil && opens(wanted) {
			stack, err = stack.Opens(cfg.Packs)
		}
		if err != nil {
			return change.Plan{}, no(err)
		}
		stack.Speaks(setup.Language(wanted.Language, serverLanguage()))
		cfg.SignIns.Typed = wanted.Typed
		known, err := packs.Known()
		if err != nil {
			return change.Plan{}, err
		}
		if err := stack.Take(wanted.Typed, known); err != nil {
			return change.Plan{}, no(err)
		}
		plan, finish, err := planStack(ctx, cfg, &stack)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Finish, work.Typed, work.GoOn = finish, stack.Handed(wanted.Typed), "croft setup "+stack.List()
		if there != nil {
			if work.Stops, err = stack.Restarts(*there); err != nil {
				return change.Plan{}, err
			}
		}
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

// opens reports whether the person gave a login, and lets their other devices
// open the apps with it.
func opens(wanted api.Wanted) bool {
	return wanted.Typed["login.password"] != "" && (wanted.Open == nil || *wanted.Open)
}

// planRemove plans to take an app out of the stack that Croft built.
func planRemove(ctx context.Context, keysFile string, ask api.Ask) (desk.Work, error) {
	var work desk.Work
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, err := configure(keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		there, err := standing(ctx, cfg)
		if err != nil {
			return change.Plan{}, no(err)
		}
		if there == nil {
			return change.Plan{}, api.Refusal("Croft can remove apps only from a stack that it built.")
		}
		stack, leaving, err := there.Without(ask.Of, ask.Now, cfg.Packs)
		if err != nil {
			return change.Plan{}, no(err)
		}
		plan, _, err := planStack(ctx, cfg, &stack)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Title, work.Why, work.Parts = leaving.Title, leaving.Why, leaving.Parts(plan.Steps)
		work.CanFinish, work.Finishes, work.GoOn = leaving.CanFinish, leaving.Finishes, "croft setup "+stack.List()
		work.Stops, err = stack.Restarts(*there)
		return plan, err
	}
	plan, err := work.Again(ctx)
	work.Plan = plan
	return work, err
}

// standing returns the stack that Croft built on this machine. It is nil if no
// container of one is there.
func standing(ctx context.Context, cfg engine.Config) (*setup.Stack, error) {
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(containers, func(c docker.Container) bool { return c.Compose != nil && c.Compose.Project == setup.Project })
	if i < 0 {
		return nil, nil
	}
	return readBuilt(setup.Stack{Folder: containers[i].Compose.Dir}.File())
}

// unfinished reports whether Croft built the stack with this Compose file, and
// stopped before the steps that wait for a new app.
func unfinished(ctx context.Context, compose string) (bool, error) {
	dir, err := stateDir()
	if err != nil {
		return false, err
	}
	entries, _, err := history.Read(ctx, dir)
	return change.Unfinished(entries, compose), err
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
		if _, err := os.Stat(folder); err == nil || !errors.Is(err, os.ErrNotExist) || folder == "/" { //nolint:gosec // The person chose this folder, and Croft only asks whether it is there.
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

// usualFolder suggests a folder that no other stack uses.
func usualFolder(containers []docker.Container) string {
	folders := []string{"/srv/media", "/srv/croft"}
	if home, err := os.UserHomeDir(); err == nil {
		folders = append(folders, filepath.Join(home, "media"), filepath.Join(home, "croft"))
	}
	for _, folder := range folders {
		if keepsApart(containers, folder) == nil && canMake(folder) == nil {
			return folder
		}
	}
	return folders[0]
}

// room says how much space is free where the folder is, or would be.
func room(folder string) string {
	bytes := freeAt(folder)
	if bytes == 0 {
		return ""
	}
	free := float64(bytes) / 1e9
	if free >= 1000 {
		return fmt.Sprintf("%.1f TB free", free/1000)
	}
	return fmt.Sprintf("%.0f GB free", free)
}

// freeAt is the same in bytes. It is 0 if Croft can't tell.
func freeAt(folder string) uint64 {
	var disk syscall.Statfs_t
	if err := syscall.Statfs(nearest(folder), &disk); err != nil || disk.Bsize <= 0 {
		return 0
	}
	return disk.Bavail * uint64(disk.Bsize)
}

// devices returns the number of the disk that holds a folder, such as "8:1".
func devices(folder string) []string {
	var file syscall.Stat_t
	if err := syscall.Stat(nearest(folder), &file); err != nil {
		return nil
	}
	return []string{fmt.Sprintf("%d:%d", unix.Major(file.Dev), unix.Minor(file.Dev))}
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

// serverLanguage is what this machine calls its language, such as "de_DE.UTF-8".
func serverLanguage() string {
	return cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}

// planStack plans the way from what is in the stack's folder to the stack. It
// gives the stack its names and ports, and also returns what is left for the
// user to do. more are steps that come after all others.
func planStack(ctx context.Context, cfg engine.Config, stack *setup.Stack, more ...engine.Step) (change.Plan, []string, error) {
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return change.Plan{}, nil, err
	}
	if err := keepsApart(containers, stack.Folder); err != nil {
		return change.Plan{}, nil, err
	}
	built, err := readBuilt(stack.File())
	if err != nil {
		return change.Plan{}, nil, err
	}
	now, err := machine(containers, cfg.Packs, stack.Folder)
	if err != nil {
		return change.Plan{}, nil, err
	}
	now.SignIns = cfg.SignIns
	if now.Unfinished, err = unfinished(ctx, stack.File()); err != nil {
		return change.Plan{}, nil, err
	}
	now.Has = func(image string) bool {
		_, err := cfg.Docker.ImageID(ctx, image)
		return err == nil
	}
	if built == nil {
		stack.Speaks(setup.Language(serverLanguage()))
	}
	stack.At(atHome())
	stack.Settle(built, now)
	if err := canBuild(ctx, cfg, *stack, built); err != nil {
		return change.Plan{}, nil, err
	}
	work, err := stack.Work(built, now)
	if err != nil {
		return change.Plan{}, nil, err
	}
	var ports []string
	for _, p := range work.Ports {
		ports = append(ports, fmt.Sprintf("%-16s http://localhost:%d", p.App, p.Port))
	}
	return change.Build(change.Plan{
		Ports: ports,
		Title: work.Title, Say: work.Say, Whole: work.Whole, Steps: append(work.Steps, more...), Back: work.Back, Undo: work.Undo, Done: work.Done, Undone: work.Undone, Costs: work.Costs,
	}), work.Finish, nil
}
