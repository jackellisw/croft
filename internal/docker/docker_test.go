package docker_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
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
			"State":{"Running":false,"ExitCode":137,"StartedAt":"2026-12-21T20:00:00Z","FinishedAt":"2026-12-21T21:14:03.5Z","Health":{"Status":"unhealthy","Log":[{"Output":"private"}]}},
			"Config":{"Image":"example.org/films:1","Env":["PASSWORD=hunter2","WANTED=a=b"],"Labels":{"com.docker.compose.project":"media","com.docker.compose.service":"films","com.docker.compose.project.working_dir":"/srv/media","com.docker.compose.project.config_files":"/srv/media/a.yaml,/srv/media/b.yaml","com.docker.compose.config-hash":"c0","org.opencontainers.image.version":"1.2"}},
			"HostConfig":{"NetworkMode":"media_default","ExtraHosts":["Films.lan:192.0.2.7","host.docker.internal=host-gateway"],"PortBindings":{"80/tcp":[{"HostIp":"","HostPort":"8080"}],"70/tcp":[{"HostIp":"127.0.0.1","HostPort":"7070"}]}},
			"Mounts":[{"Type":"bind","Source":"/srv","Destination":"/data","Propagation":"rshared"}],
			"NetworkSettings":{"Networks":{"media_default":{"IPAddress":"172.18.0.2","IPAMConfig":{"IPv4Address":"172.18.0.2"},"Aliases":["movies"],"DNSNames":["films","movies","abc"]},"bridge":{"IPAddress":"172.17.0.2","IPAMConfig":null}},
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
		ID: "abc", Name: "films", Image: "example.org/films:1", ImageID: "sha256:1f", Version: "1.2",
		Restarts: 2,
		Args:     []string{"mount", "films:"},
		State: docker.State{
			ExitCode: 137, StartedAt: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC), FinishedAt: time.Date(2026, 12, 21, 21, 14, 3, 5e8, time.UTC),
			Health: docker.Health{Status: docker.Unhealthy},
		},
		Mounts: []docker.Mount{{Source: "/srv", Destination: "/data", Propagation: "rshared"}},
		Networks: []docker.Network{
			{Name: "bridge", Address: "172.17.0.2"},
			{Name: "media_default", Driver: "bridge", Address: "172.18.0.2", Fixed: "172.18.0.2", Names: []string{"abc", "films", "movies"}},
		},
		Compose:    &docker.Compose{Project: "media", Service: "films", Dir: "/srv/media", Files: []string{"/srv/media/a.yaml", "/srv/media/b.yaml"}, Hash: "c0"},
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

func TestNewest(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /images/sha256:1f/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"RepoDigests":["example.org/films@sha256:old","docker.io/library/other@sha256:new"]}`))
	})
	newest := "sha256:new"
	mux.HandleFunc("GET /distribution/example.org/films:latest/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Descriptor":{"digest":"` + newest + `"}}`))
	})
	client := docker.New(serve(t, mux))
	digest, have, err := client.Newest(t.Context(), "example.org/films:latest", "sha256:1f")
	if err != nil || digest != "sha256:new" || have {
		t.Errorf("a new one: %q, %v, %v", digest, have, err)
	}
	newest = "sha256:old"
	if _, have, err := client.Newest(t.Context(), "example.org/films:latest", "sha256:1f"); err != nil || !have {
		t.Errorf("the same one: %v, %v", have, err)
	}
	if _, _, err := client.Newest(t.Context(), "example.org/films/../../containers", "sha256:1f"); err == nil {
		t.Error("asked Docker about something that isn't an image")
	}
}

// Compose repeats a line that it can't read, and the line can hold a password.
func TestVersion(t *testing.T) {
	const label = "org.opencontainers.image."
	mux := http.NewServeMux()
	for path, labels := range map[string]string{
		"/images/example.org/films@sha256:1f/json": `{"` + label + `version":"1.2"}`,
		// The image says nothing itself. These are from the Linux under it.
		"/images/example.org/shows:1/json": `{"` + label + `ref.name":"ubuntu","` + label + `version":"24.04"}`,
		"/images/example.org/plain:1/json": `null`,
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"Config":{"Labels":` + labels + `}}`))
		})
	}
	client := docker.New(serve(t, mux))
	for image, want := range map[string]string{"example.org/films@sha256:1f": "1.2", "example.org/shows:1": "", "example.org/plain:1": "", "example.org/not-here:1": ""} {
		if got := client.Version(t.Context(), image); got != want {
			t.Errorf("%s has version %q, want %q", image, got, want)
		}
	}
}

func TestTailHidesWhatComposeRepeats(t *testing.T) {
	for _, said := range []string{
		`failed to read /srv/vpn.env: line 2: unexpected character "/" in variable name "secret/word"`,
		`failed to read /srv/vpn.env: line 2: unterminated quoted value 'secret`,
		`invalid template: "secret${"`,
	} {
		if got := docker.Tail(said); strings.Contains(got, "secret") || !strings.Contains(got, "Croft hides the rest") {
			t.Errorf("got %q", got)
		}
	}
	if got := docker.Tail("port 80 is taken"); got != "port 80 is taken" {
		t.Errorf("got %q", got)
	}
}
