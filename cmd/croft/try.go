package main

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// seenFilms is what Croft remembers of the films that a person had it play.
const seenFilms, mostFilms = "try-film", 4

// A filmTest is one of those tests.
type filmTest struct {
	Container string    `json:"container"`
	At        time.Time `json:"at"`
	Problem   string    `json:"problem,omitempty"`
}

// mainServer returns the container of the media server that Croft goes by, if
// somebody tries another one. It asks nobody.
func mainServer(containers []docker.Container) string {
	i := slices.IndexFunc(containers, func(c docker.Container) bool { return c.Compose != nil && c.Compose.Project == setup.Project })
	if i < 0 {
		return ""
	}
	stack, err := readBuilt(setup.Stack{Folder: containers[i].Compose.Dir}.File())
	if err != nil || stack == nil {
		return "" // Whatever changes the stack says what is wrong with this file.
	}
	return stack.Main()
}

// notOurs is why Croft can't set up anything next to somebody's own stack.
const notOurs = "Croft can do this only in a stack that it built."

// A trier compares two media servers, and implements api.Trier.
type trier struct{ keysFile string }

// Try asks both servers, but it reads no film.
func (t trier) Try(ctx context.Context) (api.Try, error) {
	found := api.Try{Choices: []api.TryChoice{}, Managers: []string{}, People: []api.TryPerson{}, Copied: api.Unknown}
	cfg, err := configure(t.keysFile, false)
	if err != nil {
		return found, err
	}
	stack, err := standing(ctx, cfg)
	if err != nil {
		return found, err
	}
	if stack == nil {
		apps, err := engine.Apps(ctx, cfg)
		for _, a := range apps {
			if a.Job == pack.MediaServer && found.Of == nil {
				found.Of = &api.Server{Pack: a.Pack, Name: a.Name, Container: a.Container, Told: api.Unknown}
			}
		}
		found.Why = notOurs
		return found, err
	}
	look, err := engine.NewComparer(ctx, cfg)
	if err != nil {
		return found, err
	}
	for _, p := range stack.Apps {
		if p.Job == pack.RequestManager && found.Requests == "" {
			found.Requests = p.Name
		}
	}
	if stack.Trial() == nil {
		return t.before(ctx, cfg, look, *stack, found)
	}
	return t.during(ctx, look, *stack, found)
}

// before says what somebody can try.
func (t trier) before(ctx context.Context, cfg engine.Config, look *engine.Comparer, stack setup.Stack, found api.Try) (api.Try, error) {
	of, helper, why := stack.CanTry(cfg.Packs)
	if of.ID == "" {
		found.Why = no(why).Error()
		return found, nil
	}
	found.Of, found.Helper = &api.Server{Pack: of.ID, Name: of.Name, Container: stack.Container(of), Told: api.Unknown}, helper.Name
	for _, p := range cfg.Packs {
		if p.Triable() && p.ID != of.ID {
			words := p.Run.Choice.Try
			found.Choices = append(found.Choices, api.TryChoice{Pack: p.ID, Name: p.Name, Line: words.Line, Logins: words.Logins, Paid: words.Paid})
			if len(found.Managers) == 0 {
				if next, err := stack.Try(p.ID, cfg.Packs); err == nil {
					found.Managers = next.Managers()
				}
			}
		}
	}
	if why == nil {
		why = canStart(ctx, look, stack, of)
	}
	found.People, found.PeopleUnknown = t.people(ctx, look, found.Of.Container, "")
	if why != nil {
		found.Why, found.Choices = no(why).Error(), []api.TryChoice{}
		found.NeedsKey = errors.Is(why, errNoKey)
	}
	return found, nil
}

// errNoKey means that Croft can't use the media server that is there.
var errNoKey = errors.New("croft has no key for your media server yet")

// canStart makes sure that Croft can read the history before it sets up anything.
func canStart(ctx context.Context, look *engine.Comparer, stack setup.Stack, of pack.Pack) error {
	if left, err := unfinished(ctx, stack.File()); err != nil || left {
		return cmpErr(err, errors.New("the setup of your stack isn't finished yet. Finish that first"))
	}
	if !look.HasKey(ctx, stack.Container(of)) {
		return errNoKey
	}
	people, err := look.People(ctx, stack.Container(of))
	if err != nil {
		return err
	}
	owners := slices.DeleteFunc(people, func(p engine.Person) bool { return !p.Owner })
	if len(owners) != 1 {
		return errors.New(of.Name + " has no person, or more than one, who manages it. So Croft can't tell whose history to copy")
	}
	return nil
}

