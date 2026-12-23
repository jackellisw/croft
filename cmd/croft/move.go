package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// A mover finds a container that holds several apps, and implements api.Mover.
// See docs/decisions/0042-move-to-separate-apps.md.
type mover struct{ keysFile string }

// Several looks for the container without calling an app.
func (m mover) Several(ctx context.Context) (api.Several, error) {
	cfg, err := configure(m.keysFile, false)
	if err != nil {
		return api.Several{}, err
	}
	back, err := movedHere(ctx, cfg)
	if err != nil {
		return api.Several{}, err
	}
	if back != nil {
		if !back.there {
			return api.Several{}, nil
		}
		return api.Several{Container: back.plan.Moves, Apps: len(back.apps), Moved: true}, nil
	}
	found, err := engine.FindSeveral(ctx, cfg)
	return api.Several{Container: found.Container.Name, Apps: len(found.Held), Unsure: found.Container.Name == "" && len(found.Unseen) > 0}, err
}

// Move also asks the apps what they use.
func (m mover) Move(ctx context.Context) (api.Move, error) {
	none := api.Move{Apps: []api.MoveApp{}, Stay: []api.MoveApp{}, Unseen: []string{}}
	cfg, err := configure(m.keysFile, false)
	if err != nil {
		return none, err
	}
	back, err := movedHere(ctx, cfg)
	if err != nil {
		return none, err
	}
	if back != nil {
		none.Container, none.Moved, none.Gone, none.Folder = back.plan.Moves, true, !back.there, back.stack.Folder
		none.Room = room(back.stack.Folder)
		for i, p := range back.apps {
			none.Apps = append(none.Apps, api.MoveApp{Pack: p.ID, Name: p.Name, What: p.What, Container: back.containers[i]})
		}
		return none, nil
	}
	moving, err := engine.FindMoving(ctx, cfg, os.Getuid())
	if err != nil {
		return none, err
	}
	found := none
	found.Container, found.Why, found.Command = moving.Container.Name, moving.No, moving.Command
	found.Unseen = append(found.Unseen, moving.Unseen...)
	for _, s := range moving.Stay {
		found.Stay = append(found.Stay, api.MoveApp{Pack: s.Pack.ID, Name: s.Pack.Name, What: s.Pack.What, Why: s.Why})
	}
	for _, a := range moving.Apps {
		found.Apps = append(found.Apps, api.MoveApp{Pack: a.Pack.ID, Name: a.Pack.Name, What: a.Pack.What})
	}
	if moving.Container.Name == "" || found.Why != "" {
		return found, nil
	}
	stack, err := newHome(ctx, cfg, moving)
	if err != nil {
		found.Why = no(err).Error()
		return found, nil //nolint:nilerr // The page shows it as the reason.
	}
	found.Folder, found.Room = stack.Folder, room(stack.Folder)
	return found, nil
}

// newHome makes the stack that the apps move to, and makes sure that it can be built.
func newHome(ctx context.Context, cfg engine.Config, m engine.Moving) (setup.Stack, error) {
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return setup.Stack{}, err
	}
	stack, err := setup.From(m, folderFor(containers), timezone(), cfg.Packs)
	if err != nil {
		return setup.Stack{}, err
	}
	if err := keepsApart(containers, stack.Folder); err != nil {
		return setup.Stack{}, err
	}
	return stack, canBuild(ctx, cfg, stack, nil)
}

// folderFor returns the first usual folder with nothing in it. An earlier try
// leaves its copies, and Croft writes over none of them.
func folderFor(containers []docker.Container) string {
	const most = 20
	usual := []string{"/srv/croft"}
	if home, err := os.UserHomeDir(); err == nil {
		usual = append(usual, filepath.Join(home, "croft"))
	}
	for _, first := range usual {
		for i := range most {
			folder := first
			if i > 0 {
				folder = fmt.Sprintf("%s-%d", first, i+1)
			}
			if keepsApart(containers, folder) != nil || canMake(folder) != nil {
				continue
			}
			inside, err := os.ReadDir(folder)
			if os.IsNotExist(err) || err == nil && len(inside) == 0 {
				return folder
			}
		}
	}
	return usual[0]
}

