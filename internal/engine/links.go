package engine

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/pack"
)

// reaches asks whether a can use the apps it is set up to use. There is one
// question for each app that does the job, and one for addresses that lead to
// none of them.
//
// Croft works this out from both apps' settings and Docker's networks. It
// never asks a to test the connection, because some apps punish a failed test.
func (p planner) reaches(a app, l pack.Link) []question {
	id := a.id(l.ReachID())
	after := []string{a.id("running")}
	// An app doesn't answer without its database, so its checks wait for this one.
	if l.Settings == nil && len(a.pack.Checks) > 0 {
		after = append(after, a.id(a.pack.Checks[0].ID))
	}
	peers := p.peers(a, l)
	list := []question{{
		id: id, topic: pack.Connections, app: a.name, container: a.container.Name, after: after,
		ask: func(ctx context.Context) answer { return p.strays(ctx, a, l, peers) },
	}}
	for _, b := range peers {
		first := []string{b.id("running")}
		if len(b.pack.Checks) > 0 {
			first = append(first, b.id(b.pack.Checks[0].ID))
		}
		list = append(list, question{
			id: id + "@" + b.container.Name, topic: pack.Connections, app: a.name, container: a.container.Name, peer: b.container.Name, after: after, first: first,
			askWith: func(ctx context.Context, earlier func(string) Result) answer {
				for _, id := range first {
					if cause := causeOf(earlier(id)); cause != "" {
						return p.blockedPeer(ctx, a, l, b, cause)
					}
				}
				return p.reach(ctx, a, l, b)
			},
		})
	}
	return list
}

// peers returns the apps that a link of a's could lead to.
func (p planner) peers(a app, l pack.Link) []app {
	var found []app
	for _, b := range p.apps {
		if b.pack.Job == l.Job && b.pack.API != nil && b.container.ID != a.container.ID {
			found = append(found, b)
		}
	}
	return found
}

// A connection is one entry in an app's settings that names another app.
type connection struct {
	name, host string
	port       int
	key        string
	// entry is the whole entry, as the app returned it.
	entry any
}

func (c connection) String() string {
	return clean(c.name) + " at " + clean(net.JoinHostPort(c.host, strconv.Itoa(c.port)))
}

// connections reads the entries that a holds for a link.
func (p planner) connections(ctx context.Context, a app, l pack.Link) ([]connection, *answer) {
	if l.Settings != nil {
		if a.database == nil {
			return nil, nil
		}
		return []connection{*a.database}, nil
	}
	k := pack.Check{ID: l.ReachID(), After: []string{"answers"}, Call: l.Call, Each: l.Each, Only: l.Only, Empty: &pack.Empty{Status: pack.Skipped}}
	items, early := p.items(ctx, a, p.clients[a.container.Name], k)
	if early != nil {
		early.moot = early.status == pack.Skipped
		return nil, early
	}
	var found []connection
	for _, item := range items {
		if len(l.Unless) > 0 && all(l.Unless, item) == yes {
			continue
		}
		text := func(at string) string {
			value, ok := lookup(item, at)
			if at == "" || !ok || value == nil {
				return ""
			}
			return fmt.Sprint(value)
		}
		c := connection{name: text(l.Name), host: text(l.Host), key: text(l.Key), entry: item}
		ok := true
		if l.URL != "" {
			c.host, c.port, ok = splitURL(text(l.URL))
		} else {
			c.port, _ = strconv.Atoi(text(l.Port))
		}
		if c.host == "" && (text(l.URL) == "" || l.Elsewhere) {
			// Nobody filled it in, or it leads to no machine, such as a socket or a fixed answer.
			continue
		}
		if !ok || c.port == 0 {
			return nil, confused(a, k)
		}
		found = append(found, c)
	}
	return found, nil
}

// reach checks every entry in a's settings that leads to b.
func (p planner) reach(ctx context.Context, a app, l pack.Link, b app) answer {
	all, early := p.connections(ctx, a, l)
	if early != nil {
		return answer{status: pack.Skipped, moot: true} // The question about strays says why.
	}
	found := answer{status: pack.Skipped, moot: true}
	for _, c := range all {
		r := p.route(a.container, c.host, c.port)
		if !p.leadsTo(r, b) {
			continue
		}
		evidence := []string{fmt.Sprintf("%s has %s. Croft worked this out from their settings.", a.name, c)}
		switch {
		case r.why != "":
			return answer{status: pack.Broken, say: a.name + " can't reach " + b.name + ".", evidence: append(evidence, r.why)}
		case r.port != b.port && !p.listens(ctx, b, r.port):
			found := answer{status: pack.Broken, say: fmt.Sprintf("%s looks for %s on the wrong port.", a.name, b.name)}
			why := fmt.Sprintf("Nothing answers on port %d.", r.port)
			// Visitors use another port of a reverse proxy than Croft, and must never end up at its API.
			if b.pack.Job != pack.ReverseProxy {
				why += fmt.Sprintf(" %s normally uses %d.", b.name, b.port)
				found.fix = p.rightPort(a, l, c, b)
			}
			found.evidence = append(evidence, why)
			return found
		}
		peer := p.clients[b.container.Name]
		if peer.refuses(ctx, net.JoinHostPort(c.host, strconv.Itoa(c.port))) {
			return answer{status: pack.Broken, say: fmt.Sprintf("%s doesn't answer to the name that %s uses.", b.name, a.name), short: fmt.Sprintf("%s doesn't accept the name %s uses", b.name, a.name),
				evidence: append(evidence, fmt.Sprintf("Croft called %s by that name too, and %s refused.", b.name, b.name)),
				fix:      &Fix{Say: strings.ReplaceAll(b.pack.API.Names.Allow, "{name}", clean(c.host))}}
		}
		// The key in b's settings can be out of date, so it proves something only
		// if b has accepted it. Croft never uses a separate key for apps, so it
		// can't tell whether b accepts that one.
		if own := peer.key(ctx); len(b.pack.API.KeyForApps) == 0 && own.own && peer.proved.Load() && !peer.denied.Load() && c.key != "" && !masked(c.key) && c.key != own.key {
			return answer{status: pack.Broken, say: fmt.Sprintf("%s's key for %s is wrong.", a.name, b.name), evidence: evidence,
				fix: &Fix{
					Say:   fmt.Sprintf("Copy the API key from %s's settings into %s's settings for %s.", b.name, a.name, clean(c.name)),
					Steps: p.setting(a, l, c, Setting{Field: "API key", At: l.Key, KeyOf: b.container.Name}),
				}}
		}
		found = answer{status: pack.OK, say: a.name + " can reach " + b.name + ".", evidence: evidence}
	}
	return found
}

