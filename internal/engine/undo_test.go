package engine_test

// These come from a review of updates and undo. Each one was a real fault.

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// The container shares a second folder inside its data folder, for example
// ./config:/config and ./db:/config/db. Croft copies only the first, and
// promises to put back "the old data".
func TestDataInASecondFolder(t *testing.T) {
	s := composed{newest: "sha256:second", containers: []object{service("films", player, object{"Mounts": []object{
		{"Type": "bind", "Source": "/srv/films", "Destination": "/config", "Propagation": "rprivate", "RW": true},
		{"Type": "bind", "Source": "/fast/films-db", "Destination": "/config/db", "Propagation": "rprivate", "RW": true},
	}})}}
	u, err := s.plan(t, "films")
	if err != nil {
		return // Refusing is right.
	}
	var all strings.Builder
	for _, step := range u.Steps {
		all.WriteString(step.Command() + "\n")
	}
	if !strings.Contains(all.String(), "/fast/films-db") {
		t.Errorf("the plan doesn't copy /fast/films-db, and doesn't say so:\n%s", all.String())
	}
}

// A folder that the app may only read holds none of its data, wherever it is. A
// music server can have its settings in /data and the library in /data/library.
func TestReadOnlyFolderInTheData(t *testing.T) {
	s := composed{newest: "sha256:second", containers: []object{service("films", player, object{"Mounts": []object{
		{"Type": "bind", "Source": "/srv/films", "Destination": "/config", "Propagation": "rprivate", "RW": true},
		{"Type": "bind", "Source": "/srv/library", "Destination": "/config/library", "Propagation": "rprivate", "RW": false},
	}})}}
	u, err := s.plan(t, "films")
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range u.Steps {
		if strings.Contains(step.Command(), "/srv/library") {
			t.Errorf("the update touches the library: %s", step.Command())
		}
	}
}

// The path in Docker goes through a link, and the table of mounts has the real
// path. Croft doesn't notice the mount inside. cp then copies all of it, and
// "find -xdev -delete" goes into it if it is a bind mount from the same disk.
func TestMountInDataBehindALink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "disk", "films", "library"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "disk"), filepath.Join(dir, "docker")); err != nil {
		t.Fatal(err)
	}
	s := composed{newest: "sha256:second",
		containers: []object{service("films", player, object{"Mounts": settings(filepath.Join(dir, "docker", "films"))})},
		table:      []mounts.Entry{{Path: filepath.Join(dir, "disk", "films", "library"), Type: "ext4"}}}
	if _, err := s.plan(t, "films"); err == nil {
		t.Error("something is mounted inside the data folder, and Croft would copy it and empty it")
	}
}

// The Compose file shares a folder above the one with the data. The app can put a
// link in place of that one, and an undo would empty the folder it leads to.
func TestDataBehindALinkOfTheApp(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Mkdir(filepath.Join(dir, "app"), 0o700), os.Mkdir(filepath.Join(dir, "other"), 0o700),
		os.Symlink(filepath.Join(dir, "other"), filepath.Join(dir, "app", "config"))); err != nil {
		t.Fatal(err)
	}
	s := composed{newest: "sha256:second", containers: []object{service("films", player, object{"Mounts": []object{
		{"Type": "bind", "Source": filepath.Join(dir, "app", "config"), "Destination": "/config", "Propagation": "rprivate", "RW": true},
	}})}}
	u, err := s.plan(t, "films") // This link is the owner's, and is in the Compose file.
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range u.Steps {
		if step.Do == engine.Copy && step.From != (engine.Folder{Path: filepath.Join(dir, "other"), Exact: true}) {
			t.Errorf("Croft copies %+v", step.From)
		}
	}
	s = composed{newest: "sha256:second", packs: []pack.Pack{parse(t, strings.ReplaceAll(strings.ReplaceAll(playerPack, "PORT", "80"), "/config", "/app/config"))},
		containers: []object{service("films", player, object{"Mounts": []object{
			{"Type": "bind", "Source": filepath.Join(dir, "app"), "Destination": "/app", "Propagation": "rprivate", "RW": true},
		}})}}
	if u, err := s.plan(t, "films"); err == nil || !strings.Contains(err.Error(), "is a link") {
		t.Errorf("Croft would copy and empty another folder: %v, %+v", err, u.Steps)
	}
}

