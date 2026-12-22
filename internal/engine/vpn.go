package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"syscall"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/pack"
)

// An app can use another container's network. That is how people send one app's
// traffic through a VPN. Such an app loses its network when the other container
// stops, and doesn't get it back when that container starts again.

// sharesNetwork asks whether a still has the network that it borrows.
func (p planner) sharesNetwork(a app) []question {
	if !p.borrows(a) {
		return nil
	}
	after := []string{a.id("running")}
	home := p.home(a.container)
	if owner, ok := p.appIn(home); ok && home.ID != a.container.ID {
		after = append(after, owner.id("running"))
	}
	return []question{{
		id: a.id("network"), topic: pack.Connections, app: a.name, container: a.container.Name, after: after,
		ask: func(ctx context.Context) answer { return p.hasNetwork(ctx, a, home) },
	}}
}

// fullID is how Docker numbers a container.
var fullID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// borrows reports whether a uses the network of a container that Croft can
// find, or of one that has certainly gone. A name that nothing has proves
// nothing, because people can rename a container while it runs. One in another
// stack hasn't gone, and Croft doesn't look at it.
func (p planner) borrows(a app) bool {
	return a.container.NetworkOf != "" && !a.container.NetworkApart && (p.home(a.container).ID != a.container.ID || fullID.MatchString(a.container.NetworkOf))
}

func (p planner) hasNetwork(ctx context.Context, a app, home docker.Container) answer {
	broken := answer{status: pack.Broken, down: true}
	if home.ID == a.container.ID {
		broken.say = a.name + " uses the network of a container that no longer exists."
		broken.short = a.name + " uses a network that no longer exists"
		broken.evidence = []string{fmt.Sprintf("Container %s was made to use the network of a container that has since been removed or replaced.", a.container.Name)}
		broken.fix = &Fix{Say: "Create container " + a.container.Name + " again from your Compose file. Starting it again isn't enough."}
		return broken
	}
	network, name := "the network of container "+home.Name, "container "+home.Name
	if owner, ok := p.appIn(home); ok {
		network, name = owner.name+"'s network", owner.name
	}
	switch {
	case !home.State.Running:
		start, restart := Step{Do: Start, Container: home.Name, ID: home.ID}, a.step(Restart)
		broken.say = fmt.Sprintf("%s has no network because %s isn't running.", a.name, name)
		broken.fix = &Fix{Say: "Start " + name + ", then restart " + a.name + ".", Command: start.Command() + " && " + restart.Command(), Steps: []Step{start, restart}}
		return broken
	}
	// If the other container started later, a is cut off. A clock that was set
	// back can make it look that way too, so an answer from a counts for more.
	if !home.State.StartedAt.After(a.container.State.StartedAt) {
		return answer{status: pack.OK, say: a.name + " uses " + network + "."}
	}
	accepts, sure := false, true
	if a.port != 0 {
		accepts, sure = p.accepts(ctx, home, a.port)
	}
	evidence := []string{fmt.Sprintf("Container %s uses the network of container %s, which started again after it.", a.container.Name, home.Name)}
	switch {
	case !sure:
		return answer{status: pack.Unknown, say: "Croft can't tell whether " + a.name + " still has its network.", short: "Croft can't tell whether " + a.name + " has a network", evidence: evidence}
	case !accepts:
		broken.say = fmt.Sprintf("%s lost its network when %s restarted.", a.name, name)
		broken.evidence = evidence
		broken.fix = a.simply("Restart it, so that it joins the new network.", Restart)
		return broken
	}
	return answer{status: pack.OK, say: a.name + " uses " + network + "."}
}

// accepts reports whether anything accepts a connection on a port of the
// container's own address. Docker accepts connections to a port that it
// forwards even if nothing in the container does, so those prove nothing.
func (p planner) accepts(ctx context.Context, c docker.Container, port int) (yes, sure bool) {
	var places []string
	if c.HostNetwork {
		places = append(places, "127.0.0.1")
	}
	for _, n := range c.Networks {
		if n.Address != "" {
			places = append(places, n.Address)
		}
	}
	for _, place := range places {
		switch err := p.cfg.Dial(ctx, net.JoinHostPort(place, strconv.Itoa(port))); {
		case err == nil:
			return true, true
		case errors.Is(err, syscall.ECONNREFUSED):
			sure = true
		}
	}
	return false, sure
}

// throughVPN asks whether a's traffic goes through a VPN that works. It is for
// apps whose pack says that they want one.
func (p planner) throughVPN(a app) []question {
	need := a.pack.VPNNeed()
	if need == nil {
		return nil
	}
	q := question{id: a.id(pack.ThroughVPN), topic: pack.Connections, app: a.name, container: a.container.Name, after: []string{a.id("running")}}
	if p.borrows(a) {
		q.after = append(q.after, a.id("network"))
	}
	vpn, ok := p.appIn(p.home(a.container))
	if !ok || vpn.pack.Job != pack.VPN {
		q.ask = func(context.Context) answer {
			return answer{
				status: pack.Skipped, say: a.name + " doesn't go through a VPN that Croft knows.",
				remark: need.Why + " If your VPN runs somewhere else, such as on your router, you can ignore this.",
			}
		}
		return []question{q}
	}
	checks := []string{a.id("network")}
	for _, k := range vpn.pack.Checks {
		checks = append(checks, vpn.id(k.ID))
	}
	q.after = append(q.after, checks[1:]...)
	q.askWith = func(_ context.Context, earlier func(string) Result) answer {
		for _, id := range checks {
			if r := earlier(id); r.Status != pack.OK {
				return answer{status: pack.Unknown, say: "Croft can't tell whether the VPN that " + a.name + " uses works.", short: "Croft can't tell whether " + a.name + "'s VPN works", evidence: []string{r.Say}}
			}
		}
		// Croft hasn't looked at the traffic itself, so it says who told it.
		return answer{status: pack.OK, say: fmt.Sprintf("%s uses %s's network, and %s says that its VPN works.", a.name, vpn.name, vpn.name), short: vpn.name + " says that its VPN works"}
	}
	return []question{q}
}

// appIn returns the app that runs in a container.
func (p planner) appIn(c docker.Container) (app, bool) {
	for _, a := range p.apps {
		if a.container.ID == c.ID {
			return a, true
		}
	}
	return app{}, false
}

// tested takes the container's own health test into account. found is what the app says.
func (a app) tested(k pack.Check, found answer) answer {
	health := a.container.State.Health.Status
	if health == docker.Unhealthy {
		evidence := "The health test in container " + a.container.Name + " fails."
		if found.status != pack.Broken {
			found = answer{status: pack.Broken, down: k.Down, say: fill(k.Broken, nil), short: fill(k.Short.Broken, nil), fix: a.readLogs()}
		}
		found.evidence = append(found.evidence, evidence)
	}
	if found.status != pack.OK {
		return found
	}
	switch health {
	case docker.Healthy:
		return found
	case docker.Starting:
		return answer{status: pack.Unknown, say: "Croft can't tell yet whether " + a.name + " works.", evidence: []string{"The health test in container " + a.container.Name + " hasn't passed yet. That can take a minute after it starts."}}
	default:
		return answer{status: pack.Unknown, say: "Croft can't tell whether " + a.name + " works.", evidence: []string{"Container " + a.container.Name + " has no health test, and what the app says about itself isn't enough."}}
	}
}
