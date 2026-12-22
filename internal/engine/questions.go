package engine

import (
	"context"
	"fmt"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// A planner turns the apps into questions.
type planner struct {
	cfg   Config
	apps  []app
	table []mounts.Entry
}

// questions lists what to find out. Anything a question depends on comes before it.
func (p planner) questions() []question {
	var list []question
	for _, a := range p.apps {
		list = append(list, question{id: a.id("running"), app: a.name, ask: a.running})
	}
	for _, a := range p.apps {
		if a.provides() {
			list = append(list, question{
				id: a.id("mount"), app: a.name, after: []string{a.id("running")},
				ask: func(ctx context.Context) answer { return p.mountWorks(ctx, a) },
			})
		}
	}
	for _, a := range p.apps {
		c := newClient(a, p.cfg.Keys[a.container.Name])
		for _, k := range a.pack.Checks {
			after := []string{a.id("running")}
			for _, id := range k.After {
				after = append(after, a.id(id))
			}
			if k.Read != "" {
				after = append(after, p.mountsFor(a)...)
			}
			list = append(list, question{
				id: a.id(k.ID), app: a.name, after: after,
				ask: func(ctx context.Context) answer { return p.check(ctx, a, c, k) },
			})
		}
	}
	return list
}

func (a app) id(check string) string { return a.container.Name + "/" + check }

// mountsFor returns the questions about every mount the app uses.
func (p planner) mountsFor(a app) []string {
	var ids []string
	for _, provider := range p.apps {
		if provider.provides() && a.uses(provider) {
			ids = append(ids, provider.id("mount"))
		}
	}
	return ids
}

func (a app) running(context.Context) answer {
	s := a.container.State
	problem := ""
	switch {
	case s.Restarting:
		problem = "keeps restarting"
	case s.Paused:
		problem = "is paused"
	case !s.Running:
		problem = "stopped"
	default:
		return answer{status: pack.OK, say: a.name + " is running."}
	}
	say := fmt.Sprintf("%s %s.", a.name, problem)
	if a.provides() {
		say = fmt.Sprintf("The mount died because %s %s.", a.name, problem)
	}
	evidence := fmt.Sprintf("Container %s %s. Its last exit code was %d.", a.container.Name, problem, s.ExitCode)
	return answer{status: pack.Broken, say: say, evidence: []string{evidence}}
}

func (p planner) mountWorks(ctx context.Context, a app) answer {
	found := a.sharedMounts(p.table)
	if len(found) == 0 {
		return answer{status: pack.Broken, say: a.name + " is running, but it hasn't mounted anything."}
	}
	for _, e := range found {
		state := p.cfg.Probe(ctx, e.Path)
		evidence := []string{fmt.Sprintf("%s is %s.", e.Path, state)}
		switch state {
		case mounts.Live:
		case mounts.Dead:
			return answer{pack.Broken, "The mount died, although " + a.name + " is still running.", evidence}
		case mounts.Stuck:
			return answer{pack.Broken, "The mount isn't responding.", evidence}
		default:
			return answer{pack.Unknown, "Croft can't look inside the mount.", evidence}
		}
	}
	return answer{status: pack.OK, say: "The mount works."}
}
