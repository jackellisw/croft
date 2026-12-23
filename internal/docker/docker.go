// Package docker reads containers from the Docker daemon. It can't change them.
package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackellisw/croft/internal/readonly"
)

const defaultSocket = "/var/run/docker.sock"

// A Client reads from one Docker daemon.
type Client struct {
	http   http.Client
	socket string
	scope  func(context.Context) (Scope, error)
}

// New returns a client for the daemon at socket, a path to a Unix socket.
func New(socket string) *Client {
	base := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}
	return &Client{socket: socket, http: http.Client{
		Transport: readonly.Transport{Base: base},
		Timeout:   10 * time.Second,
	}}
}

// SocketFromEnv returns the socket that DOCKER_HOST names, or the usual one.
func SocketFromEnv() (string, error) {
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		return defaultSocket, nil
	}
	socket, ok := strings.CutPrefix(host, "unix://")
	if !ok {
		return "", fmt.Errorf("DOCKER_HOST is %q, but Croft needs a unix:// socket on this machine", host)
	}
	return socket, nil
}

// A Container is what Croft needs to know about one container.
type Container struct {
	ID    string
	Name  string
	Image string
	// ImageID is the exact image it was made from, even if Image has moved on.
	ImageID string
	// Version is what the image says about itself. It is empty if it says nothing.
	Version string
	Args    []string
	State   State
	// Restarts counts how often Docker restarted it since a person last did.
	Restarts int
	Mounts   []Mount
	// Networks are the Docker networks the container is on, sorted by name.
	Networks []Network
	// HostNetwork is true when the container shares the machine's network.
	HostNetwork bool
	// NetworkOf is the ID or name of the container whose network this one uses, if any.
	NetworkOf string
	// NetworkApart is true when that container is there, but outside the client's scope.
	NetworkApart bool
	// Published lists the ports the container shares with this machine. It
	// stays the same while the container is stopped.
	Published []Port
	// ExtraHosts maps a name to the address that the container was told to use
	// for it. The address can also be HostGateway.
	ExtraHosts map[string]string
	// Env holds only the variables that Containers was asked to keep.
	Env map[string]string
	// User is who Docker runs it as. It is empty if that is up to the image.
	User string
	// Compose is nil if Docker Compose didn't make the container.
	Compose *Compose
	// ExtraGroups is true when the container's user was given more groups.
	ExtraGroups bool
	// Always means that Docker starts it again by itself, even if a person stopped it.
	Always bool
	// GoesAway means that Docker deletes it when it stops.
	GoesAway bool
}

// A Network is a container's place on one Docker network.
type Network struct {
	Name string
	// Driver is how Docker made the network, such as "bridge". It is empty if
	// Docker didn't say.
	Driver string
	// Address is empty while the container is stopped.
	Address string
	// Fixed is the address that the owner chose for it, if any. Docker still says
	// that one while the container is stopped.
	Fixed string
	// Names are what other containers on the network can call this one.
	Names []string
}

// HostGateway stands for this machine in ExtraHosts.
const HostGateway = "host-gateway"

// A Port is a port on this machine that leads to one inside a container.
type Port struct {
	// IP is the address it listens on. It is empty when that is all of them.
	IP              string
	Outside, Inside int
}

// State says whether a container is running.
type State struct {
	Running    bool
	Restarting bool
	Paused     bool
	ExitCode   int
	// Pid is the number of the container's first process, as this machine sees it.
	Pid int
	// StartedAt is when the container last started.
	StartedAt time.Time
	// FinishedAt is when the container last stopped.
	FinishedAt time.Time
	Health     Health
}

// Health is the result of the health test that came with the container.
type Health struct {
	// Status is empty or "none" when there is no such test.
	Status string
}

// The results that a health test can have.
const (
	Healthy   = "healthy"
	Unhealthy = "unhealthy"
	// Starting means that the test hasn't passed yet, and hasn't failed often enough to count.
	Starting = "starting"
)

