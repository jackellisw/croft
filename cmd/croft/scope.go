package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// Croft looks after one stack, and never looks into another. This decides which.
// See docs/decisions/0025-croft-looks-after-one-stack.md.

const (
	// everything stands for all containers outside Croft's own stack. No Compose
	// project can have this name, because of the space.
	everything = "all containers"
	// stackEnv chooses for a script, whatever a person chose.
	stackEnv = "CROFT_STACK"
)

// project matches the names that Compose allows. A label can hold anything, and
// Croft puts the name in a command that a person can copy.
// https://docs.docker.com/reference/compose-file/version-and-name/#name-top-level-element
var project = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

func scopeOf(stack string) docker.Scope {
	if stack == everything {
		return docker.Scope{Except: setup.Project}
	}
	return docker.Scope{Project: stack}
}

// notChosen means that there are apps, and nobody has said whether Croft may look into them.
type notChosen struct{ stacks []api.Stack }

func (n notChosen) Error() string {
	var text strings.Builder
	text.WriteString("you haven't chosen a stack yet, so Croft looked into none")
	for _, s := range n.stacks {
		_, _ = fmt.Fprintf(&text, "\n  To look after %s, run: %s", describeStack(s), useCommand(s.Name))
	}
	text.WriteString("\n  To set up a new stack beside what is there, run: croft setup CROFT.YAML")
	return text.String()
}

// As makes this a refusal for the page, which has a place of its own to choose.
func (n notChosen) As(target any) bool {
	no, ok := target.(*api.Refusal)
	if ok {
		*no = "Choose which stack Croft looks after first."
	}
	return ok
}

func useCommand(stack string) string {
	if stack == everything {
		return "croft use --all"
	}
	return "croft use " + stack
}

func describeStack(s api.Stack) string {
	apps := fmt.Sprintf("%d apps", s.Apps)
	if s.Apps == 1 {
		apps = "1 app"
	}
	if s.Folder != "" {
		apps += " from " + s.Folder
	}
	return fmt.Sprintf("%s (%s)", s.Name, apps)
}

// here connects to the Docker of this machine. The client sees only the stack
// that Croft looks after. Everything in Croft gets its client from here.
func here(known []pack.Pack) (*docker.Client, error) {
	socket, err := docker.SocketFromEnv()
	if err != nil {
		return nil, err
	}
	client := docker.New(socket)
	return client.In(func(ctx context.Context) (docker.Scope, error) {
		name, _, err := chosen(ctx, client)
		if err != nil || name != "" {
			return scopeOf(name), err
		}
		stacks, err := findStacks(ctx, client, known)
		if err == nil && len(stacks) > 0 {
			err = notChosen{stacks}
		}
		return scopeOf(everything), err // Croft knows none of these apps, so there is nothing to ask.
	}), nil
}

// chosen returns the stack that Croft looks after, or "" if nobody has chosen
// one that is there. built is true if Croft built a stack. That one then comes
// before what a person chose earlier.
func chosen(ctx context.Context, client *docker.Client) (name string, built bool, err error) {
	projects, err := client.Projects(ctx)
	if err != nil {
		return "", false, err
	}
	there := func(name string) bool {
		return name == everything || name == setup.Project || slices.Contains(projects, name)
	}
	built = slices.Contains(projects, setup.Project)
	if name = os.Getenv(stackEnv); name != "" {
		if !there(name) {
			return "", built, api.Refusal(fmt.Sprintf("%s is %q, and there are no containers in a stack with that name.", stackEnv, name))
		}
		return name, built, nil
	}
	if built {
		return setup.Project, true, nil
	}
	if name, err = readChoice(); err != nil || !there(name) {
		return "", false, err
	}
	return name, false, nil
}

