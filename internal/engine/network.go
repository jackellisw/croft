package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/pack"
)

// home returns the container whose network c uses, which is usually c itself.
func (p planner) home(c docker.Container) docker.Container {
	if c.NetworkOf == "" {
		return c
	}
	for _, other := range p.containers {
		if other.ID == c.NetworkOf || other.Name == c.NetworkOf {
			return other
		}
	}
	return c
}

// findPorts works out where each app's API listens, and where it keeps its
// data. People can change both.
func (p planner) findPorts(ctx context.Context) {
	var all sync.WaitGroup
	for i := range p.apps {
		a := &p.apps[i]
		if a.pack.API == nil {
			continue
		}
		all.Go(func() {
			set, inward := p.setPort(ctx, *a)
			a.port, a.inward = cmp.Or(set, a.pack.Run.Ports[a.pack.API.Port]), inward
			a.database = p.namedDatabase(ctx, *a)
		})
	}
	all.Wait()
}

// setPort returns the port in the app's own settings, or 0 if there is none.
// Some apps put an address around the port, as in "127.0.0.1:80" or
// "tcp://:80/path". inward is true if nothing outside the app's network can use
// that address.
func (p planner) setPort(ctx context.Context, a app) (port int, inward bool) {
	for _, source := range a.pack.API.PortIn {
		text := p.fromSettings(ctx, a, source)
		if _, rest, ok := strings.Cut(text, "://"); ok {
			text = rest
			if end := strings.IndexAny(rest, "/?#"); end >= 0 {
				text = rest[:end]
			}
		}
		host, number, err := net.SplitHostPort(text)
		if err != nil {
			host, number = "", text
		}
		if port, err := strconv.Atoi(number); err == nil && port > 0 && port < 65536 {
			ip := net.ParseIP(host)
			return port, host == "localhost" || ip != nil && ip.IsLoopback()
		}
	}
	return 0, false
}

// fromSettings returns one value from the app's own settings, or "".
func (p planner) fromSettings(ctx context.Context, a app, source pack.KeySource) string {
	text, _ := p.look(ctx, a, source)
	return text
}

// look does the same, and also says how reading it went.
func (p planner) look(ctx context.Context, a app, source pack.KeySource) (string, appkey.State) {
	if source.File == "" && source.Flag != "" {
		return flagIn(a.container.Args, source.Flag), appkey.Found
	}
	if source.File == "" {
		return a.container.Env[source.Env], appkey.Found
	}
	root, file, ok := a.settings(source.File)
	if !ok {
		return "", appkey.Missing
	}
	text, state := p.cfg.ReadKey(ctx, root, file, source)
	if state != appkey.Found {
		return "", state
	}
	return text, state
}

// address returns where Croft can reach a's API from this machine.
func (p planner) address(ctx context.Context, a app) (string, error) {
	home, port := p.home(a.container), strconv.Itoa(a.port)
	for _, b := range p.apps {
		same := p.home(b.container).ID == home.ID || home.HostNetwork && p.home(b.container).HostNetwork
		if same && b.port == a.port && b.container.ID != a.container.ID && b.container.State.Running {
			return "", fmt.Errorf("container %s seems to use the same port, so Croft can't tell which one would answer", b.container.Name)
		}
	}
	if home.HostNetwork {
		return net.JoinHostPort("127.0.0.1", port), nil
	}
	if home.NetworkApart {
		return "", errors.New("it uses the network of a container that isn't in this stack")
	}
	if a.inward {
		return "", errors.New("its settings let it answer only calls from its own container")
	}
	var places []string
	far := ""
	for _, n := range home.Networks {
		switch {
		case n.Address == "":
		case slices.Contains([]string{"macvlan", "ipvlan", "overlay"}, n.Driver):
			far = n.Name // This machine normally can't reach a container on one of these.
		default:
			places = append(places, net.JoinHostPort(n.Address, port))
		}
	}
	for _, o := range home.Published {
		if o.Inside == a.port {
			places = append(places, net.JoinHostPort(cmp.Or(o.IP, "127.0.0.1"), strconv.Itoa(o.Outside)))
		}
	}
	switch {
	case len(places) == 0 && far != "":
		return "", fmt.Errorf("this machine can't reach a container on network %s directly", far)
	case len(places) == 0:
		return "", errors.New("the container has no network address")
	case len(places) == 1:
		return places[0], nil
	}
	for _, place := range places {
		if p.cfg.Dial(ctx, place) == nil {
			return place, nil
		}
	}
	return places[0], nil
}

// A route is where an address leads, seen from inside one container.
type route struct {
	// to is the container that owns the address. It is nil if Croft can't tell.
	to *docker.Container
	// port is the port inside that container.
	port int
	// why says why the address can't work, if it can't.
	why string
}

// route works out where host and port lead from inside the container from.
// It asks nothing, so it never touches another machine.
func (p planner) route(from docker.Container, host string, port int) route {
	name := from.Name
	from = p.home(from)
	host = strings.ToLower(strings.Trim(host, "[]"))
	if told, ok := from.ExtraHosts[host]; ok {
		if told == docker.HostGateway {
			return p.published(name, nil, port)
		}
		host = strings.ToLower(strings.Trim(told, "[]"))
	}
	ip := net.ParseIP(host)
	loopback := host == "localhost" || ip != nil && ip.IsLoopback()
	switch {
	case loopback && !from.HostNetwork:
		return route{to: &from, port: port}
	case loopback:
		return p.published(name, net.IPv4(127, 0, 0, 1), port)
	}
	var apart *docker.Container
	for _, c := range p.containers {
		for _, n := range c.Networks {
			named := slices.ContainsFunc(n.Names, func(name string) bool { return strings.EqualFold(name, host) })
			if !named && (ip == nil || n.Address != host && n.Fixed != host) {
				continue
			}
			if slices.ContainsFunc(from.Networks, func(mine docker.Network) bool { return mine.Name == n.Name }) {
				return route{to: &c, port: port}
			}
			apart = &c
		}
	}
	// This machine can reach every container by its address, but not by its name.
	if apart != nil && ip != nil && from.HostNetwork {
		return route{to: apart, port: port}
	}
	if apart != nil && ip == nil {
		return route{to: apart, port: port, why: fmt.Sprintf("Containers %s and %s aren't on the same Docker network.", name, apart.Name)}
	}
	if ip != nil && p.thisMachine(ip) {
		return p.published(name, ip, port)
	}
	return route{}
}

// published finds the container behind a port on this machine. The container
// from uses the address ip, which is nil if Croft doesn't know it.
func (p planner) published(from string, ip net.IP, port int) route {
	var usable, unusable []route
	for _, c := range p.containers {
		for _, o := range c.Published {
			if o.Outside != port {
				continue
			}
			on := net.ParseIP(o.IP)
			if on == nil || on.Equal(ip) {
				usable = append(usable, route{to: &c, port: o.Inside})
			} else if on.IsLoopback() {
				unusable = append(unusable, route{to: &c, port: o.Inside, why: fmt.Sprintf("Container %s offers port %d only at %s, which nothing but this machine can use. Container %s uses another address.", c.Name, port, o.IP, from)})
			}
		}
	}
	for _, found := range [][]route{usable, unusable} {
		// A stopped container keeps its claim to a port, but a running one has it.
		if i := slices.IndexFunc(found, func(r route) bool { return r.to.State.Running }); i >= 0 {
			return found[i]
		}
		if len(found) > 0 {
			return found[0]
		}
	}
	found := route{}
	for _, a := range p.apps {
		if p.home(a.container).HostNetwork && a.port == port && a.pack.API != nil {
			if found.to != nil {
				return route{} // Two apps claim this port.
			}
			found = route{to: &a.container, port: port}
		}
	}
	return found
}

func (p planner) thisMachine(ip net.IP) bool {
	return slices.ContainsFunc(p.cfg.Addresses, ip.Equal)
}

// leadsTo reports whether r ends at a's API. An app that shares another
// container's network is found by its port.
func (p planner) leadsTo(r route, a app) bool {
	return r.to != nil && a.pack.API != nil && p.home(a.container).ID == r.to.ID && (r.port == a.port || a.container.ID == r.to.ID)
}

// usesNetwork reports whether o is in the network of c, and loses it when c goes.
func usesNetwork(o, c docker.Container) bool {
	return o.NetworkOf != "" && (o.NetworkOf == c.ID || o.NetworkOf == c.Name)
}