// planMove plans to move the apps to containers of their own.
func planMove(ctx context.Context, keysFile string) (desk.Work, error) {
	var work desk.Work
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, err := configure(keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		m, err := engine.FindMoving(ctx, cfg, os.Getuid())
		switch {
		case err != nil:
			return change.Plan{}, no(err)
		case m.Container.Name == "":
			return change.Plan{}, api.Refusal("Croft found no container that holds several apps.")
		case m.No != "":
			return change.Plan{}, api.Refusal(m.No)
		}
		stack, err := newHome(ctx, cfg, m)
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
		now.SignIns = cfg.SignIns
		now.Has = func(image string) bool {
			_, err := cfg.Docker.ImageID(ctx, image)
			return err == nil
		}
		w, parts, err := stack.Move(m, now)
		if err != nil {
			return change.Plan{}, no(err)
		}
		work.Parts = parts
		var ports []string
		for _, p := range w.Ports {
			ports = append(ports, fmt.Sprintf("%-16s http://localhost:%d", p.App, p.Port))
		}
		return change.MoveOver(change.Plan{
			Title: w.Title, Say: w.Say, Steps: w.Steps, Back: w.Back, Undo: w.Undo, Done: w.Done, Undone: w.Undone, Costs: w.Costs, Ports: ports,
		}, m.Container.Name), nil
	}
	return planned(ctx, &work)
}

// planMoveBack plans to start the old container again.
func planMoveBack(ctx context.Context, keysFile string) (desk.Work, error) {
	work := desk.Work{Parts: []string{"Stop the separate apps", "Start the old one"}}
	work.Again = func(ctx context.Context) (change.Plan, error) {
		cfg, err := configure(keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		back, err := movedHere(ctx, cfg)
		if err != nil {
			return change.Plan{}, no(err)
		}
		if back == nil {
			return change.Plan{}, api.Refusal("There is no old container to go back to.")
		}
		plan, err := change.GoBack(back.id, back.plan, back.stack.Down(back.stack.Text()), back.stack.Up())
		if err != nil {
			return change.Plan{}, err
		}
		return plan, canTakeBack(ctx, cfg, plan)
	}
	return planned(ctx, &work)
}

// planned makes the plan for the first time, and takes its words.
func planned(ctx context.Context, work *desk.Work) (desk.Work, error) {
	plan, err := work.Again(ctx)
	work.Plan, work.Title, work.Why = plan, plan.Title, plan.Say
	return *work, err
}

// A wayBack is a move that a person can still go back from.
type wayBack struct {
	id    int64
	plan  change.Plan
	stack setup.Stack
	apps  []pack.Pack
	// containers go with apps.
	containers []string
	// there is false if the old container was deleted.
	there bool
}

// movedHere finds out whether the stack on this machine came from a move. It is
// nil if it didn't.
func movedHere(ctx context.Context, cfg engine.Config) (*wayBack, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	entries, _, err := history.Read(ctx, dir)
	if err != nil {
		return nil, err
	}
	id, plan, ok := change.Moved(entries)
	if !ok {
		return nil, nil
	}
	stack, err := standing(ctx, cfg)
	if err != nil || stack == nil {
		return nil, err
	}
	from, apps := stack.Moved()
	if from != plan.Moves {
		return nil, nil // Somebody built another stack since then.
	}
	containers, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return nil, err
	}
	back := &wayBack{id: id, plan: plan, stack: *stack, apps: apps, there: oldIsThere(containers, plan) == nil}
	for _, p := range apps {
		back.containers = append(back.containers, stack.Container(p))
	}
	return back, nil
}

// oldIsThere makes sure that a plan can start the old container of a move.
func oldIsThere(containers []docker.Container, plan change.Plan) error {
	steps := slices.Clone(plan.Steps)
	for _, back := range plan.Back {
		steps = append(steps, back.Step)
	}
	for _, step := range steps {
		if step.Do == engine.StartOld && !slices.ContainsFunc(containers, func(c docker.Container) bool { return c.ID == step.ID }) {
			return engine.Refusal("The old container, " + step.Container + ", isn't there any more")
		}
	}
	return nil
}

// finishMove looks for a plan that an earlier Croft was cut off in, and that is
// only good as a whole. It returns what puts things back, or nil. Nothing else can change the stack
// from then on until that is done.
func finishMove(ctx context.Context, keysFile string) (func(), error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	entries, changing, err := history.Read(ctx, dir)
	if err != nil || changing || len(entries) == 0 || entries[0].Result != history.Running {
		return nil, err
	}
	var plan change.Plan
	if err := json.Unmarshal(entries[0].Plan, &plan); err != nil || !plan.GoesBack() {
		return nil, err
	}
	record, err := openHistory(ctx)
	if err != nil {
		return nil, err
	}
	c, err := newChanger(ctx, keysFile, plan, record)
	if err != nil {
		_ = record.Close()
		return nil, err
	}
	return func() {
		defer func() { _ = record.Close() }()
		// A second person who stops Croft now would leave it halfway again.
		out, _, err := c.FinishMove(context.WithoutCancel(ctx))
		if err != nil {
			log.Print("croft couldn't finish what an earlier one began: ", err)
			return
		}
		log.Print("croft finished what an earlier one began: ", out.Say)
	}, nil
}
