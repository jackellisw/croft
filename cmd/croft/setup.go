package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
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
	var typed map[string]string
	again := func(ctx context.Context) (change.Plan, error) {
		stack, err := readWanted(args[0])
		if err != nil {
			return change.Plan{}, err
		}
		cfg, err := configure("", false)
		if err != nil {
			return change.Plan{}, err
		}
		cfg.SignIns.Typed = typed
		if err := stack.Take(typed, nil); err != nil {
			return change.Plan{}, err
		}
		plan, left, err := planStack(ctx, cfg, &stack)
		finish = left
		return plan, err
	}
	plan, err := again(ctx)
	if u, ok := errors.AsType[setup.Unanswered](err); ok {
		_, _ = fmt.Fprintf(out, "%s.\n\n", strings.Replace(u.Error(), "croft", "Croft", 1))
		if typed, err = askAll(in, out, slices.Concat(u.Needed, u.More)); err == nil {
			plan, err = again(ctx)
		}
	}
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't build this stack.\n%v\n", err)
		return 2
	}
	code := carryOut(ctx, plan, again, "", typed, in, out, errOut)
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

// ours reports whether a container belongs to the stack in a folder that Croft built.
func ours(c docker.Container, folder string) bool {
	return c.Compose != nil && c.Compose.Project == setup.Project && c.Compose.Dir == folder
}

// machine finds out what the plan for a stack depends on. Of other stacks, it
// takes only the names and the ports.
func machine(containers []docker.Container, known []pack.Pack, folder string) (setup.Now, error) {
	ports, err := listening()
	if err != nil {
		return setup.Now{}, err
	}
	now := setup.Now{Containers: map[string]bool{}, Names: map[string]bool{}, Ports: ports, Used: func(folder string) bool {
		inside, err := os.ReadDir(folder)
		return len(inside) > 0 || err != nil && !errors.Is(err, os.ErrNotExist)
	}, Read: func(file string) ([]byte, error) {
		text, err := os.ReadFile(file) //nolint:gosec // It is in the folder that the user names.
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return append([]byte{}, text...), err
	}}
	for _, c := range containers {
		if ours(c, folder) {
			now.Containers[c.Name] = c.State.Running && !c.State.Paused
			continue
		}
		now.Names[c.Name] = true
		for _, p := range c.Published {
			now.Ports[p.Outside] = true
		}
		// This one has no ports of its own to list, and while it is stopped, nothing listens on them.
		if p, ok := engine.Known(c, known); ok && c.HostNetwork && p.Run != nil {
			for _, port := range p.Run.Ports {
				now.Ports[port] = true
			}
		}
	}
	return now, nil
}

// listening returns the ports that something on this machine listens on. The
// format is in https://www.kernel.org/doc/html/latest/networking/proc_net_tcp.html.
func listening() (map[int]bool, error) {
	const listens = "0A"
	ports := map[int]bool{}
	for _, file := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		text, err := os.ReadFile(file) //nolint:gosec // The names are above.
		if errors.Is(err, os.ErrNotExist) {
			continue // This machine has no IPv6.
		}
		if err != nil {
			return nil, fmt.Errorf("croft can't tell which ports are free: %w", err)
		}
		for line := range strings.Lines(string(text)) {
			fields := strings.Fields(line)
			if len(fields) < 4 || fields[3] != listens {
				continue
			}
			_, port, _ := strings.Cut(fields[1], ":")
			if n, err := strconv.ParseUint(port, 16, 16); err == nil {
				ports[int(n)] = true
			}
		}
	}
	return ports, nil
}

// keepsApart makes sure that a new stack gets a folder that no other stack uses.
// Once the stack is there, a container that shares its folder came later, such
// as one that makes backups.
func keepsApart(containers []docker.Container, folder string) error {
	if slices.ContainsFunc(containers, func(c docker.Container) bool { return ours(c, folder) }) {
		return nil
	}
	// A name that leads elsewhere would hide that two folders are the same.
	places := []string{folder}
	if err := clash(containers, places); err != nil {
		return err // Croft doesn't even look at a folder that belongs to another stack.
	}
	at := nearest(folder)
	real, err := filepath.EvalSymlinks(at)
	if err != nil {
		return err
	}
	return clash(containers, append(places, filepath.Join(real, strings.TrimPrefix(folder, at))))
}

