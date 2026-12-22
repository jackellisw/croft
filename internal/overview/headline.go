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
		o.Headline = o.worst()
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
		switch played := slices.DeleteFunc(slices.Clone(o.Sources), func(s Source) bool { return !s.plays() }); {
		case len(played) < len(o.Sources):
			o.Note = "Croft found no media server, so it didn't test playback."
		case len(played) == 1:
			o.Note = "That includes reading part of a real film."
		default:
			o.Note = "That includes reading part of a real film from each source."
		}
	}
}

// worst says what the most serious problem means for the person, then its cause.
func (o *Overview) worst() []string {
	var at Step
	var hit []Source
	for _, s := range o.Sources {
		for _, step := range s.Steps {
			if step.Status != pack.Broken {
				continue
			}
			if len(hit) == 0 || step.stage > at.stage {
				at, hit = step, nil
			}
			if step.stage == at.stage && step.causes[0].ID == at.causes[0].ID {
				hit = append(hit, s)
			}
		}
	}
	cause := at.causes[0].Say
	switch at.stage {
	case request:
		return []string{"New requests won't go through.", cause}
	case find:
		return []string{"New films won't be found.", cause}
	case fetch:
		if !hit[0].kind.mounted || hit[0].plays() {
			return []string{"New films won't arrive.", cause}
		}
	case mount:
		cause = "The mount is down."
	}
	films := "films"
	if len(hit) < len(o.Sources) || len(hit) == 1 {
		films = hit[0].kind.films
	}
	return []string{capital(films) + " won't play.", cause}
}

// untested finishes the sentence "No problems found, but".
func (o *Overview) untested() string {
	var adjectives []string
	for _, s := range o.Sources {
		for _, step := range s.Steps {
			if step.Status != pack.Unknown {
				continue
			}
			if step.stage != play {
				return "Croft couldn't check everything."
			}
			adjectives = append(adjectives, s.kind.adjective)
		}
	}
	if len(adjectives) == len(o.Sources) {
		return "playback isn't tested."
	}
	return strings.Join(adjectives, " and ") + " playback isn't tested."
}

// stillPlays names the sources that Croft has just read a film from.
func (o *Overview) stillPlays(verb string) string {
	var films []string
	for _, s := range o.Sources {
		if s.plays() {
			films = append(films, s.kind.films)
		}
	}
	if len(films) == 0 {
		return ""
	}
	return capital(strings.Join(films, " and ")) + " " + verb + "."
}

// plays reports whether Croft has just read a film from the source.
func (s Source) plays() bool {
	last := s.Steps[len(s.Steps)-1]
	return last.stage == play && last.Status == pack.OK
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }
