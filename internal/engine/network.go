package engine

import (
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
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

// address returns where Croft can reach a's API from this machine.
func (p planner) address(a app) (string, error) {
	port := strconv.Itoa(a.port())
	home := p.home(a.container)
	if home.HostNetwork {
		return net.JoinHostPort("127.0.0.1", port), nil
	}
	for _, n := range home.Networks {
		if n.Address != "" {
			return net.JoinHostPort(n.Address, port), nil
		}
	}
	return "", errors.New("the container has no network address")
}

func (a app) port() int { return a.pack.Run.Ports[a.pack.API.Port] }

// A route is where an address leads, seen from inside one container.
type route struct {
	// to is the container that owns the address. It is nil if Croft can't tell.
	to *docker.Container
	// port is the port inside that container.
	port int
	// apart means the two containers share no network, so the address can't work.
	apart bool
}

// route works out where host and port lead from inside the container from.
// It asks nothing, so it never touches another machine.
func (p planner) route(from docker.Container, host string, port int) route {
	from = p.home(from)
	host = strings.ToLower(strings.Trim(host, "[]"))
	ip := net.ParseIP(host)
	loopback := host == "localhost" || ip != nil && ip.IsLoopback()
	switch {
	case loopback && !from.HostNetwork:
		return route{to: &from, port: port}
	case loopback || host == "host.docker.internal":
		return p.published(port)
	}
	var apart *docker.Container
	for _, c := range p.containers {
		for _, n := range c.Networks {
			named := slices.ContainsFunc(n.Names, func(name string) bool { return strings.EqualFold(name, host) })
			if !named && (ip == nil || n.Address != host) {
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
		return route{to: apart, port: port, apart: true}
	}
	if ip != nil && p.thisMachine(ip) {
		return p.published(port)
	}
	return route{}
}

// published finds the container behind a port on this machine.
func (p planner) published(port int) route {
	for _, c := range p.containers {
		if inside, ok := c.Published[port]; ok {
			return route{to: &c, port: inside}
		}
	}
	for _, a := range p.apps {
		if p.home(a.container).HostNetwork && a.pack.API != nil && a.port() == port {
			return route{to: &a.container, port: port}
		}
	}
	return route{}
}

func (p planner) thisMachine(ip net.IP) bool {
	return slices.ContainsFunc(p.cfg.Addresses, ip.Equal)
}

// leadsTo reports whether r ends at a's API. An app that shares another
// container's network is found by its port.
func (p planner) leadsTo(r route, a app) bool {
	return r.to != nil && a.pack.API != nil && p.home(a.container).ID == r.to.ID && (r.port == a.port() || a.container.ID == r.to.ID)
}
