package pages

import (
	"context"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/handoff"
	"github.com/jackellisw/croft/internal/hide"
)

// logLines is how far back Croft looks in a log for lines that help.
const logLines = 200

// TellProblem writes down a problem, after a new check. It reads no film.
func (p Pages) TellProblem(ctx context.Context, id string) (api.Handoff, error) {
	cfg, err := p.Configure()
	if err != nil {
		return api.Handoff{}, err
	}
	report, err := engine.Check(ctx, cfg)
	if err != nil {
		return api.Handoff{}, err
	}
	c, err := handoff.OfProblem(report, id, time.Now())
	if err != nil {
		return api.Handoff{}, err
	}
	return p.tell(ctx, cfg, c)
}

// TellJob writes down a job that failed. That can be because Docker is down, so
// it also works without a check.
func (p Pages) TellJob(ctx context.Context, job api.Job) (api.Handoff, error) {
	if _, err := handoff.OfJob(job, nil, time.Now()); err != nil {
		return api.Handoff{}, err
	}
	var now *engine.Report
	cfg, err := p.Configure()
	if err == nil {
		var report engine.Report
		if report, err = engine.Check(ctx, cfg); err == nil {
			now = &report
		}
	}
	if err != nil {
		log.Print("croft can't check the stack after a job that failed: ", err)
	}
	c, err := handoff.OfJob(job, now, time.Now())
	if err != nil {
		return api.Handoff{}, err
	}
	return p.tell(ctx, cfg, c)
}

// tell adds what takes more questions. What Croft can't get is missing in the
// text, and the text says so.
func (p Pages) tell(ctx context.Context, cfg engine.Config, c handoff.Case) (api.Handoff, error) {
	c.Keys, c.Hide = p.KeysFile, hide.New(slices.Collect(maps.Values(cfg.Keys)), nil)
	note := "Croft couldn't ask your apps which providers and indexers you use. Their names can still be in this text, so read it before you share it."
	if cfg.Docker != nil {
		facts, err := engine.FactsOf(ctx, cfg, c.Containers(), logLines)
		if err != nil {
			log.Print("croft can't look at the apps for a handoff: ", err)
		} else {
			c.Facts, c.Hide, note = &facts, facts.Hide, ""
			if len(facts.Unnamed) > 0 {
				note = fmt.Sprintf("Croft couldn't read which providers and indexers you use from %s. Their names can still be in this text, so read it before you share it.", strings.Join(facts.Unnamed, ", "))
			}
		}
	}
	changes, err := p.Events(ctx)
	if err != nil {
		log.Print("croft can't read the history for a handoff: ", err)
	} else {
		c.Changes = append([]api.Event{}, changes...)
	}
	if err := ctx.Err(); err != nil {
		return api.Handoff{}, err
	}
	return api.Handoff{Text: c.Text(), Note: note}, nil
}
