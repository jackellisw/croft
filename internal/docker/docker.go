// Package docker reads containers from the Docker daemon. It can't change them.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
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
	ID     string
	Name   string
	Image  string
	Args   []string
	State  State
	Mounts []Mount
	// Addresses are the container's own addresses on its Docker networks.
	Addresses []string
	// HostNetwork is true when the container shares the machine's network.
	HostNetwork bool
	// Env holds only the variables that Containers was asked to keep.
	Env map[string]string
}

// State says whether a container is running.
type State struct {
	Running    bool
	Restarting bool
	Paused     bool
	ExitCode   int
	// FinishedAt is when the container last stopped.
	FinishedAt time.Time
}

// A Mount is a folder or volume from the machine inside the container.
type Mount struct {
	Source      string
	Destination string
	Propagation string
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
	ID     string `json:"Id"`
	Name   string
	Args   []string
	State  State
	Config struct {
		Image string
		Env   []string
	}
	HostConfig struct{ NetworkMode string }
	Mounts     []Mount

	NetworkSettings struct {
		Networks map[string]struct{ IPAddress string }
	}
}

func (i inspect) container(env []string) Container {
	c := Container{
		ID:          i.ID,
		Name:        strings.TrimPrefix(i.Name, "/"),
		Image:       i.Config.Image,
		Args:        i.Args,
		State:       i.State,
		Mounts:      i.Mounts,
		HostNetwork: i.HostConfig.NetworkMode == "host",
	}
	for _, n := range i.NetworkSettings.Networks {
		if n.IPAddress != "" {
			c.Addresses = append(c.Addresses, n.IPAddress)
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