// findStacks lists the stacks that have an app Croft knows. It only reads
// Docker's list, and looks into no container.
func findStacks(ctx context.Context, client *docker.Client, known []pack.Pack) ([]api.Stack, error) {
	containers, err := client.Everything(ctx)
	if err != nil {
		return nil, err
	}
	stacks := []api.Stack{}
	outside := 0
	for _, c := range containers {
		if _, ok := engine.Known(c, known); !ok {
			continue
		}
		if c.Compose == nil || c.Compose.Project != setup.Project {
			outside++
		}
		if c.Compose == nil || !project.MatchString(c.Compose.Project) {
			continue
		}
		i := slices.IndexFunc(stacks, func(s api.Stack) bool { return s.Name == c.Compose.Project })
		if i < 0 {
			i = len(stacks)
			stacks = append(stacks, api.Stack{Name: c.Compose.Project, Folder: c.Compose.Dir})
		}
		stacks[i].Apps++
	}
	slices.SortFunc(stacks, func(a, b api.Stack) int { return strings.Compare(a.Name, b.Name) })
	// Some people have a Compose file for each app, or none at all.
	if outside > 0 && !slices.ContainsFunc(stacks, func(s api.Stack) bool { return s.Name != setup.Project && s.Apps == outside }) {
		stacks = append(stacks, api.Stack{Name: everything, Apps: outside})
	}
	return stacks, nil
}

func findScope(ctx context.Context) (api.Scope, error) {
	known, err := pack.Load(packs.FS)
	if err != nil {
		return api.Scope{}, err
	}
	client, err := here(known)
	if err != nil {
		return api.Scope{}, err
	}
	name, built, err := chosen(ctx, client)
	if err != nil {
		return api.Scope{}, err
	}
	stacks, err := findStacks(ctx, client, known)
	return api.Scope{Chosen: name, Built: built, Stacks: stacks}, err
}

// useStack makes Croft look after a stack from now on.
func useStack(ctx context.Context, name string) error {
	if os.Getenv(stackEnv) != "" {
		return api.Refusal(stackEnv + " is set, and it decides which stack Croft looks after. Remove it first.")
	}
	found, err := findScope(ctx)
	if err != nil {
		return err
	}
	switch {
	case found.Built && name != setup.Project:
		return api.Refusal("Croft built a stack here, and looks after that one.")
	case name != setup.Project && name != everything && !slices.ContainsFunc(found.Stacks, func(s api.Stack) bool { return s.Name == name }):
		return api.Refusal(fmt.Sprintf("There is no stack called %q with an app that Croft knows.", name))
	}
	file, err := choiceFile()
	if err != nil {
		return err
	}
	_, err = writeKeys(file, map[string]string{"stack": name})
	return err
}

func choiceFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "croft", "stack.json"), err
}

func readChoice() (string, error) {
	file, err := choiceFile()
	if err != nil {
		return "", nil //nolint:nilerr // Without a home folder, nobody can have chosen.
	}
	text, err := os.ReadFile(file) //nolint:gosec // Croft chose this file.
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var choice struct{ Stack string }
	if err := json.Unmarshal(text, &choice); err != nil {
		return "", fmt.Errorf(`%s must look like {"stack": "name"}`, file)
	}
	return choice.Stack, nil
}

// use chooses the stack that Croft looks after. Without a name, it lists them.
func use(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("use", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	all := flags.Bool("all", false, "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 1 || *all && flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	name := flags.Arg(0)
	if *all {
		name = everything
	}
	if name != "" {
		if err := useStack(ctx, name); err != nil {
			_, _ = fmt.Fprintln(errOut, "Croft didn't change which stack it looks after:", err)
			return 2
		}
	}
	found, err := findScope(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft can't tell which stacks there are:", err)
		return 2
	}
	_, _ = fmt.Fprint(out, describeScope(found))
	return 0
}

func describeScope(found api.Scope) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }
	switch {
	case found.Chosen == "" && len(found.Stacks) == 0:
		line("There is no stack here yet. To set one up, run: croft setup CROFT.YAML")
	case found.Chosen == "":
		line("You haven't chosen a stack yet, so Croft looks into none.")
	case found.Chosen == setup.Project && !found.Built:
		line("Croft looks only after the stack that it builds. There is none yet. To set one up, run: croft setup CROFT.YAML")
	case found.Chosen == everything:
		line("Croft looks after all containers, except a stack that it builds.")
	default:
		line("Croft looks after %s, and looks into nothing else.", found.Chosen)
	}
	for _, s := range found.Stacks {
		if s.Name != found.Chosen && !found.Built {
			line("To look after %s, run: %s", describeStack(s), useCommand(s.Name))
		}
	}
	return text.String()
}
