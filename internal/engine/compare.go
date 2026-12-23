package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackellisw/croft/internal/pack"
)

// A Person is somebody who uses a media server. Owner is true for the ones who manage it.
type Person struct {
	Name  string
	Owner bool
}

// A Comparer looks at two media servers for somebody who compares them. It
// only looks, and reads no film. See docs/decisions/0046-try-another-media-server.md.
type Comparer struct{ p planner }

// NewComparer finds out what is in the stack, and how to reach it.
func NewComparer(ctx context.Context, cfg Config) (*Comparer, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return nil, err
	}
	for _, a := range p.apps {
		if a.pack.API != nil {
			p.clients[a.container.Name] = p.newClient(a)
		}
	}
	return &Comparer{p}, nil
}

func (c *Comparer) app(container string) (*client, error) {
	i := slices.IndexFunc(c.p.apps, func(a app) bool { return a.container.Name == container })
	switch {
	case i < 0 || c.p.clients[container] == nil:
		return nil, fmt.Errorf("croft can't find the app in container %s", container)
	case !c.p.apps[i].container.State.Running:
		return nil, errors.New(c.p.apps[i].name + " isn't running")
	}
	return c.p.clients[container], nil
}

// HasKey reports whether Croft can use the app in a container.
func (c *Comparer) HasKey(ctx context.Context, container string) bool {
	client, err := c.app(container)
	return err == nil && client.key(ctx).key != ""
}

// Titles counts the films and series that a media server knows.
func (c *Comparer) Titles(ctx context.Context, container string) (int, error) {
	client, err := c.app(container)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, kind := range []pack.Kind{pack.Film, pack.TV} {
		how := client.app.pack.Follows(kind)
		if how == nil {
			return 0, errors.New("croft can't count what " + client.app.name + " has")
		}
		if failed := client.visit(ctx, client.app.pack.Calls[how.Listing()], nil, how.Each, func(any) { count++ }); failed != nil {
			return 0, errors.New(client.app.name + " didn't list what it has. " + failed.reason)
		}
	}
	return count, nil
}

// People lists who uses a media server.
func (c *Comparer) People(ctx context.Context, container string) ([]Person, error) {
	client, err := c.app(container)
	if err != nil {
		return nil, err
	}
	how := client.app.pack.People
	if how == nil {
		return nil, errors.New("croft can't see who uses " + client.app.name)
	}
	answer, failed := client.ask(ctx, client.app.pack.Calls[how.Call])
	if failed != nil {
		return nil, errors.New(client.app.name + " didn't say who uses it. " + failed.reason)
	}
	items, ok := list(answer, how.Each)
	if !ok {
		return nil, errors.New("croft doesn't understand the answer from " + client.app.name)
	}
	var people []Person
	for _, item := range items {
		if name := shorten(clean(first(item, how.Name))); name != "" {
			people = append(people, Person{name, all(how.Owner, item) == yes})
		}
	}
	return people, nil
}

// Has reports whether an app has the entry that a step would add.
func (c *Comparer) Has(ctx context.Context, step Step) (bool, error) {
	answer, err := c.list(ctx, step.Container, step.Entry.List)
	if err != nil {
		return false, err
	}
	item, err := step.Entry.Find(answer)
	return item != nil, err
}

// Is reports whether the entry of a round is as it has to be afterwards.
func (c *Comparer) Is(ctx context.Context, step Step) (bool, error) {
	answer, err := c.list(ctx, step.Container, step.Round.List)
	if err != nil {
		return false, err
	}
	item, err := step.Round.Entry(answer)
	return err == nil && step.Round.Finished(item), err
}

func (c *Comparer) list(ctx context.Context, container, address string) (any, error) {
	client, err := c.app(container)
	if err != nil {
		return nil, err
	}
	for _, call := range client.app.pack.Calls {
		if call.Get != "" && call.Address() == address {
			answer, failed := client.ask(ctx, call)
			if failed != nil {
				return nil, errors.New(client.app.name + " didn't answer. " + failed.reason)
			}
			return answer, nil
		}
	}
	return nil, fmt.Errorf("%s has no GET %s", client.app.name, address)
}

// PlaysFilm makes sure that one media server plays a film, by reading the start
// of one from each place that it plays from. It leaves the others alone.
func PlaysFilm(ctx context.Context, cfg Config, container string) error {
	cfg.ReadMedia, cfg.ReadOnly = true, container
	report, err := Check(ctx, cfg)
	if err != nil {
		return err
	}
	app, why, played := "the media server", "", false
	for _, r := range report.Results {
		if r.Container != container {
			continue
		}
		app = r.App
		switch {
		case r.Topic != pack.Playback:
		case r.Status == pack.Broken:
			return Refusal(r.Say)
		case r.Status == pack.OK && r.Played:
			played = true
		default:
			why = cmp.Or(why, r.Say)
		}
	}
	if !played {
		return Refusal(cmp.Or(why, "Croft found no film that "+app+" can play."))
	}
	return nil
}
