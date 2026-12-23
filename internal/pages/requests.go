package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Requests lists what somebody asked for, and where each one is.
func (p Pages) Requests(ctx context.Context) (api.Requests, error) {
	cfg, err := p.Configure()
	if err != nil {
		return api.Requests{}, err
	}
	found, err := engine.Requests(ctx, cfg)
	if err != nil {
		return api.Requests{}, err
	}
	return requestsOf(found), nil
}

func requestsOf(found engine.List) api.Requests {
	list := api.Requests{Why: strings.Join(found.Why, " "), Kinds: append([]pack.Kind{}, found.Kinds...), Items: []api.Request{}, Unnamed: []api.Unnamed{}}
	for _, one := range found.Items {
		item := api.Request{Kind: one.Kind, Title: one.Title, Year: one.Year, Health: healthIn(one.State), Line: one.Say, Waiting: one.Waiting, Stops: []api.Mark{}}
		if !one.Added.IsZero() {
			item.Added = one.Added.Format(time.RFC3339)
		}
		for _, point := range one.Stops {
			item.Stops = append(item.Stops, api.Mark{Name: markName(point), Health: healthIn(point.State)})
		}
		list.Items = append(list.Items, item)
	}
	for _, some := range found.Unnamed {
		list.Unnamed = append(list.Unnamed, api.Unnamed{Kind: some.Kind, Count: some.Count, Health: healthIn(some.State), Line: some.Say, App: some.App.Container})
	}
	return list
}

// healthIn says how bad a state is. What is on its way isn't here, so it isn't OK.
func healthIn(state pack.State) api.Health {
	switch state {
	case engine.Arrived:
		return api.OK
	case pack.Stuck, pack.Approval:
		return api.Warning
	case pack.Failed:
		return api.Broken
	default:
		return api.Unknown
	}
}

// The names of the stops, which the list and one journey share.
const (
	requested = "Requested"
	foundIt   = "Found"
	fetched   = "Fetched"
	inLibrary = "In the library"
)

func markName(point engine.Point) string {
	if point.At == engine.Shown {
		return "In " + point.App
	}
	return map[engine.Milestone]string{engine.Asked: requested, engine.Found: foundIt, engine.Fetched: fetched, engine.Saved: inLibrary}[point.At]
}

// Request follows one film, series, album or book. It never reads it.
func (p Pages) Request(ctx context.Context, kind pack.Kind, title string) (api.Journey, error) {
	if kind != "" && !slices.Contains(pack.Kinds, kind) {
		return api.Journey{}, api.Refusal("Croft doesn't know that kind of request.")
	}
	cfg, err := p.Configure()
	if err != nil {
		return api.Journey{}, err
	}
	found, err := engine.Trace(ctx, cfg, kind, title)
	var no engine.Refusal
	if errors.As(err, &no) {
		return api.Journey{}, api.Refusal(`Type one title, such as "A Film" or "A Film (1999)".`)
	}
	if err != nil {
		return api.Journey{}, err
	}
	return journeyOf(found), nil
}

// waiting is what a step says that the item hasn't reached.
const waiting = "Waiting"

func journeyOf(found engine.Journey) api.Journey {
	j := api.Journey{Kind: found.Kind, Title: found.Title, Health: healthOf(found.Status), Say: found.Say, Search: found.Search, Choices: []api.Candidate{}, Stops: []api.Stop{}, Missing: []api.Part{}}
	for _, c := range found.Choices {
		j.Choices = append(j.Choices, api.Candidate(c))
	}
	if found.Status == engine.Stopped {
		j.Health = healthIn(found.State)
		if found.State == "" {
			j.Health = api.Warning
		}
	}
	if found.Cause != nil {
		j.Problem, j.Health = found.Cause.ID, api.Broken
	}
	parts := found.Parts
	if parts != nil {
		j.MissingTotal = parts.Wanted - parts.Here
		for _, p := range parts.Missing {
			j.Missing = append(j.Missing, api.Part{Name: p.Name, Health: healthIn(p.State), Line: p.Say})
		}
	}
	partly := j.MissingTotal > 0
	past := false // The item didn't get to the steps after the one where it stopped.
	for i, step := range found.Steps {
		a := appOf(found.Apps, step.Container)
		file := strings.HasSuffix(step.ID, "-file")
		stop := api.Stop{Name: stopName(a, file), App: a.Container, Pack: a.Pack, Health: healthOf(step.Status), Say: step.Say}
		stuck := step.ID == found.Stuck
		switch {
		case stuck && file && step.Status == engine.Stopped:
			// The file is lost. Nothing is on its way any more.
			stop.Health, j.Health = api.Broken, api.Broken
		case stuck:
			stop.Health = j.Health
		case past && (partly || step.Status != pack.OK):
			// A media server can have the series without what is missing.
			stop.Health, stop.Say = api.Unknown, waiting
		}
		past = past || stuck
		if stuck {
			j.App = a.Container
		}
		// A media server has one stop. Its second step says more about the first.
		if file && a.Job.Shows() && i > 0 && found.Steps[i-1].Container == a.Container {
			j.Stops[len(j.Stops)-1] = stop
			continue
		}
		if !a.Job.Finds() || file {
			j.Stops = append(j.Stops, stop)
			continue
		}
		if stuck && partly && parts.Here > 0 {
			stop.Say = fmt.Sprintf("%d of %d %s", parts.Here, parts.Wanted, parts.Word)
		}
		saved := api.Stop{Name: inLibrary, App: a.Container, Pack: a.Pack, Health: api.Unknown, Say: waiting}
		switch {
		case stuck && found.Download != nil:
			by := a
			if found.Download.Container != "" {
				by = appOf(found.Apps, found.Download.Container)
			}
			fetching := api.Stop{Name: fetched, App: by.Container, Pack: by.Pack, Health: stop.Health, Say: found.Download.Say}
			if stop.Health = api.OK; parts == nil || parts.Here == 0 {
				stop.Say = "Found a download"
			}
			j.Stops = append(j.Stops, stop, fetching, saved)
		case past:
			j.Stops = append(j.Stops, stop, saved)
		case step.Status == pack.OK && !hasFile(found.Steps[i+1:], a.Container):
			saved.Health, saved.Say = api.OK, step.Say
			j.Stops = append(j.Stops, stop, saved)
		default:
			j.Stops = append(j.Stops, stop)
		}
	}
	if j.App == "" && found.Status == pack.OK && len(j.Stops) > 0 {
		j.App = j.Stops[len(j.Stops)-1].App
	}
	return j
}

// hasFile reports whether the next step is about the file that the same app saved.
func hasFile(next []engine.Result, container string) bool {
	return len(next) > 0 && next[0].Container == container
}

func appOf(apps []engine.App, container string) engine.App {
	for _, a := range apps {
		if a.Container == container {
			return a
		}
	}
	return engine.App{Container: container}
}

func stopName(a engine.App, file bool) string {
	switch {
	case a.Job == pack.RequestManager:
		return requested
	case a.Job.Shows():
		return "In " + a.Name
	case file:
		return inLibrary
	default:
		return foundIt
	}
}