// Croft refuses to update a mount if an app that it knows would lose it. For a
// container that it doesn't know, it says so in the plan.
func TestUnknownContainerLosesTheMount(t *testing.T) {
	mount := []object{{"Source": "/srv/mnt", "Destination": "/data", "Propagation": "rshared"}}
	once := []object{{"Source": "/srv/mnt", "Destination": "/media", "Propagation": "rprivate"}}
	source := service("source", "example.org/test/provider:latest", object{"Args": []string{"mount"}, "Mounts": mount})
	s := composed{newest: "sha256:second", containers: []object{source, service("theatre", "example.org/not-in-a-pack", object{"Mounts": once})}}
	u, err := planProvider(t, s)
	if err != nil || !strings.Contains(strings.Join(u.Breaking, " "), "container theatre") {
		t.Errorf("theatre keeps the old, dead mount. The plan says only %q, %v", u.Breaking, err)
	}
}

// Undoing a change to the Compose file makes the container again. If someone has
// downloaded a newer image by then, that would also update it.
func TestMakeAgain(t *testing.T) {
	films := service("films", player, object{"Mounts": settings("/srv/films")})
	tests := map[string]struct {
		names map[string]string
		hash  string
		say   string
	}{
		"nothing changed":                {hash: "same"},
		"a newer image was downloaded":   {hash: "same", names: map[string]string{player: "sha256:other"}, say: "another version"},
		"the file has changes in it too": {hash: "other", say: "aren't running yet"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			s := composed{containers: []object{films}, names: tt.names}
			hash := func(context.Context, docker.Compose) (string, error) { return tt.hash, nil }
			err := engine.CanMakeAgain(t.Context(), engine.Config{Docker: s.daemon(t)}, hash, []engine.Step{{Do: engine.EditFile, Container: "films"}, {Do: engine.ComposeUp, Container: "films"}})
			if (err == nil) != (tt.say == "") || err != nil && !strings.Contains(err.Error(), tt.say) {
				t.Errorf("got %v, want %q", err, tt.say)
			}
		})
	}
}

func planProvider(t *testing.T, s composed) (engine.Update, error) {
	t.Helper()
	return engine.PlanUpdate(t.Context(), engine.Config{
		Packs:      []pack.Pack{parse(t, strings.ReplaceAll(providerPack, "test/provider", `"*/provider"`))},
		Docker:     s.daemon(t),
		HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
	}, same, nil, "source", "/state/copies/source/1", nil)
}

func same(context.Context, docker.Compose) (string, error) { return "same", nil }

func (s composed) daemon(t *testing.T) *docker.Client {
	t.Helper()
	mux := http.NewServeMux()
	answer := func(path string, body any) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(body) })
	}
	answer("/containers/json", s.containers)
	for _, c := range s.containers {
		answer("/containers/"+c["Id"].(string)+"/json", c)
	}
	s.images(answer)
	answer("/images/sha256:old/json", object{"RepoDigests": []string{"example.org/test/player@sha256:first"}})
	answer("/distribution/example.org/test/provider:latest/json", object{"Descriptor": object{"digest": s.newest}})
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(mux)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	return docker.New(socket)
}

// Between an update and its undo, the stack can change. PlanUpdate refuses in
// these cases, because the steps aren't safe. CanUndo runs before the same steps.
func TestUndoAfterTheStackChanged(t *testing.T) {
	films := service("films", player, object{"Mounts": settings("/srv/films")})
	tests := map[string]composed{
		"a library is mounted inside the data folder now": {containers: []object{films}, table: []mounts.Entry{{Path: "/srv/films/library", Type: "ext4"}}},
		"another container uses the app's network now": {containers: []object{films,
			service("helper", "example.org/unknown", object{"HostConfig": object{"NetworkMode": "container:id-films"}})}},
	}
	helper := service("helper", "example.org/unknown", object{"HostConfig": object{"NetworkMode": "container:id-films"}})
	// The update stopped the helper too, so Croft expects it there.
	affected := map[string][]string{"a newer image for a container in its network was downloaded": {"helper"}}
	tests["a newer image for a container in its network was downloaded"] = composed{containers: []object{films, helper}, names: map[string]string{"example.org/unknown": "sha256:other"}}
	for name, s := range tests {
		t.Run(name, func(t *testing.T) {
			err := engine.CanUndo(t.Context(), engine.Config{
				Packs:      []pack.Pack{parse(t, strings.ReplaceAll(playerPack, "PORT", "80"))},
				Docker:     s.daemon(t),
				HostMounts: func() ([]mounts.Entry, error) { return s.table, nil },
			}, same, "films", "sha256:first", slices.Concat([]string{"films"}, affected[name]))
			if err == nil {
				t.Error("Croft would undo the update with the old steps")
			}
		})
	}
}
