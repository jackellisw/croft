package pages

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Films lists the films that the film manager knows.
func (p Pages) Films(ctx context.Context) (api.Films, error) {
	cfg, err := p.Configure()
	if err != nil {
		return api.Films{}, err
	}
	found, why, err := engine.Films(ctx, cfg)
	if err != nil {
		return api.Films{}, err
	}
	list := api.Films{Why: why, Films: []api.Film{}}
	for _, f := range found {
		film := api.Film{Title: f.Title, Year: f.Year, Health: api.Unknown, Line: "Not in your library yet"}
		if f.Here {
			film.Health, film.Line = api.OK, "In your library"
		}
		if !f.Added.IsZero() {
			film.Added = f.Added.Format(time.RFC3339)
		}
		list.Films = append(list.Films, film)
	}
	return list, nil
}

// Film follows one film. It never reads it.
func (p Pages) Film(ctx context.Context, title string) (api.Journey, error) {
	cfg, err := p.Configure()
	if err != nil {
		return api.Journey{}, err
	}
	found, err := engine.Trace(ctx, cfg, title)
	var no engine.Refusal
	if errors.As(err, &no) {
		return api.Journey{}, api.Refusal(`Type the title of one film, such as "A Film" or "A Film (1999)".`)
	}
	if err != nil {
		return api.Journey{}, err
	}
	return journeyOf(found), nil
}

// waiting is what a step says that the film hasn't reached.
const waiting = "Waiting"

func journeyOf(found engine.Journey) api.Journey {
	j := api.Journey{Film: found.Film, Health: healthOf(found.Status), Say: found.Say, Choices: append([]string{}, found.Choices...), Stops: []api.Stop{}}
	if found.Status == engine.Stopped {
		j.Health = api.Warning
	}
	if found.Cause != nil {
		j.Problem, j.Health = found.Cause.ID, api.Broken
	}
	past := false // The film didn't get to the steps after the one where it stopped.
	for i, step := range found.Steps {
		a := appOf(found.Apps, step.Container)
		file := strings.HasSuffix(step.ID, "/film-file")
		stop := api.Stop{Name: stopName(a, file), App: a.Container, Pack: a.Pack, Health: healthOf(step.Status), Say: step.Say}
		switch stuck := step.ID == found.Stuck; {
		case stuck && file && step.Status == engine.Stopped:
			// The file is lost. Nothing is on its way any more.
			stop.Health, j.Health = api.Broken, api.Broken
		case stuck:
			stop.Health = j.Health
		case past && step.Status != pack.OK:
			stop.Health, stop.Say = api.Unknown, waiting
		}
		past = past || step.ID == found.Stuck
		// A media server has one stop. Its second step says more about the first.
		if file && a.Job == pack.MediaServer && i > 0 && found.Steps[i-1].Container == a.Container {
			j.Stops[len(j.Stops)-1] = stop
			continue
		}
		j.Stops = append(j.Stops, stop)
		if step.ID == found.Stuck && a.Job == pack.FilmManager && !file {
			j.Stops = append(j.Stops, api.Stop{Name: stopName(a, true), App: a.Container, Pack: a.Pack, Health: api.Unknown, Say: waiting})
		}
	}
	return j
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
		return "Requested"
	case a.Job == pack.MediaServer:
		return "In " + a.Name
	case file:
		return "In the library"
	default:
		return "Found"
	}
}