// A Mount is a folder or volume from the machine inside the container.
type Mount struct {
	// Name is set for a volume.
	Name        string
	Source      string
	Destination string
	Propagation string
	// RW is false when the container may only read it.
	RW bool
}

// Containers returns every container in the client's scope, including the
// stopped ones. The environment often holds passwords, so it keeps only the
// variables in env.
func (c *Client) Containers(ctx context.Context, env ...string) ([]Container, error) {
	scope, err := c.Scope(ctx)
	if err != nil {
		return nil, err
	}
	return c.containers(ctx, scope, env)
}

// Everything returns every container on this machine, whatever the scope is. It
// is for finding names, ports and folders that are free, and for warning about
// a container that a change would touch. It is no reason to look into one.
func (c *Client) Everything(ctx context.Context) ([]Container, error) {
	return c.containers(ctx, Scope{}, nil)
}

// Outside returns the containers that aren't in the client's scope. Like
// Everything, it is only for not hurting them.
func (c *Client) Outside(ctx context.Context) ([]Container, error) {
	scope, err := c.Scope(ctx)
	if err != nil || scope == (Scope{}) {
		return nil, err
	}
	scope.outside = true
	return c.containers(ctx, scope, nil)
}

func (c *Client) containers(ctx context.Context, scope Scope, env []string) ([]Container, error) {
	list, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	var networks []struct{ Name, Driver string }
	// Croft can do without the drivers, so a failure here isn't one.
	_ = c.get(ctx, "/networks", &networks)
	drivers := map[string]string{}
	for _, n := range networks {
		drivers[n.Name] = n.Driver
	}
	containers := make([]Container, 0, len(list))
	for _, item := range list {
		if !scope.has(item) {
			continue
		}
		var raw inspect
		if err := c.get(ctx, "/containers/"+url.PathEscape(item.ID)+"/json", &raw); err != nil {
			return nil, err
		}
		found := raw.container(env, drivers)
		found.NetworkApart = slices.ContainsFunc(list, func(other listed) bool {
			return !scope.has(other) && found.NetworkOf != "" && (other.ID == found.NetworkOf || slices.Contains(other.Names, "/"+found.NetworkOf))
		})
		containers = append(containers, found)
	}
	return containers, nil
}

func (c *Client) get(ctx context.Context, path string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return c.unreachable(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("docker answered %s to %s", res.Status, path)
	}
	return json.NewDecoder(res.Body).Decode(into)
}

// inspect is the part of Docker's answer that Croft reads.
type inspect struct {
	ID    string `json:"Id"`
	Name  string
	Image string
	Args  []string
	State State
	// RestartCount is Docker's name for Restarts.
	RestartCount int
	Config       struct {
		User   string
		Image  string
		Env    []string
		Labels map[string]string
	}
	HostConfig struct {
		NetworkMode  string
		GroupAdd     []string
		ExtraHosts   []string
		PortBindings map[string][]binding
		AutoRemove   bool
		// https://docs.docker.com/engine/containers/start-containers-automatically/
		RestartPolicy struct{ Name string }
	}
	Mounts []Mount

	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string
			// This is null unless somebody chose something in it.
			IPAMConfig struct{ IPv4Address string }
			Aliases    []string
			DNSNames   []string
		}
		Ports map[string][]binding
	}
}

type binding struct {
	HostIP   string `json:"HostIp"`
	HostPort string
}