func cmpErr(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

// during says how the trial goes. Croft shows only what it just checked, and
// the film that a person had it play.
func (t trier) during(ctx context.Context, look *engine.Comparer, stack setup.Stack, found api.Try) (api.Try, error) {
	trial := stack.Trial()
	found.Main, found.Managers, found.Helper = trial.Main, stack.Managers(), stack.App(trial.Helper).Name
	tests, err := seen[filmTest](ctx, seenFilms)
	if err != nil {
		return found, err
	}
	dir, err := stateDir()
	if err != nil {
		return found, err
	}
	entries, _, err := history.Read(ctx, dir)
	if err != nil {
		return found, err
	}
	found.Unfinished = change.Unfinished(entries, stack.File())
	began := change.Tried(entries) // A film that played in an earlier trial says nothing about this one.
	tests = slices.DeleteFunc(tests, func(test filmTest) bool { return test.At.Before(began) })
	server := func(id string) *api.Server {
		p := stack.App(id)
		s := &api.Server{Pack: id, Name: p.Name, Container: stack.Container(p), Told: api.Unknown}
		for _, port := range stack.Ports() {
			if port.App == p.Name && s.Port == 0 {
				s.Port = port.Port
			}
		}
		if n, err := look.Titles(ctx, s.Container); err == nil {
			s.Titles = &n
		}
		s.Told = told(ctx, look, stack, id)
		for _, test := range slices.Backward(tests) { // The newest comes first, so it stays.
			if test.Container == s.Container {
				s.Tested, s.Problem = &test.At, test.Problem
			}
		}
		return s
	}
	found.Of, found.With = server(trial.Of), server(trial.With)
	found.People, found.PeopleUnknown = t.people(ctx, look, found.Of.Container, found.With.Container)
	if step, err := stack.Copied(); err == nil {
		found.Copied = health(look.Is(ctx, step))
	}
	return found, nil
}

// told reports whether every app that can tell a server about new films does.
func told(ctx context.Context, look *engine.Comparer, stack setup.Stack, server string) api.Health {
	steps, err := stack.Tells(server)
	if err != nil || len(steps) == 0 {
		return api.Unknown
	}
	for _, step := range steps {
		if at := health(look.Has(ctx, step)); at != api.OK {
			return at
		}
	}
	return api.OK
}

func health(ok bool, err error) api.Health {
	switch {
	case err != nil:
		return api.Unknown
	case ok:
		return api.OK
	default:
		return api.Warning
	}
}

// people lists who uses the first server, and whether the other one has
// somebody with that name.
func (t trier) people(ctx context.Context, look *engine.Comparer, of, with string) (list []api.TryPerson, unknown bool) {
	list = []api.TryPerson{}
	people, err := look.People(ctx, of)
	if err != nil {
		return list, true
	}
	var others []engine.Person
	if with != "" {
		others, err = look.People(ctx, with)
	}
	for _, p := range people {
		joined := api.Unknown
		if with != "" && err == nil {
			joined = health(slices.ContainsFunc(others, func(o engine.Person) bool { return strings.EqualFold(o.Name, p.Name) }), nil)
		}
		list = append(list, api.TryPerson{Name: p.Name, Owner: p.Owner, Joined: joined})
	}
	slices.SortStableFunc(list, func(a, b api.TryPerson) int {
		switch {
		case a.Owner == b.Owner:
			return strings.Compare(a.Name, b.Name)
		case a.Owner:
			return -1
		default:
			return 1
		}
	})
	return list, false
}

// TryFilm plays the start of a film, and remembers how that went.
func (t trier) TryFilm(ctx context.Context) error {
	cfg, err := configure(t.keysFile, true)
	if err != nil {
		return err
	}
	stack, err := standing(ctx, cfg)
	if err != nil {
		return err
	}
	if stack == nil || stack.Trial() == nil {
		return api.Refusal("You aren't trying another media server.")
	}
	test := filmTest{Container: stack.Container(stack.App(stack.Trial().With))}
	err = engine.PlaysFilm(ctx, cfg, test.Container)
	var why engine.Refusal
	if errors.As(err, &why) {
		test.Problem = string(why)
	} else if err != nil {
		return err
	}
	test.At = time.Now().UTC()
	dir, err := stateDir()
	if err == nil {
		err = history.See(ctx, dir, seenFilms, test.Container, test, mostFilms)
	}
	return err
}

// planTry plans to set up another media server next to the one that is there,
// or to do what is left of that.
func planTry(ctx context.Context, keysFile, with string) (desk.Work, error) {
	var work desk.Work
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, there, err := builtHere(ctx, keysFile)
		if err != nil {
			return change.Plan{}, err
		}
		stack, err := there.Try(with, cfg.Packs)
		if err != nil {
			return change.Plan{}, no(err)
		}
		if there.Trial() == nil {
			look, err := engine.NewComparer(ctx, cfg)
			if err != nil {
				return change.Plan{}, err
			}
			if err := canStart(ctx, look, *there, there.App(stack.Trial().Of)); err != nil {
				return change.Plan{}, no(err)
			}
		}
		plan, finish, err := planStack(ctx, cfg, &stack)
		if err != nil {
			return change.Plan{}, no(err)
		}
		containers, err := cfg.Docker.Everything(ctx)
		if err != nil {
			return change.Plan{}, err
		}
		now, err := machine(containers, cfg.Packs, stack.Folder)
		if err != nil {
			return change.Plan{}, err
		}
		work.Finish, work.GoOn = finish, "croft setup "+stack.List()
		work.Parts, work.Answers = stack.TryParts(plan.Steps), stack.Answers
		work.Wants = desk.Wants(stack, stack.TriedBefore(now))
		work.Stops, err = stack.Restarts(*there)
		return plan, err
	}
	return planned(ctx, &work)
}

