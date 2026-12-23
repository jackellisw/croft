// Package handoff writes down everything that an AI agent needs to find and
// solve a problem, for a person who gives it to their own agent. It only writes.
//
// What comes from the stack stands in blocks that it can't get out of, and goes
// through internal/hide. See docs/decisions/0050-hand-a-problem-to-an-agent.md.
package handoff

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/hide"
	"github.com/jackellisw/croft/internal/overview"
)

// A Case is what went wrong, with what Croft knows about it. OfProblem or OfJob
// makes one. Whoever has it adds what it takes more questions to find out.
type Case struct {
	// problem or job is what it is about.
	problem *overview.Problem
	job     *api.Job
	// report is nil if Croft couldn't check the stack.
	report  *engine.Report
	picture overview.Picture
	checked time.Time
	apps    []string

	// Facts are about the Containers. It is nil if Croft couldn't get them.
	Facts *engine.Facts
	// Changes are what Croft changed, with the newest first. It is nil if Croft
	// couldn't read that.
	Changes []api.Event
	// Hide takes the secrets out. Without it, only what looks like one goes.
	Hide *hide.Hider
	// Keys is the file with keys that this Croft was started with, if any.
	Keys string
}

const gone api.Refusal = "This problem is gone, or it is another one now. Check again."

// OfProblem makes a case of the problem with this ID in a report.
func OfProblem(r engine.Report, id string, checked time.Time) (Case, error) {
	c := Case{report: &r, checked: checked, picture: overview.Paint(r, "", checked)}
	find := func(id string) bool {
		i := slices.IndexFunc(c.picture.Problems, func(p overview.Problem) bool { return p.ID == id })
		if i >= 0 {
			c.problem = &c.picture.Problems[i]
		}
		return i >= 0
	}
	if res, _ := c.result(id); !find(id) && !find(res.BlockedBy) {
		return Case{}, gone
	}
	c.apps = c.around(c.problem.Apps)
	return c, nil
}

// OfJob makes a case of a job that failed. r is how the stack is now, or nil if
// Croft can't check it.
func OfJob(job api.Job, r *engine.Report, checked time.Time) (Case, error) {
	switch {
	case job.Running:
		return Case{}, api.Refusal("Croft is still busy with this. Wait until it's done.")
	case job.Worked:
		return Case{}, api.Refusal("This worked, so there is nothing to solve.")
	}
	c := Case{job: &job, report: r, checked: checked}
	if r == nil {
		return c, nil
	}
	c.picture = overview.Paint(*r, "", checked)
	about, _, _ := strings.Cut(job.Of, "/")
	said := []string{job.Say}
	for _, s := range job.Steps {
		if s.State == api.Failed {
			said = append(said, s.Say, s.Command)
		}
	}
	words := strings.FieldsFunc(strings.ToLower(strings.Join(said, " ")), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_.-", r)
	})
	for i, w := range words {
		words[i] = strings.TrimRight(w, ".-")
	}
	var named []string
	for _, a := range r.Apps {
		if a.Container == about {
			named = slices.Insert(named, 0, a.Container)
		} else if slices.Contains(words, strings.ToLower(a.Container)) || slices.Contains(words, strings.ToLower(a.Name)) {
			named = append(named, a.Container)
		}
	}
	if len(named) == 0 { // Then it can be any app that has a problem now.
		for _, p := range c.picture.Problems {
			if p.Health == overview.Broken {
				named = append(named, p.Apps[:min(1, len(p.Apps))]...)
			}
		}
	}
	c.apps = c.around(named)
	return c, nil
}

// Containers lists the apps that it is about. The first one is the cause, as far
// as Croft knows.
func (c Case) Containers() []string { return c.apps }

// around adds the containers that the first app can't do without.
func (c Case) around(names []string) []string {
	var all []string
	put := func(name string) {
		if name != "" && !slices.Contains(all, name) {
			all = append(all, name)
		}
	}
	for _, name := range names {
		put(name)
	}
	for _, a := range c.report.Apps {
		if len(names) > 0 && a.Container == names[0] {
			put(a.NetworkOf)
			put(a.DataIn)
		}
	}
	return all
}

func (c Case) result(id string) (engine.Result, bool) {
	if c.report == nil {
		return engine.Result{}, false
	}
	i := slices.IndexFunc(c.report.Results, func(res engine.Result) bool { return res.ID == id })
	if i < 0 {
		return engine.Result{}, false
	}
	return c.report.Results[i], true
}

// app returns what the report and the picture have about a container.
func (c Case) app(container string) (engine.App, overview.App) {
	if c.report != nil {
		for i, a := range c.report.Apps {
			if a.Container == container {
				return a, c.picture.Apps[i]
			}
		}
	}
	return engine.App{Container: container, Name: container}, overview.App{Name: container}
}

// Text is what the person gives to their agent. The same case gives the same text.
func (c Case) Text() string {
	var text string
	done := &memory{hide: c.Hide, texts: map[string]string{}, read: map[string][]string{}}
	for i, s := range sizes {
		text = c.write(&sheet{size: s, memory: done}, i > 0)
		if len([]rune(text)) <= Most {
			break
		}
	}
	return text
}
