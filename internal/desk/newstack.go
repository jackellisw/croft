package desk

import (
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// Offers lists the apps that Croft can start, and the accounts it can put in them.
// signedIn reports whether Docker can get an app's image without a question.
func Offers(packs []pack.Pack, known pack.Known, signedIn func(pack.Pack) bool) (apps []api.Choice, accounts []api.Account) {
	apps = []api.Choice{}
	var own []api.Account
	for _, p := range packs {
		if !p.Starts() {
			continue
		}
		c := api.Choice{ID: p.ID, Name: p.Name, Job: string(p.Job), Source: string(p.Source), Alone: p.Run.Library != nil, Speed: hasSpeed(p), Accounts: []string{}}
		if o := p.Run.Choice; o != nil {
			c.Short, c.Say, c.Usual, c.OnlyFilms = o.Short, o.Say, o.Usual, o.OnlyFilms
		}
		if t := p.Run.Takes; t != nil && t.Format != pack.Code { // A code would be too old by the end of the questions.
			c.Takes = &api.Takes{Name: t.Name, Say: t.Say, File: t.File}
		}
		if a := p.Run.Also; a != nil {
			c.Also, c.Accounts = string(a.Source), append(c.Accounts, string(pack.UsenetProvider))
		}
		for _, a := range p.Run.Accounts {
			if a.Through == "" { // Otherwise the other app brings the question.
				c.Accounts = append(c.Accounts, string(a.Ask))
			}
		}
		for _, q := range setup.Asks(p) {
			if string(q.Ask) == engine.AskSignIn(p) && signedIn(p) {
				continue
			}
			c.Accounts = append(c.Accounts, string(q.Ask))
			a := Account(q)
			a.Needed = !q.Optional
			own = append(own, a)
		}
		apps = append(apps, c)
	}
	for _, q := range setup.Questions {
		a := Account(q)
		a.Many = q.Many
		for _, s := range known[q.Ask] {
			service := api.Service{ID: s.ID, Name: s.Name, Site: s.Site, Values: s.Values, Short: s.Short, OnlyFilms: s.OnlyFilms}
			if k := s.Key; k != nil {
				service.Key = &api.ServiceKey{Name: k.Name, Why: k.Why, Say: k.Say, Same: string(k.Same)}
			}
			a.Known = append(a.Known, service)
		}
		accounts = append(accounts, a)
	}
	return apps, append(accounts, own...)
}

// Quality is the question about how good films should be. It is nil if no app can
// bring that about.
func Quality(packs []pack.Pack) *api.Quality {
	i := slices.IndexFunc(packs, pack.Pack.KeepsQuality)
	if i < 0 {
		return nil
	}
	q := &api.Quality{App: packs[i].ID, Name: packs[i].Name, For: setup.QualityFor(packs)}
	for _, c := range packs[i].Quality.Choices {
		q.Choices = append(q.Choices, api.QualityChoice{ID: c.ID, Name: c.Name, Say: c.Say, Size: c.Size, Usual: c.Usual})
	}
	return q
}

// hasSpeed reports whether a new app starts with the speed of its stack. That is
// one whose files have it, or that Croft tells once it runs.
func hasSpeed(p pack.Pack) bool {
	return slices.ContainsFunc(p.Speed, func(s pack.SpeedSetting) bool {
		return s.Usual != nil || slices.ContainsFunc(p.Run.Files, func(f pack.File) bool { return strings.Contains(f.Text, "{speed."+s.ID+"}") })
	})
}

// Account describes a question for the page.
func Account(q pack.Question) api.Account {
	a := api.Account{ID: string(q.Ask), Name: q.Name, Say: q.Say}
	for _, f := range q.Fields {
		field := api.Field{ID: f.ID, Name: f.Name, Note: f.Note, Secret: f.Secret, Usual: f.Usual, Optional: f.Optional}
		for _, o := range f.Options {
			field.Options = append(field.Options, api.Option(o))
		}
		a.Fields = append(a.Fields, field)
	}
	return a
}

// Review describes a new stack for the person who is about to approve it.
func Review(stack setup.Stack) (*api.Review, error) {
	file, err := stack.Compose()
	if err != nil {
		return nil, err
	}
	sum, err := stack.Summary()
	if err != nil {
		return nil, err
	}
	r := &api.Review{Apps: sum.Apps, Compose: string(file), Links: sum.Links, Accounts: sum.Accounts, Access: sum.Access, Open: sum.Open, Shut: sum.Shut, WarmUp: sum.WarmUp}
	for _, f := range sum.Folders {
		r.Folders = append(r.Folders, api.Place(f))
	}
	for _, p := range sum.Ports {
		r.Ports = append(r.Ports, api.Port(p))
	}
	return r, nil
}
