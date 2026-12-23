package desk

import (
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// Wants lists what the person types to approve a trial. before
// means that the new server has settings from an earlier one.
func Wants(stack setup.Stack, before bool) []api.Want {
	apps, code := stack.Asks()
	var list []api.Want
	with := stack.App(stack.Trial().With)
	if len(apps) > 0 {
		var names []string
		for _, p := range apps {
			names = append(names, p.Name)
		}
		note := "Make one up for " + strings.Join(names, " and ") + ". Small letters, numbers and _."
		if before && slices.ContainsFunc(apps, func(p pack.Pack) bool { return p.ID == with.ID }) {
			note = "Use the one that " + with.Name + " had last time. Small letters, numbers and _."
		}
		list = append(list,
			api.Want{ID: "login.name", Name: "Name for the new login", Note: note},
			api.Want{ID: "login.password", Name: "Password for the new login", Note: "At least 8 characters.", Secret: true})
	}
	if code != nil {
		list = append(list, api.Want{ID: "code", Name: code.Name, Note: code.Say, Secret: true, Link: code.Link})
	}
	return list
}
