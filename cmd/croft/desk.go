package main

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/owner"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/pages"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/internal/warm"
)

// newDesk lets a person approve on the page what they can approve in a terminal.
func newDesk(ctx context.Context, keysFile string, warmer *warm.Watcher, visits *owner.Desk) (*desk.Desk, error) {
	password, err := passwordFile()
	if err != nil {
		return nil, err
	}
	return &desk.Desk{
		Make: func(ctx context.Context, ask api.Ask) (desk.Work, error) {
			if ask.Kind == api.KindOwner {
				return planOwner(ctx, keysFile, visits)
			}
			return makeWork(ctx, keysFile, ask)
		},
		List: func(ctx context.Context) ([]api.Update, error) {
			cfg, err := configure(keysFile, false)
			if err != nil {
				return nil, err
			}
			return findUpdates(ctx, cfg)
		},
		Offer:  func(ctx context.Context) (api.Choices, error) { return findChoices(ctx, keysFile) },
		Stacks: findScope, Use: useStack,
		Apply: func(ctx context.Context, _ string, work desk.Work, yes *approval.Approval, reach func(change.Point)) (change.Outcome, error) {
			resume := warmer.Pause()
			defer func() { resume() }()
			out, err := apply(ctx, keysFile, work, yes, func(string) {}, func(p change.Point) {
				if p.Stage == change.Waiting { // That can take hours, and changes nothing.
					resume()
					resume = func() {}
				}
				reach(p)
			})
			if err == nil && startsWarm(work, out) {
				if err := warmer.StartOn(setup.Project); err != nil { // The review said so.
					log.Print("croft couldn't switch warm up on: ", err)
				}
			}
			if err == nil && out.Result == history.Worked {
				rememberAllowance(ctx, work.Plan)
			}
			return out, err
		},
		Keep: func(ctx context.Context, container, key string) error {
			cfg, err := configure(keysFile, false)
			if err != nil {
				return err
			}
			return keepKey(ctx, cfg, keysFile, container, key)
		},
		Password: password, Life: ctx, Now: time.Now,
	}, nil
}

// startsWarm reports whether a stack was just set up whose review said that warm
// up starts on.
func startsWarm(work desk.Work, out change.Outcome) bool {
	return work.Review != nil && work.Review.WarmUp && (out.Result == history.Worked || out.Result == history.Unfinished)
}

// makeWork makes the plan that a person asks for on the page.
func makeWork(ctx context.Context, keysFile string, ask api.Ask) (desk.Work, error) {
	var work desk.Work
	// after makes a plan from a fresh look at the stack.
	after := func(from func(engine.Report) (change.Plan, error)) func(context.Context) (change.Plan, error) {
		return func(ctx context.Context) (change.Plan, error) {
			report, err := look(ctx, keysFile, false)
			if err != nil {
				return change.Plan{}, err
			}
			work.CanRead = slices.ContainsFunc(report.Apps, func(a engine.App) bool { return a.Job == pack.MediaServer })
			plan, err := from(report)
			if err == nil && plan.ID != "" && ask.Reads {
				plan = plan.Reading()
			}
			return plan, err
		}
	}
	switch ask.Kind {
	case api.KindFix:
		work.Again = after(func(report engine.Report) (change.Plan, error) {
			plan, _, _ := choose(report, ask.Of)
			return plan, nil
		})
	case api.KindRestart:
		work.Again = after(func(report engine.Report) (change.Plan, error) { return change.Restart(report, ask.Of) })
	case api.KindPace:
		work.Again = func(ctx context.Context) (change.Plan, error) {
			report, err := look(ctx, keysFile, false)
			if err != nil {
				return change.Plan{}, err
			}
			now, err := speeds(ctx, keysFile)
			if err != nil {
				return change.Plan{}, err
			}
			return change.Speed(report, now, pack.Pace(ask.Of))
		}
	case api.KindConnections:
		work.Again = func(ctx context.Context) (change.Plan, error) {
			now, err := speeds(ctx, keysFile)
			if err != nil {
				return change.Plan{}, err
			}
			plan, err := change.Connections(now, ask.Of, ask.Connections)
			if err != nil && plan.Provider != "" {
				rememberAllowance(ctx, plan) // The apps use all of them already, so the page needn't ask again.
			}
			return plan, err
		}
	case api.KindSearch:
		work.Again = func(ctx context.Context) (change.Plan, error) {
			cfg, err := configure(keysFile, false)
			if err != nil {
				return change.Plan{}, err
			}
			step, err := engine.SearchFor(ctx, cfg, ask.Of)
			if err != nil {
				return change.Plan{}, err
			}
			return change.Search(step), nil
		}
	case api.KindUpdate:
		work.CanRead, work.Typed = true, ask.Typed
		work.Again = func(ctx context.Context) (change.Plan, error) {
			cfg, err := configure(keysFile, false)
			if err != nil {
				return change.Plan{}, err
			}
			cfg.SignIns.Typed = ask.Typed
			u, err := planUpdate(ctx, cfg, ask.Of)
			if err != nil {
				return change.Plan{}, err
			}
			return change.Update(u, ask.Reads), nil
		}
	case api.KindUndo:
		again, err := planUndo(ctx, keysFile)
		if err != nil {
			return desk.Work{}, err
		}
		work.Again = again
	case api.KindSetup:
		if ask.Setup == nil {
			return desk.Work{}, api.Refusal("Choose your apps first.")
		}
		return planNew(ctx, keysFile, *ask.Setup)
	case api.KindRemove:
		return planRemove(ctx, keysFile, ask)
	case api.KindMove:
		return planMove(ctx, keysFile)
	case api.KindMoveBack:
		return planMoveBack(ctx, keysFile)
	case api.KindTry:
		return planTry(ctx, keysFile, ask.Of)
	case api.KindTryMain, api.KindTryBack:
		return planSwitch(ctx, keysFile, ask.Kind == api.KindTryMain)
	case api.KindTryStop:
		return planStop(ctx, keysFile, ask.Wipe)
	case api.KindOpen:
		return planOpen(ctx, keysFile, ask)
	default:
		return desk.Work{}, api.Refusal("Croft doesn't know how to do that.")
	}
	plan, err := work.Again(ctx)
	if err != nil {
		return desk.Work{}, err
	}
	work.Plan, work.Title, work.Why = plan, plan.Title, plan.Say
	if ask.Kind == api.KindFix {
		// For a fix, the title is what is wrong, and Say what to do about it.
		work.Title, work.Why = strings.TrimSpace(plan.Say), plan.Title
	}
	return work, nil
}

// speeds looks at the settings that decide how fast films are.
func speeds(ctx context.Context, keysFile string) (engine.Speeds, error) {
	cfg, err := configure(keysFile, false)
	if err != nil {
		return engine.Speeds{}, err
	}
	return engine.SpeedsOf(ctx, cfg)
}

// rememberAllowance keeps how many connections a usenet plan allows, if the
// person said so for this plan.
func rememberAllowance(ctx context.Context, plan change.Plan) {
	if plan.Provider == "" {
		return
	}
	dir, err := stateDir()
	if err == nil {
		err = history.See(ctx, dir, seenPlans, plan.Provider, pages.Allowance{Host: plan.Provider, Connections: plan.Allowed}, mostPlans)
	}
	if err != nil {
		log.Print("croft couldn't remember what a usenet plan allows: ", err)
	}
}