// blockedPeer is the answer when b has a fault of its own. It matters to a only if a uses b.
func (p planner) blockedPeer(ctx context.Context, a app, l pack.Link, b app, cause string) answer {
	all, early := p.connections(ctx, a, l)
	if early == nil {
		for _, c := range all {
			if p.leadsTo(p.route(a.container, c.host, c.port), b) {
				return blocked(cause)
			}
		}
	}
	return answer{status: pack.Skipped, moot: true}
}

// aboutAnother reports whether an app's message is about a connection that
// Croft has found no problem with. The name that comes first is the one it is
// about, because the app's own reason can name other apps.
func (p planner) aboutAnother(ctx context.Context, a app, k pack.Check, message string, earlier func(string) Result) bool {
	first, longest, another := len(message), 0, false
	for _, l := range a.pack.Links {
		if !slices.Contains(k.After, l.ReachID()) {
			continue
		}
		all, _ := p.connections(ctx, a, l)
		for _, c := range all {
			name := clean(c.name)
			at := strings.Index(message, name)
			// With "Films" and "Films 4K", the longer name is the one that is meant.
			if name == "" || at < 0 || at > first || at == first && len(name) <= longest {
				continue
			}
			id := a.id(l.ReachID())
			for _, b := range p.peers(a, l) {
				if p.leadsTo(p.route(a.container, c.host, c.port), b) {
					id += "@" + b.container.Name
					break
				}
			}
			first, longest, another = at, len(name), causeOf(earlier(id)) == ""
		}
	}
	return another
}

// strays looks at the entries that lead to none of the apps Croft knows.
func (p planner) strays(ctx context.Context, a app, l pack.Link, peers []app) answer {
	all, early := p.connections(ctx, a, l)
	if early != nil {
		return *early
	}
	unsure := answer{status: pack.Skipped, moot: true}
	for _, c := range all {
		r := p.route(a.container, c.host, c.port)
		known := false
		for _, b := range peers {
			known = known || p.leadsTo(r, b)
		}
		switch {
		case known:
		case r.why != "":
			return answer{status: pack.Broken, say: fmt.Sprintf("%s can't reach %s.", a.name, clean(c.name)),
				evidence: []string{fmt.Sprintf("%s has %s. %s", a.name, c, r.why)}}
		case r.to != nil && r.to.ID == p.home(a.container).ID && !p.listens(ctx, a, r.port):
			fix := p.rightHost(a, l, c, peers)
			if fix == nil {
				fix = &Fix{Say: fmt.Sprintf("In %s's settings for %s, change %s to the name of the container that runs it.", a.name, clean(c.name), clean(c.host))}
			}
			return answer{status: pack.Broken, say: fmt.Sprintf("%s looks for %s inside its own container.", a.name, clean(c.name)), fix: fix,
				evidence: []string{fmt.Sprintf("%s has %s. From inside a container, that address leads back to the same container, and nothing there answers on port %d.", a.name, c, r.port)}}
		case !l.Elsewhere:
			why := "No container in this stack has that address."
			if r.to != nil {
				why = fmt.Sprintf("That address leads to container %s, which Croft doesn't know as a %s.", r.to.Name, strings.ReplaceAll(string(l.Job), "-", " "))
			}
			unsure = answer{status: pack.Unknown, say: fmt.Sprintf("Croft can't tell whether %s can reach %s.", a.name, clean(c.name)),
				evidence: []string{fmt.Sprintf("%s has %s. %s", a.name, c, why)}}
		}
	}
	return unsure
}

// listens reports whether anything accepts a connection on a port of b's.
func (p planner) listens(ctx context.Context, b app, port int) bool {
	address, err := p.clients[b.container.Name].address(ctx)
	if err != nil {
		return true // Croft can't look, so it doesn't claim a fault.
	}
	host, _, _ := net.SplitHostPort(address)
	home := p.home(b.container)
	if !home.HostNetwork && !slices.ContainsFunc(home.Networks, func(n docker.Network) bool { return n.Address == host }) {
		return true // Croft reaches b through a port on this machine, where the port in question means something else.
	}
	return p.cfg.Dial(ctx, net.JoinHostPort(host, strconv.Itoa(port))) == nil
}

// masked reports whether an app hid the key instead of returning it.
func masked(key string) bool { return strings.Trim(key, "*•") == "" }

// splitURL returns the host and port that an address such as "http://films:80/x" names.
func splitURL(address string) (host string, port int, ok bool) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return "", 0, false
	}
	port, err = strconv.Atoi(u.Port())
	if err != nil {
		port = map[string]int{"http": 80, "https": 443}[u.Scheme]
	}
	return u.Hostname(), port, port != 0
}
