package engine

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/jackellisw/croft/internal/hide"
	"github.com/jackellisw/croft/internal/pack"
)

// A register is a place where an app lists the services that the person has an
// account with, such as indexers and usenet providers.
type register struct {
	call, each string
	// at are the places in an entry that can name the service.
	at []string
}

// usualNames are where most apps keep the name or the address of an entry. A
// place that isn't there does no harm.
var usualNames = []string{"name", "title", "displayname", "host", "hostname", "fields[name=baseUrl].value"}

// registers finds these lists in a pack.
func registers(p pack.Pack) []register {
	var found []register
	add := func(call, each string, at ...string) {
		if call == "" || each == "" || p.Calls[call].Effect != pack.None {
			return
		}
		i := slices.IndexFunc(found, func(r register) bool { return r.call == call && r.each == each })
		if i < 0 {
			i, found = len(found), append(found, register{call: call, each: each, at: usualNames})
		}
		found[i].at = slices.Concat(found[i].at, at)
	}
	if p.Run != nil {
		for _, a := range p.Run.Accounts {
			if a.Ask != pack.Login {
				add(a.List, a.Each)
			}
		}
	}
	if c := p.Connections; c != nil {
		add(c.Call, c.Each, c.Title, c.Host)
	}
	for _, k := range p.Checks {
		// A list of messages has no names in it, only sentences.
		if k.Topic != pack.Accounts || k.Each == "" || strings.Contains(k.Broken, "{message}") {
			continue
		}
		var at []string
		for _, match := range placeholder.FindAllString(k.Broken, -1) {
			at = append(at, match[1:len(match)-1])
		}
		add(k.Call, k.Each, at...)
	}
	return found
}

// ordinaryNames are words that would disappear from every sentence.
var ordinaryNames = []string{"usenet", "torrent", "torrents", "indexer", "provider", "server", "news", "main", "primary", "backup", "debrid"}

// services asks the apps which services the person uses. The ones that Croft
// has an address of come after them, also if nobody here uses them. unnamed
// lists the apps that didn't answer.
func (p planner) services(ctx context.Context) (services []hide.Service, unnamed []string) {
	found, silent := make([][]hide.Service, len(p.apps)), make([]bool, len(p.apps))
	var all sync.WaitGroup
	for i, a := range p.apps {
		lists := registers(a.pack)
		if len(lists) == 0 || a.pack.API == nil {
			continue
		}
		if !a.container.State.Running {
			silent[i] = true
			continue
		}
		all.Go(func() {
			c := p.newClient(a)
			for _, r := range lists {
				doc, failed := c.askSettings(ctx, a.pack.Calls[r.call])
				entries, ok := list(doc, r.each)
				if none := a.pack.Calls[r.call].None; failed != nil || !ok && (none == nil || test(none, doc) != yes) {
					silent[i] = true
					continue
				}
				for _, entry := range entries {
					found[i] = append(found[i], hide.Service{Names: p.namesIn(entry, r.at)})
				}
			}
		})
	}
	all.Wait()
	for i, a := range p.apps {
		if silent[i] {
			unnamed = append(unnamed, a.name)
		}
	}
	services = numbered(slices.Concat(found...))
	for _, ask := range slices.Sorted(maps.Keys(p.cfg.Known)) {
		for _, s := range p.cfg.Known[ask] {
			known := hide.Service{Label: "[service]", Names: append(p.notApps(s.Name), namesOfHost(s.Site)...)}
			address := s.Values["address"] // Only a name for a provider, and a whole address for the others.
			if at, err := url.Parse(address); err == nil && at.Host != "" {
				address = at.Hostname()
			}
			known.Names = append(known.Names, namesOfHost(address)...)
			services = append(services, known)
		}
	}
	return services, unnamed
}

// numbered gives each service a number. Several apps can have the same one, and
// one that has a name of an earlier one is that one.
func numbered(found []hide.Service) []hide.Service {
	var services []hide.Service
	for _, s := range found {
		if len(s.Names) == 0 {
			continue
		}
		i := slices.IndexFunc(services, func(other hide.Service) bool {
			return slices.ContainsFunc(s.Names, func(name string) bool {
				return slices.ContainsFunc(other.Names, func(known string) bool { return strings.EqualFold(name, known) })
			})
		})
		if i < 0 {
			i, services = len(services), append(services, hide.Service{Label: fmt.Sprintf("[service %d]", len(services)+1)})
		}
		services[i].Names = append(services[i].Names, s.Names...)
	}
	return services
}

// namesIn returns what a service can be called by.
func (p planner) namesIn(entry any, at []string) []string {
	var names []string
	for _, place := range at {
		value, ok := lookup(entry, place)
		text, isText := value.(string)
		if !ok || !isText {
			continue
		}
		if to, err := url.Parse(text); err == nil && to.Host != "" {
			names = append(names, namesOfHost(to.Hostname())...)
			continue
		}
		// An app adds the name of the one that it got the entry from.
		for _, a := range p.apps {
			text = strings.TrimSuffix(text, " ("+a.pack.Name+")")
		}
		names = append(names, p.notApps(text)...)
		names = append(names, namesOfHost(text)...)
	}
	return names
}

// notApps leaves out the name of an app, because the reader needs that one.
func (p planner) notApps(name string) []string {
	same := func(other string) bool { return strings.EqualFold(name, other) }
	switch {
	case name == "", slices.ContainsFunc(ordinaryNames, same),
		slices.ContainsFunc(p.cfg.Packs, func(known pack.Pack) bool { return same(known.Name) || same(known.ID) }),
		slices.ContainsFunc(p.apps, func(a app) bool { return same(a.name) || same(a.container.Name) }):
		return nil
	}
	return []string{name}
}

// namesOfHost returns a name on the internet, and the word in it that people
// know. It returns nothing for a machine at home.
func namesOfHost(host string) []string {
	if !hide.Outside(host) {
		return nil
	}
	parts := strings.Split(host, ".")
	longest := ""
	for _, part := range parts[:len(parts)-1] {
		if len(part) > len(longest) {
			longest = part
		}
	}
	if slices.Contains(ordinaryNames, longest) {
		return []string{host}
	}
	return []string{host, longest}
}
