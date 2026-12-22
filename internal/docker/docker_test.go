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
		_, _ = w.Write([]byte(`{"Id":"abc","Name":"/films","Image":"sha256:1f","Args":["mount","films:"],"RestartCount":2,
			"State":{"Running":false,"ExitCode":137,"StartedAt":"2026-12-21T20:00:00Z","FinishedAt":"2026-12-21T21:14:03.5Z"},
			"Config":{"Image":"example.org/films:1","Env":["PASSWORD=hunter2","WANTED=a=b"]},
			"HostConfig":{"NetworkMode":"media_default","ExtraHosts":["Films.lan:192.0.2.7","host.docker.internal=host-gateway"],"PortBindings":{"80/tcp":[{"HostIp":"","HostPort":"8080"}],"70/tcp":[{"HostIp":"127.0.0.1","HostPort":"7070"}]}},
			"Mounts":[{"Type":"bind","Source":"/srv","Destination":"/data","Propagation":"rshared"}],
			"NetworkSettings":{"Networks":{"media_default":{"IPAddress":"172.18.0.2","Aliases":["movies"],"DNSNames":["films","movies","abc"]},"bridge":{"IPAddress":"172.17.0.2"}},
			"Ports":{"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"8080"},{"HostIp":"::","HostPort":"8080"}],"53/udp":[{"HostPort":"53"}],"90/tcp":null}}}`))
	})
	mux.HandleFunc("GET /networks", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"Name":"media_default","Driver":"bridge"}]`))
	})
	got, err := docker.New(serve(t, mux)).Containers(t.Context(), "WANTED")
	if err != nil {
		t.Fatal(err)
	}
	want := []docker.Container{{
		ID: "abc", Name: "films", Image: "example.org/films:1", ImageID: "sha256:1f",
		Restarts: 2,
		Args:     []string{"mount", "films:"},
		State:    docker.State{ExitCode: 137, StartedAt: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC), FinishedAt: time.Date(2026, 12, 21, 21, 14, 3, 5e8, time.UTC)},
		Mounts:   []docker.Mount{{Source: "/srv", Destination: "/data", Propagation: "rshared"}},
		Networks: []docker.Network{
			{Name: "bridge", Address: "172.17.0.2"},
			{Name: "media_default", Driver: "bridge", Address: "172.18.0.2", Names: []string{"abc", "films", "movies"}},
		},
		Published:  []docker.Port{{IP: "127.0.0.1", Outside: 7070, Inside: 70}, {Outside: 8080, Inside: 80}},
		ExtraHosts: map[string]string{"films.lan": "192.0.2.7", "host.docker.internal": docker.HostGateway},
		Env:        map[string]string{"WANTED": "a=b"},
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
