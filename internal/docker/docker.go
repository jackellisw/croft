// Package docker reads containers from the Docker daemon. It can't change them.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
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
	Args  []string
	State State
	// Restarts counts how often Docker restarted it since a person last did.
	Restarts int
	Mounts   []Mount
	// Networks are the Docker networks the container is on, sorted by name.
	Networks []Network
	// HostNetwork is true when the container shares the machine's network.
	HostNetwork bool
	// NetworkOf is the ID or name of the container whose network this one uses, if any.
	NetworkOf string
	// Published maps a port on this machine to the port inside the container.
	Published map[int]int
	// Env holds only the variables that Containers was asked to keep.
	Env map[string]string
	// ExtraGroups is true when the container's user was given more groups.
	ExtraGroups bool
}

// A Network is a container's place on one Docker network.
type Network struct {
	Name string
	// Address is empty while the container is stopped.
	Address string
	// Names are what other containers on the network can call this one.
	Names []string
}

// State says whether a container is running.
type State struct {
	Running    bool
	Restarting bool
	Paused     bool
	ExitCode   int
	// Pid is the number of the container's first process, as this machine sees it.
	Pid       int
	StartedAt time.Time
	// FinishedAt is when the container last stopped.
	FinishedAt time.Time
}

// A Mount is a folder or volume from the machine inside the container.
type Mount struct {
	Source      string
	Destination string
	Propagation string
	// RW is false when the container may only read it.
	RW bool
}

// Containers returns every container, including the stopped ones. The
// environment often holds passwords, so it keeps only the variables in env.
func (c *Client) Containers(ctx context.Context, env ...string) ([]Container, error) {
	var list []struct{ ID string }
	if err := c.get(ctx, "/containers/json?all=1", &list); err != nil {
		return nil, err
	}
	containers := make([]Container, 0, len(list))
	for _, item := range list {
		var raw inspect
		if err := c.get(ctx, "/containers/"+url.PathEscape(item.ID)+"/json", &raw); err != nil {
			return nil, err
		}
		containers = append(containers, raw.container(env))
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
	Args  []string
	State State
	// RestartCount is Docker's name for Restarts.
	RestartCount int
	Config       struct {
		Image string
		Env   []string
	}
	HostConfig struct {
		NetworkMode string
		GroupAdd    []string
	}
	Mounts []Mount

	NetworkSettings struct {
		Networks map[string]struct {
			IPAddress string
			Aliases   []string
			DNSNames  []string
		}
		Ports map[string][]struct{ HostPort string }
	}
}

func (i inspect) container(env []string) Container {
	c := Container{
		ID:          i.ID,
		Name:        strings.TrimPrefix(i.Name, "/"),
		Image:       i.Config.Image,
		Args:        i.Args,
		State:       i.State,
		Restarts:    i.RestartCount,
		Mounts:      i.Mounts,
		HostNetwork: i.HostConfig.NetworkMode == "host",
		ExtraGroups: len(i.HostConfig.GroupAdd) > 0,
	}
	if owner, ok := strings.CutPrefix(i.HostConfig.NetworkMode, "container:"); ok {
		c.NetworkOf = owner
	}
	for _, name := range slices.Sorted(maps.Keys(i.NetworkSettings.Networks)) {
		n := i.NetworkSettings.Networks[name]
		network := Network{Name: name, Address: n.IPAddress}
		if name != "bridge" { // Docker's first network has no names.
			network.Names = slices.Compact(slices.Sorted(slices.Values(slices.Concat([]string{c.Name}, n.Aliases, n.DNSNames))))
		}
		c.Networks = append(c.Networks, network)
	}
	for port, bindings := range i.NetworkSettings.Ports {
		number, _, _ := strings.Cut(port, "/")
		inside, err := strconv.Atoi(number)
		for _, b := range bindings {
			if outside, bad := strconv.Atoi(b.HostPort); err == nil && bad == nil && strings.HasSuffix(port, "/tcp") {
				if c.Published == nil {
					c.Published = map[int]int{}
				}
				c.Published[outside] = inside
			}
		}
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
