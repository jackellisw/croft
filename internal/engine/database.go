package engine

import (
	"cmp"
	"context"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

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
			host, port := hostIn(p.fromSettings(ctx, a, source))
			if host == "" {
				continue
			}
			found := &connection{name: host, host: host, port: cmp.Or(port, l.Settings.UsualPort)}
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

// hostIn takes the host out of a setting such as "db", "db:5432" or
// "sql://name:password@db:5432/app", and the port if it has one. People
// see the host, so when any part of a login could be in its place, there is none.
func hostIn(text string) (host string, port int) {
	text = strings.TrimSpace(text)
	if strings.Contains(text, "://") {
		at, err := url.Parse(text)
		// A "/" or "#" that nobody escaped in a password ends the host too soon.
		// The "@" after it is then in the wrong place.
		if err != nil || strings.Count(text, "@") > 1 || strings.Contains(text, "@") != (at.User != nil) {
			return "", 0
		}
		host, port = at.Hostname(), portIn(at.Port())
	} else if name, after, err := net.SplitHostPort(text); err == nil {
		if host, port = name, portIn(after); port == 0 {
			return "", 0
		}
	} else {
		host = text
	}
	if strings.ContainsFunc(host, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(".-_:", r)
	}) {
		return "", 0
	}
	return host, port
}

// portIn reads a port. It returns 0 for any other text.
func portIn(text string) int {
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || n > 65535 {
		return 0
	}
	return n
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
