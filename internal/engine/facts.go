package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/hide"
)

// Facts are what somebody else needs to know about some apps before they can
// look for a fault. Croft gets them from Docker, and looks into no folder.
type Facts struct {
	Apps []Fact
	// Hide takes the secrets of this stack out of a text.
	Hide *hide.Hider
	// Unnamed lists the apps that didn't say which services the person uses. The
	// name of such a service can still be in a text then.
	Unnamed []string
}

// A Fact is how the container of an app is set up, and what the app wrote last.
type Fact struct {
	Container string
	Image     string
	// State says whether it runs.
	State    string
	Networks []string
	Folders  []Seen
	// Log has no secrets in it. NoLog means that Croft couldn't read it.
	Log   []string
	NoLog bool
}

// Seen is a folder as this machine sees it, and as the app does.
type Seen struct {
	Here, Inside string
	ReadOnly     bool
}

// FactsOf looks at some containers, and reads the last lines of their logs. It
// leaves out a container without an app that Croft knows.
func FactsOf(ctx context.Context, cfg Config, containers []string, lines int) (Facts, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Facts{}, err
	}
	facts := Facts{}
	facts.Hide, facts.Unnamed = p.forOthers(ctx)
	var apps []app
	for _, name := range containers {
		if i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == name }); i >= 0 {
			apps = append(apps, p.apps[i])
		}
	}
	facts.Apps = make([]Fact, len(apps))
	var all sync.WaitGroup
	for i, a := range apps {
		all.Go(func() {
			f := Fact{Container: a.container.Name, Image: a.container.Image, State: stateOf(a.container.State), Folders: foldersOf(a.container)}
			f.Image, _, _ = strings.Cut(f.Image, "@") // The digest is long, and Docker has it.
			for _, n := range a.container.Networks {
				f.Networks = append(f.Networks, n.Name)
			}
			if a.container.HostNetwork {
				f.Networks = []string{"the server's own"}
			}
			log, err := p.logs(ctx, a, lines, facts.Hide)
			f.Log, f.NoLog = log, err != nil
			facts.Apps[i] = f
		})
	}
	all.Wait()
	return facts, ctx.Err()
}

func stateOf(s docker.State) string {
	switch {
	case s.Restarting:
		return "keeps restarting"
	case s.Paused:
		return "paused"
	case s.Running && s.Health.Status == docker.Unhealthy:
		return "running, but its own health test fails"
	case s.Running:
		return "running"
	case s.FinishedAt.IsZero():
		return "stopped"
	}
	return fmt.Sprintf("stopped at %s with exit code %d", s.FinishedAt.UTC().Format(time.DateTime), s.ExitCode)
}

func foldersOf(c docker.Container) []Seen {
	var found []Seen
	for _, m := range c.Mounts {
		here := m.Source
		if m.Name != "" {
			here = "volume " + m.Name
		}
		found = append(found, Seen{Here: here, Inside: m.Destination, ReadOnly: !m.RW})
	}
	slices.SortFunc(found, func(a, b Seen) int { return strings.Compare(a.Inside, b.Inside) })
	return found
}
