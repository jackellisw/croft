package docker_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
)

// Two stacks and a container that nobody put in one. One of the first stack's
// containers uses the network of a container in the second.
func twoStacks(t *testing.T) (client *docker.Client, looked func() []string) {
	t.Helper()
	mux := http.NewServeMux()
	var list, seen []string
	for name, project := range map[string]string{"films": "mine", "shows": "mine", "tunnel": "yours", "alone": ""} {
		labels, network := "{}", "bridge"
		if project != "" {
			labels = fmt.Sprintf(`{"com.docker.compose.project":%q}`, project)
		}
		if name == "shows" {
			network = "container:tunnel"
		}
		list = append(list, fmt.Sprintf(`{"Id":%q,"Names":["/%s"],"Labels":%s}`, name, name, labels))
		mux.HandleFunc("GET /containers/"+name+"/json", func(w http.ResponseWriter, _ *http.Request) {
			seen = append(seen, name)
			_, _ = fmt.Fprintf(w, `{"Id":%q,"Name":"/%s","Config":{"Env":["KEY=secret"]},"HostConfig":{"NetworkMode":%q}}`, name, name, network)
		})
	}
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[" + strings.Join(list, ",") + "]"))
	})
	return docker.New(serve(t, mux)), func() []string {
		slices.Sort(seen)
		return slices.Compact(seen)
	}
}

func TestScope(t *testing.T) {
	for name, tt := range map[string]struct {
		scope docker.Scope
		want  []string
	}{
		"one stack":                    {docker.Scope{Project: "mine"}, []string{"films", "shows"}},
		"everything outside one stack": {docker.Scope{Except: "mine"}, []string{"alone", "tunnel"}},
		"every container":              {docker.Scope{}, []string{"alone", "films", "shows", "tunnel"}},
		"a stack that isn't there":     {docker.Scope{Project: "gone"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			client, looked := twoStacks(t)
			found, err := client.Only(tt.scope).Containers(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, c := range found {
				names = append(names, c.Name)
				if apart := c.Name == "shows" && tt.scope.Project == "mine"; c.NetworkApart != apart {
					t.Errorf("%s: the network belongs to a container outside the stack: %t, want %t", c.Name, c.NetworkApart, apart)
				}
			}
			slices.Sort(names)
			if !slices.Equal(names, tt.want) {
				t.Errorf("got %q, want %q", names, tt.want)
			}
			if got := looked(); !slices.Equal(got, tt.want) {
				t.Errorf("Croft asked Docker about %q, want only %q", got, tt.want)
			}
			// The rest is the other way around, and nothing is in both.
			rest, err := client.Only(tt.scope).Outside(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range rest {
				if names = append(names, c.Name); slices.Contains(tt.want, c.Name) {
					t.Errorf("%s is in the stack and outside it", c.Name)
				}
			}
			if len(names) != 4 {
				t.Errorf("Croft lost a container: %q", names)
			}
		})
	}
}

// Without a scope there is nothing to see, and names and ports can still be compared.
func TestNoScope(t *testing.T) {
	client, _ := twoStacks(t)
	none := errors.New("choose one")
	client = client.In(func(context.Context) (docker.Scope, error) { return docker.Scope{}, none })
	if found, err := client.Containers(t.Context()); !errors.Is(err, none) || found != nil {
		t.Errorf("got %v, %v", found, err)
	}
	found, err := client.Everything(t.Context())
	if err != nil || len(found) != 4 {
		t.Errorf("got %v, %v", found, err)
	}
	for _, c := range found {
		if c.Env != nil {
			t.Errorf("Croft kept the variables of %s", c.Name)
		}
	}
	if projects, err := client.Projects(t.Context()); err != nil || !reflect.DeepEqual(projects, []string{"mine", "yours"}) {
		t.Errorf("got %v, %v", projects, err)
	}
}
