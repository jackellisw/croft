package engine

import (
	"cmp"
	"context"
	"slices"
	"time"
)

// mostFilms is how many films Croft lists.
const mostFilms = 500

// A Listed film is one that the film manager knows.
type Listed struct {
	Title string
	Year  int
	// Here means that the film manager has a file for it.
	Here bool
	// Added is zero if the app doesn't say.
	Added time.Time
	id    string
}

// Films lists the films that the film managers know, with the newest first. It
// makes one call to each, and never looks at a film itself. why is a sentence
// for the person if an app couldn't give its films.
func Films(ctx context.Context, cfg Config) (films []Listed, why string, err error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	asked := false
	var keys []string
	for _, a := range p.apps {
		if a.pack.Film == nil || a.pack.Film.Added == "" {
			continue
		}
		asked = true
		if !a.container.State.Running {
			why = cmp.Or(why, a.name+" isn't running.")
			continue
		}
		c := p.newClient(a)
		found, failed := c.films(ctx)
		if failed != nil {
			why = cmp.Or(why, c.noList(failed).say)
			continue
		}
		films, keys = append(films, found...), append(keys, c.key(ctx).key)
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if !asked {
		why = "Croft found no app here that keeps a list of films."
	}
	films = newestFilms(films)
	hide := hider(keys)
	for i, f := range films {
		films[i].Title = shorten(hide(clean(f.Title)))
	}
	return films, why, nil
}

// films asks the app for all of its films. The list can be long, so it keeps
// only what the page shows.
func (c *client) films(ctx context.Context) ([]Listed, *failure) {
	how := c.app.pack.Film
	var list []Listed
	failed := c.visit(ctx, c.app.pack.Calls[how.Call], nil, how.Each, func(entry any) {
		f := film{}.named(entry, *how)
		if len(f.names) == 0 {
			return
		}
		l := Listed{Title: f.names[0], Year: f.year, Here: first(entry, how.File) != "", id: numberIn(entry, *how)}
		if added, err := time.Parse(time.RFC3339, first(entry, how.Added)); err == nil && added.Year() > 1 {
			l.Added = added.UTC()
		}
		list = append(list, l)
	})
	return list, failed
}

// newestFilms sorts the films, and leaves out the ones that are too many. Two
// film managers can both have a film, for example in two qualities.
func newestFilms(all []Listed) []Listed {
	slices.SortStableFunc(all, func(a, b Listed) int { return b.Added.Compare(a.Added) })
	at := map[string]int{}
	var films []Listed
	for _, f := range all {
		if i, twice := at[f.id]; twice && f.id != "" {
			films[i].Here = films[i].Here || f.Here
			continue
		}
		at[f.id] = len(films)
		films = append(films, f)
	}
	return films[:min(len(films), mostFilms)]
}

// noList says why an app didn't give its films.
func (c *client) noList(failed *failure) *answer {
	if unclear, ok := failed.unclear(c); ok {
		return &unclear
	}
	if failed.odd {
		return c.app.confusing(failed.reason)
	}
	return c.app.silent(failed)
}
