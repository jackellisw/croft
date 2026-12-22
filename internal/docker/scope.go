package docker

import (
	"context"
	"maps"
	"slices"
)

// A Scope says which containers belong to the stack that Croft looks after.
// The zero Scope is every container.
type Scope struct {
	// Project is the name of a Compose project. If it is empty, the scope is
	// every container that isn't in the project Except.
	Project, Except string
	// outside turns the scope around.
	outside bool
}

func (s Scope) has(c listed) bool { return s.holds(c) != s.outside }

func (s Scope) holds(c listed) bool {
	project := c.Labels[projectLabel]
	if s.Project != "" {
		return project == s.Project
	}
	return s.Except == "" || project != s.Except
}

// listed is one line of Docker's list of containers.
type listed struct {
	ID     string
	Names  []string
	Labels map[string]string
}

func (c *Client) list(ctx context.Context) ([]listed, error) {
	var list []listed
	err := c.get(ctx, "/containers/json?all=1", &list)
	return list, err
}

// In returns a client that sees only the containers in a scope. It asks for the
// scope each time, because stacks come and go while Croft runs. If there is
// none, the error is what everything that looks for containers returns.
func (c *Client) In(scope func(context.Context) (Scope, error)) *Client {
	return &Client{http: c.http, socket: c.socket, scope: scope}
}

// Only returns a client that sees one scope, whatever happens to the stacks.
func (c *Client) Only(scope Scope) *Client {
	return c.In(func(context.Context) (Scope, error) { return scope, nil })
}

// Scope returns the scope that the client sees now.
func (c *Client) Scope(ctx context.Context) (Scope, error) {
	if c.scope == nil {
		return Scope{}, nil
	}
	return c.scope(ctx)
}

// Projects returns the names of the Compose projects that have a container.
func (c *Client) Projects(ctx context.Context) ([]string, error) {
	list, err := c.list(ctx)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, item := range list {
		if name := item.Labels[projectLabel]; name != "" {
			names[name] = true
		}
	}
	return slices.Sorted(maps.Keys(names)), nil
}
