package docker_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/docker"
)

func TestContainers(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("all") != "1" {
			t.Error("stopped containers were left out")
		}
		_, _ = w.Write([]byte(`[{"Id":"abc"}]`))
	})
	mux.HandleFunc("GET /containers/abc/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Id":"abc","Name":"/films","Args":["mount","films:"],
			"State":{"Running":false,"ExitCode":137,"FinishedAt":"2026-12-21T21:14:03.5Z"},
			"Config":{"Image":"example.org/films:1","Env":["PASSWORD=hunter2","WANTED=a=b"]},
			"HostConfig":{"NetworkMode":"media_default"},
			"Mounts":[{"Type":"bind","Source":"/srv","Destination":"/data","Propagation":"rshared"}],
			"NetworkSettings":{"Networks":{"media_default":{"IPAddress":"172.18.0.2"}}}}`))
	})
	got, err := docker.New(serve(t, mux)).Containers(t.Context(), "WANTED")
	if err != nil {
		t.Fatal(err)
	}
	want := []docker.Container{{
		ID: "abc", Name: "films", Image: "example.org/films:1",
		Args:      []string{"mount", "films:"},
		State:     docker.State{ExitCode: 137, FinishedAt: time.Date(2026, 12, 21, 21, 14, 3, 5e8, time.UTC)},
		Mounts:    []docker.Mount{{Source: "/srv", Destination: "/data", Propagation: "rshared"}},
		Addresses: []string{"172.18.0.2"},
		Env:       map[string]string{"WANTED": "a=b"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestContainersSaysWhyDockerIsUnreachable(t *testing.T) {
	dir := t.TempDir()
	stopped := filepath.Join(dir, "stopped.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", stopped)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l.Close()
	for _, socket := range []string{filepath.Join(dir, "none.sock"), stopped} {
		_, err := docker.New(socket).Containers(t.Context())
		if want := "can't find Docker at " + socket + ". Is Docker running?"; err == nil || err.Error() != want {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

func TestSocketFromEnvRejectsAnotherMachine(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://192.0.2.1:2375")
	if _, err := docker.SocketFromEnv(); err == nil {
		t.Error("got no error for a daemon on another machine")
	}
}

func serve(t *testing.T, h http.Handler) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(h)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	return socket
}