func (i inspect) container(env []string, drivers map[string]string) Container {
	c := Container{
		ID:          i.ID,
		Name:        strings.TrimPrefix(i.Name, "/"),
		Image:       i.Config.Image,
		ImageID:     i.Image,
		Version:     versionIn(i.Config.Labels),
		Args:        i.Args,
		State:       i.State,
		Restarts:    i.RestartCount,
		Mounts:      i.Mounts,
		HostNetwork: i.HostConfig.NetworkMode == "host",
		User:        i.Config.User,
		ExtraGroups: len(i.HostConfig.GroupAdd) > 0,
		Compose:     madeBy(i.Config.Labels),
		Always:      i.HostConfig.RestartPolicy.Name == "always",
		GoesAway:    i.HostConfig.AutoRemove,
	}
	if owner, ok := strings.CutPrefix(i.HostConfig.NetworkMode, "container:"); ok {
		c.NetworkOf = owner
	}
	for _, name := range slices.Sorted(maps.Keys(i.NetworkSettings.Networks)) {
		n := i.NetworkSettings.Networks[name]
		network := Network{Name: name, Driver: drivers[name], Address: n.IPAddress, Fixed: n.IPAMConfig.IPv4Address}
		// Docker gives no names on these.
		if !slices.Contains([]string{"bridge", "host", "none"}, name) {
			network.Names = slices.Compact(slices.Sorted(slices.Values(slices.Concat([]string{c.Name}, n.Aliases, n.DNSNames))))
		}
		c.Networks = append(c.Networks, network)
	}
	c.Published = published(i.NetworkSettings.Ports, i.HostConfig.PortBindings)
	for _, entry := range i.HostConfig.ExtraHosts {
		at := strings.IndexAny(entry, ":=")
		if at < 0 {
			continue
		}
		if c.ExtraHosts == nil {
			c.ExtraHosts = map[string]string{}
		}
		c.ExtraHosts[strings.ToLower(entry[:at])] = entry[at+1:]
	}
	for _, variable := range i.Config.Env {
		if name, value, _ := strings.Cut(variable, "="); slices.Contains(env, name) {
			if c.Env == nil {
				c.Env = map[string]string{}
			}
			c.Env[name] = value
		}
	}
	return c
}

// versionIn reads the version from an image's labels.
// https://github.com/opencontainers/image-spec/blob/v1.1.1/annotations.md
//
// An image passes its labels on to the ones that are built from it. So a label
// can be about the Linux underneath, and Ubuntu's is the usual one.
func versionIn(labels map[string]string) string {
	const label = "org.opencontainers.image."
	version := labels[label+"version"]
	if labels[label+"ref.name"] == "ubuntu" && ubuntu.MatchString(version) {
		return ""
	}
	return version
}

var ubuntu = regexp.MustCompile(`^[0-9]{2}\.[0-9]{2}$`)

// published lists the ports that lead into a container. Docker says which are
// in use only while the container runs, so a stopped one gives what was asked for.
func published(inUse, asked map[string][]binding) []Port {
	var ports []Port
	for _, set := range []map[string][]binding{inUse, asked} {
		for port, bindings := range set {
			number, isTCP := strings.CutSuffix(port, "/tcp")
			inside, err := strconv.Atoi(number)
			if !isTCP || err != nil {
				continue
			}
			for _, b := range bindings {
				if b.HostIP == "0.0.0.0" || b.HostIP == "::" {
					b.HostIP = ""
				}
				if outside, err := strconv.Atoi(b.HostPort); err == nil && outside > 0 {
					ports = append(ports, Port{b.HostIP, outside, inside})
				}
			}
		}
	}
	slices.SortFunc(ports, func(a, b Port) int {
		return cmp.Or(cmp.Compare(a.Outside, b.Outside), cmp.Compare(a.IP, b.IP), cmp.Compare(a.Inside, b.Inside))
	})
	return slices.Compact(ports)
}

// unreachable says why Docker didn't answer, in words that help.
func (c *Client) unreachable(err error) error {
	switch {
	case errors.Is(err, syscall.ENOENT), errors.Is(err, syscall.ECONNREFUSED):
		return fmt.Errorf("can't find Docker at %s. Is Docker running?", c.socket)
	case errors.Is(err, syscall.EACCES):
		return fmt.Errorf("this user isn't allowed to use Docker at %s. Run Croft as a user who can run docker ps", c.socket)
	default:
		return fmt.Errorf("can't reach Docker: %w", err)
	}
}
