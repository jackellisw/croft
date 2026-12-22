package overview

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// summarise writes the headline and the note.
func (o *Overview) summarise(r engine.Report) {
	has := func(status pack.Status) bool {
		return slices.ContainsFunc(o.Sources, func(s Source) bool { return s.Status == status })
	}
	switch problems := r.Problems(); {
	case len(problems) > 0:
		o.Status = pack.Broken
		o.Headline = o.worst(r)
		o.Note = o.stillPlays("still play")
		if more := len(problems) - 1; more == 1 {
			o.Note = strings.TrimSpace(o.Note + " There is 1 more problem below.")
		} else if more > 1 {
			o.Note = strings.TrimSpace(fmt.Sprintf("%s There are %d more problems below.", o.Note, more))
		}
	case len(o.Sources) == 0:
		o.Status = pack.Unknown
		o.Headline = []string{"Croft found no apps that it knows."}
	case has(pack.Unknown):
		o.Status = pack.Unknown
		o.Headline = []string{"No problems found, but", o.untested()}
		o.Note = o.stillPlays("play")
	default:
		o.Status = pack.OK
		o.Headline = []string{"Everything Croft checked is working."}
		films, _ := o.split()
		switch played := slices.DeleteFunc(slices.Clone(films), func(s Source) bool { return !s.plays() }); {
		case len(played) < len(films) || len(films) == 0:
			o.Note = "Croft found no media server, so it didn't test playback."
		case len(played) == 1:
			o.Note = "That includes reading part of a real film."
		default:
			o.Note = "That includes reading part of a real film from each source."
		}
	}
}

// worst says what the most serious problem means for the person, then its cause.
func (o *Overview) worst(r engine.Report) []string {
	var worst engine.Result
	var at stage
	var hit []Source
	look := func(sources []Source) {
		for _, s := range sources {
			for _, step := range s.Steps {
				for _, cause := range step.causes {
					// An app that is down matters more than one with a complaint, and
					// a break close to playback more than one far from it.
					if len(hit) == 0 || cause.Down && !worst.Down || cause.Down == worst.Down && step.stage > at {
						worst, at, hit = cause, step.stage, nil
					}
					if cause.ID == worst.ID {
						hit = append(hit, s)
					}
				}
			}
		}
	}
	films, beside := o.split()
	look(films)
	if len(hit) == 0 {
		look(beside)
		return []string{worst.Say} // It stops no films.
	}
	if worst.FullDisk != "" {
		// It is one app's problem in the report, but every app that saves there has it.
		for _, s := range films {
			waits := slices.ContainsFunc(s.Steps, func(step Step) bool { return step.stage == at && slices.Contains(step.waits, worst.ID) })
			if waits && !slices.ContainsFunc(hit, func(h Source) bool { return h.Name == s.Name }) {
				hit = append(hit, s)
			}
		}
	}
	cause := worst.Say
	if !worst.Down {
		return []string{cause} // Croft doesn't know what this stops, so it doesn't say.
	}
	switch at {
	case request:
		return []string{"New requests won't go through.", cause}
	case find:
		return []string{finds(r, worst.Container) + " won't be found.", cause}
	case fetch:
		if !hit[0].kind.mounted || hit[0].plays() {
			if from := hit[0].kind.from; from != "" && len(hit) < len(films) {
				return []string{"New films from " + from + " won't arrive.", cause}
			}
			return []string{"New films won't arrive.", cause}
		}
	case mount:
		cause = "The mount is down."
	}
	what := "films"
	if len(hit) < len(films) || len(hit) == 1 {
		what = hit[0].kind.films
	}
	if at == play && onlyOne(r, worst) {
		what += " won't play in " + worst.App
	} else {
		what += " won't play"
	}
	return []string{capital(what) + ".", cause}
}

// onlyOne reports whether a problem is with one media server, while another isn't down.
func onlyOne(r engine.Report, worst engine.Result) bool {
	mine, others := false, false
	for _, a := range r.Apps {
		if a.Job != pack.MediaServer {
			continue
		}
		mine = mine || a.Container == worst.Container
		others = others || !slices.ContainsFunc(r.Results, func(res engine.Result) bool {
			return res.Container == a.Container && res.Status == pack.Broken && res.Down
		})
	}
	return mine && others
}

// split separates the ways that films arrive from what is beside them.
func (o *Overview) split() (films, beside []Source) {
	for _, s := range o.Sources {
		if s.kind.beside == "" {
			films = append(films, s)
		} else {
			beside = append(beside, s)
		}
	}
	return films, beside
}

// finds names what an app looks for. For a database, that is what the apps that
// use it look for.
func finds(r engine.Report, container string) string {
	films, episodes := false, false
	for _, a := range r.Apps {
		if a.Container == container || a.DataIn == container {
			films = films || a.Job == pack.FilmManager
			episodes = episodes || a.Job == pack.SeriesManager
		}
	}
	switch {
	case films && !episodes:
		return "New films"
	case episodes && !films:
		return "New episodes"
	}
	return "New films and episodes"
}

// untested finishes the sentence "No problems found, but".
func (o *Overview) untested() string {
	var adjectives []string
	for _, s := range o.Sources {
		for _, step := range s.Steps {
			if step.Status != pack.Unknown {
				continue
			}
			if step.stage != play || len(step.players) > 0 {
				return "Croft couldn't check everything."
			}
			adjectives = append(adjectives, s.kind.adjective)
		}
	}
	if films, _ := o.split(); len(adjectives) == len(films) {
		return "playback isn't tested."
	}
	return strings.Join(adjectives, " and ") + " playback isn't tested."
}

// stillPlays names the sources that Croft has just read a film from. If only
// some media servers did, it names those too.
func (o *Overview) stillPlays(verb string) string {
	var ends []string
	films := map[string][]string{} // by the end of the sentence
	for _, s := range o.Sources {
		end := " " + verb + "."
		if last := s.Steps[len(s.Steps)-1]; !s.plays() {
			if len(last.players) == 0 {
				continue
			}
			end = " " + verb + " in " + strings.Join(last.players, " and ") + "."
		}
		if films[end] == nil {
			ends = append(ends, end)
		}
		if !slices.Contains(films[end], s.kind.films) {
			films[end] = append(films[end], s.kind.films)
		}
	}
	var say []string
	for _, end := range ends {
		say = append(say, capital(strings.Join(films[end], " and "))+end)
	}
	return strings.Join(say, " ")
}

// plays reports whether Croft has just read a film from the source.
func (s Source) plays() bool {
	last := s.Steps[len(s.Steps)-1]
	return last.stage == play && last.Status == pack.OK
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
