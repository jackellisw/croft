package desk

import (
	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// Offers lists the apps that Croft can start, and the accounts it can put in them.
func Offers(packs []pack.Pack) (apps []api.Choice, accounts []api.Account) {
	apps = []api.Choice{}
	for _, p := range packs {
		if !p.Starts() {
			continue
		}
		c := api.Choice{ID: p.ID, Name: p.Name, Job: string(p.Job), Source: string(p.Source), Accounts: []string{}}
		if o := p.Run.Choice; o != nil {
			c.Short, c.Say, c.Usual = o.Short, o.Say, o.Usual
		}
		if t := p.Run.Takes; t != nil {
			c.Takes = &api.Takes{Name: t.Name, Say: t.Say, File: t.File}
		}
		for _, a := range p.Run.Accounts {
			c.Accounts = append(c.Accounts, string(a.Ask))
		}
		apps = append(apps, c)
	}
	for _, q := range setup.Questions {
		a := api.Account{ID: string(q.Ask), Name: q.Name, Say: q.Say}
		for _, f := range q.Fields {
			a.Fields = append(a.Fields, api.Field(f))
		}
		accounts = append(accounts, a)
	}
	return apps, accounts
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
	r := &api.Review{Apps: sum.Apps, Compose: string(file), Links: sum.Links, Accounts: sum.Accounts, Access: sum.Access, Open: sum.Open}
	for _, f := range sum.Folders {
		r.Folders = append(r.Folders, api.Place(f))
	}
	for _, p := range sum.Ports {
		r.Ports = append(r.Ports, api.Port(p))
	}
	return r, nil
}