// builtHere returns the stack that Croft built, or says that there is none.
func builtHere(ctx context.Context, keysFile string) (engine.Config, *setup.Stack, error) {
	cfg, err := configure(keysFile, false)
	if err != nil {
		return cfg, nil, err
	}
	there, err := standing(ctx, cfg)
	if err != nil {
		return cfg, nil, no(err)
	}
	if there == nil {
		return cfg, nil, api.Refusal(notOurs)
	}
	return cfg, there, nil
}

// planSwitch plans to make the server that somebody tries their main one, or to
// go back to the first.
func planSwitch(ctx context.Context, keysFile string, main bool) (desk.Work, error) {
	var work desk.Work
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, there, err := builtHere(ctx, keysFile)
		if err != nil {
			return change.Plan{}, err
		}
		if left, err := unfinished(ctx, there.File()); err != nil {
			return change.Plan{}, err
		} else if left && there.Trial() != nil {
			return change.Plan{}, api.Refusal("Croft hasn't copied your history yet. Wait until it has.")
		}
		containers, err := cfg.Docker.Everything(ctx)
		if err != nil {
			return change.Plan{}, err
		}
		now, err := machine(containers, cfg.Packs, there.Folder)
		if err != nil {
			return change.Plan{}, err
		}
		w, err := there.Switch(main, now)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Parts = there.SwitchParts(main, w.Steps)
		return change.Build(change.Plan{Title: w.Title, Say: w.Say, Steps: w.Steps, Back: w.Back, Undo: w.Undo, Done: w.Done, Undone: w.Undone}), nil
	}
	return planned(ctx, &work)
}

// planStop plans to take away the server that somebody tried.
func planStop(ctx context.Context, keysFile string, wipe bool) (desk.Work, error) {
	var work desk.Work
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, there, err := builtHere(ctx, keysFile)
		if err != nil {
			return change.Plan{}, err
		}
		stack, err := there.Stop(cfg.Packs)
		if err != nil {
			return change.Plan{}, no(err)
		}
		var last []engine.Step
		if wipe {
			last = there.Wipe()
		}
		plan, _, err := planStack(ctx, cfg, &stack, last...)
		if err != nil {
			return change.Plan{}, no(err)
		}
		if wipe {
			plan.Say, plan.Undo = "", "Nothing brings back the settings that Croft deletes."
			plan = change.Build(plan)
		}
		work.Parts = there.StopParts(plan.Steps)
		work.GoOn = "croft setup " + stack.List()
		if work.Stops, err = stack.Restarts(*there); err != nil {
			log.Print("croft can't tell what restarts: ", err)
		}
		return plan, err
	}
	return planned(ctx, &work)
}
