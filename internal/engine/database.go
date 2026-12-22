package engine

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/pack"
)

// An app that keeps its data in a database can't answer without it. So Croft
// reads the database's place from the app's settings, and looks at the database
// first. It never reads the login for it.

// namedDatabase returns the database that a's settings name, or nil.
func (p planner) namedDatabase(ctx context.Context, a app) *connection {
	for _, l := range a.pack.Links {
		if l.Settings == nil {
			continue
		}
		for _, source := range l.Settings.Host {
			host := p.fromSettings(ctx, a, source)
			if host == "" {
				continue
			}
			found := &connection{name: host, host: host, port: l.Settings.UsualPort}
			for _, source := range l.Settings.Port {
				if port, err := strconv.Atoi(p.fromSettings(ctx, a, source)); err == nil && port > 0 {
					found.port = port
					break
				}
			}
			return found
		}
	}
	return nil
}

// inDatabase reports whether a keeps its data in a database, even in one that
// Croft can't find. It is unsure when it can't read a's settings. A value that
// holds a login goes no further than this.
func (p planner) inDatabase(ctx context.Context, a app) (yes, unsure bool) {
	for _, l := range a.pack.Links {
		if l.Settings == nil {
			continue
		}
		for _, source := range slices.Concat(l.Settings.Host, l.Settings.Hidden) {
			text, state := p.look(ctx, a, source)
			yes = yes || strings.TrimSpace(text) != ""
			unsure = unsure || state == appkey.Denied || state == appkey.Failed
		}
	}
	return yes, unsure
}

// databaseOf returns the app that runs a's database, if Croft knows it.
func (p planner) databaseOf(a app) (app, bool) {
	if a.database == nil {
		return app{}, false
	}
	to := p.route(a.container, a.database.host, a.database.port)
	for _, b := range p.peers(a, pack.Link{Job: pack.Database}) {
		if p.leadsTo(to, b) {
			return b, true
		}
	}
	return app{}, false
}

// databaseWorks returns the questions that show whether a's database works. A
// database that borrows a's network needs a to run first, so it explains nothing.
func (p planner) databaseWorks(a app) []string {
	b, ok := p.databaseOf(a)
	if !ok || p.home(b.container).ID == a.container.ID {
		return nil
	}
	ids := []string{b.id("running")}
	for _, k := range b.pack.Checks {
		ids = append(ids, b.id(k.ID))
	}
	return ids
}