func clash(containers []docker.Container, places []string) error {
	for _, c := range containers {
		for _, folder := range places {
			if c.Compose != nil && filepath.Clean(c.Compose.Dir) == folder {
				return fmt.Errorf("croft can't use %s, because the Compose file of container %s is there. Choose another folder", places[0], c.Name)
			}
			for _, m := range c.Mounts {
				// A tool that watches the whole machine shares "/", and every folder is inside that.
				if m.Name != "" || m.Source == "" || m.Source == "/" || !within(folder, m.Source) && !within(m.Source, folder) {
					continue
				}
				return fmt.Errorf("croft can't use %s, because container %s uses %s. Choose another folder", places[0], c.Name, m.Source)
			}
		}
	}
	return nil
}

func within(path, folder string) bool {
	between, err := filepath.Rel(folder, path)
	return err == nil && between != ".." && !strings.HasPrefix(between, "../")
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
	if err := canMake(stack.Folder); err != nil {
		errs = append(errs, err)
	}
	for _, d := range stack.Details() {
		text, err := os.ReadFile(d.File)
		if errors.Is(err, os.ErrNotExist) {
			errs = append(errs, errors.New(d.Say))
			continue
		}
		if err == nil {
			err = setup.CheckDetails(text)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("croft can't use %s: %w", d.File, err))
		}
	}
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return err
	}
	mine := stack.Containers()
	if built != nil {
		mine = append(mine, built.Containers()...)
	}
	var there, orphans []string
	for _, c := range containers {
		if !slices.Contains(mine, c.Name) {
			continue
		}
		switch {
		case !ours(c, stack.Folder):
			there = append(there, c.Name)
		case built == nil:
			orphans = append(orphans, c.Name)
		}
	}
	if len(there) > 0 {
		errs = append(errs, fmt.Errorf("there are containers with these names already: %s. Croft doesn't take them over", strings.Join(there, ", ")))
	}
	if len(orphans) > 0 {
		errs = append(errs, fmt.Errorf("croft built these containers before, but %s is gone: %s. Put the file back, or remove the containers", stack.File(), strings.Join(orphans, ", ")))
	}
	return errors.Join(append(errs, noStrangers(containers, mine))...)
}

// noStrangers makes sure that Compose doesn't remove a container that somebody
// else put in the project. It removes the ones that aren't in the file.
func noStrangers(containers []docker.Container, known []string) error {
	var strangers []string
	for _, c := range containers {
		if c.Compose != nil && c.Compose.Project == setup.Project && !slices.Contains(known, c.Name) {
			strangers = append(strangers, c.Name)
		}
	}
	if len(strangers) == 0 {
		return nil
	}
	return fmt.Errorf("these containers are in a Compose project named %s, and Croft didn't put them there: %s", setup.Project, strings.Join(strangers, ", "))
}

// canTakeBack makes sure that a plan which takes back what croft setup did can
// finish. plan.Ready has compared the Compose file.
func canTakeBack(ctx context.Context, cfg engine.Config, plan change.Plan) error {
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return err
	}
	packs, err := pack.Load(packs.FS)
	if err != nil {
		return err
	}
	var known []string
	for _, step := range plan.Steps {
		if slices.Contains([]engine.Action{engine.Remove, engine.Move, engine.Hold, engine.Release}, step.Do) &&
			!slices.ContainsFunc(containers, func(c docker.Container) bool {
				return c.Name == step.Container && c.State.Running && c.Compose != nil && c.Compose.Project == setup.Project
			}) {
			return engine.Refusal(fmt.Sprintf("Container %s isn't running, and Croft has to change its settings for %s. Start it first", step.Container, step.Entry.What))
		}
		if step.File == nil || step.File.Settings {
			continue
		}
		for _, text := range []string{step.File.Old, step.File.Text} {
			stack, err := setup.Written([]byte(text), packs)
			if err != nil {
				return err
			}
			known = append(known, stack.Containers()...)
		}
	}
	return noStrangers(containers, known)
}
