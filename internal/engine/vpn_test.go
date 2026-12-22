package engine_test

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const tunnelPack = `
format: 1
id: tunnel
name: Tunnel
job: vpn
recognise: {images: [test/tunnel]}
run:
  image: example.org/test/tunnel
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {control: 1}
api: {port: control, port_in: [{env: TUNNEL_AT}]}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: status, exists: true}, ok: Tunnel answers., broken: Tunnel isn't answering.}
  - {id: connected, after: [answers], call: info, must: {at: status, is: running}, healthy: true, down: true, ok: The VPN is up., broken: The VPN is down.}
`

const sharerPack = `
format: 1
id: sharer
name: Sharer
job: download-client
source: torrents
recognise: {images: [test/sharer]}
run:
  image: example.org/test/sharer
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
needs:
  - {job: vpn, network: true, optional: true, why: It hides your address.}
api: {port: web}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: Sharer answers., broken: Sharer isn't answering.}
  - {id: moving, after: [through-vpn, answers], call: info, must: {at: moving, is: true}, ok: It moves., broken: It doesn't move.}
`

// replaced is the ID of a container that is gone.
var replaced = strings.Repeat("0f", 32)

// A shared network is a VPN's container and an app inside its network.
type shared struct {
	status, health string
	listen         string // the VPN's setting for where it answers
	noAnswer       bool   // the app can't be reached
	forwarded      bool   // Docker has a port on this machine for the app, and accepts calls to it
	apart          bool   // calls to the app's own address get no answer at all
	tunnel, sharer map[string]any
	extra          []map[string]any
	scope          docker.Scope
}

func sharing() *shared {
	s := &shared{status: "running", health: "healthy", tunnel: onNetwork("tunnel", "media"), sharer: onNetwork("sharer", "media")}
	s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:tunnel"}
	s.sharer["NetworkSettings"] = nil
	s.started("2026-12-22T10:00:00Z", "2026-12-22T10:00:05Z")
	return s
}

func (s *shared) started(tunnel, sharer string) {
	s.tunnel["State"] = map[string]any{"Running": true, "StartedAt": tunnel}
	s.sharer["State"] = map[string]any{"Running": true, "StartedAt": sharer}
}

func (s *shared) check(t *testing.T) engine.Report {
	t.Helper()
	control := &stack{answers: map[string]string{"/info": `{"status":"` + s.status + `"}`}}
	app := &stack{answers: map[string]string{"/info": `{"name":"sharer","moving":true}`}, noApp: s.noAnswer}
	at := s.listen + ":" + control.serveApp(t)
	s.tunnel["Config"].(map[string]any)["Env"] = []string{"TUNNEL_AT=" + at}
	if state := s.tunnel["State"].(map[string]any); s.health != "" {
		state["Health"] = map[string]any{"Status": s.health}
	}
	appPort := app.serveApp(t)
	if s.forwarded {
		// It isn't the container's address, so Croft can tell the two apart.
		listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.2:0")
		if err != nil {
			t.Fatal(err)
		}
		docks := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
		_ = docks.Listener.Close()
		docks.Listener = listener
		docks.Start()
		t.Cleanup(docks.Close)
		_, outside, _ := net.SplitHostPort(listener.Addr().String())
		s.tunnel["NetworkSettings"].(map[string]any)["Ports"] = map[string]any{appPort + "/tcp": []any{map[string]any{"HostIp": "127.0.0.2", "HostPort": outside}}}
	}
	d := &stack{containers: append([]map[string]any{s.sharer, s.tunnel}, s.extra...)}
	report, err := engine.Check(t.Context(), engine.Config{
		Packs:      []pack.Pack{parse(t, tunnelPack), parse(t, strings.ReplaceAll(sharerPack, "PORT", appPort))},
		Docker:     docker.New(d.serveDocker(t)).Only(s.scope),
		HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
		Dial: func(ctx context.Context, address string) error {
			if s.apart && strings.HasSuffix(address, ":"+appPort) {
				return context.DeadlineExceeded
			}
			connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
			if err != nil {
				return err
			}
			return connection.Close()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestVPN(t *testing.T) {
	alone := func(s *shared) { s.sharer = onNetwork("sharer", "media") }
	tests := []struct {
		name   string
		change func(*shared)
		// want is what Croft says about the VPN, the shared network, the way through it, and an app's own check.
		connected, network, through, moving string
	}{
		{
			"everything works", func(*shared) {},
			"ok The VPN is up.", "ok Sharer uses Tunnel's network.", "ok Sharer uses Tunnel's network, and Tunnel says that its VPN works.", "ok It moves.",
		},
		{
			"switched off", func(s *shared) { s.status = "stopped" },
			"broken The VPN is down.", "ok Sharer uses Tunnel's network.", "blocked tunnel/connected", "blocked tunnel/connected",
		},
		{
			"it says it runs, but nothing gets through", func(s *shared) { s.health = "unhealthy" },
			"broken The VPN is down.", "ok Sharer uses Tunnel's network.", "blocked tunnel/connected", "blocked tunnel/connected",
		},
		{
			"still starting", func(s *shared) { s.health = "starting" },
			"unknown Croft can't tell yet whether Tunnel works.", "ok Sharer uses Tunnel's network.", "unknown Croft can't tell whether the VPN that Sharer uses works.", "ok It moves.",
		},
		{
			"no health test", func(s *shared) { s.health = "" },
			"unknown Croft can't tell whether Tunnel works.", "ok Sharer uses Tunnel's network.", "unknown Croft can't tell whether the VPN that Sharer uses works.", "ok It moves.",
		},
		{
			"it answers only itself", func(s *shared) { s.listen = "127.0.0.1" },
			"unknown Croft can't reach Tunnel to ask.", "ok Sharer uses Tunnel's network.", "unknown Croft can't tell whether the VPN that Sharer uses works.", "ok It moves.",
		},
		{
			"it answers only itself, and nothing gets through", func(s *shared) { s.listen, s.health = "127.0.0.1", "unhealthy" },
			"broken The VPN is down.", "ok Sharer uses Tunnel's network.", "blocked tunnel/connected", "blocked tunnel/connected",
		},
		{
			"the VPN's container stopped", func(s *shared) { s.tunnel["State"] = map[string]any{"ExitCode": 1} },
			"blocked tunnel/running", "blocked tunnel/running", "blocked tunnel/running", "blocked tunnel/running",
		},
		{
			"the VPN's container restarted alone, and Docker still forwards the app's port", func(s *shared) {
				s.started("2026-12-22T11:00:00Z", "2026-12-22T10:00:05Z")
				s.noAnswer, s.forwarded = true, true
			},
			"ok The VPN is up.", "broken Sharer lost its network when Tunnel restarted.", "blocked sharer/network", "blocked sharer/network",
		},
		{
			"the VPN's container restarted, and Croft can't look inside its network", func(s *shared) {
				s.started("2026-12-22T11:00:00Z", "2026-12-22T10:00:05Z")
				s.noAnswer, s.forwarded, s.apart = true, true, true
			},
			"ok The VPN is up.", "unknown Croft can't tell whether Sharer still has its network.", "unknown Croft can't tell whether the VPN that Sharer uses works.", "unknown Croft didn't get an answer from Sharer.",
		},
		{
			"the VPN's container restarted alone", func(s *shared) {
				s.started("2026-12-22T11:00:00Z", "2026-12-22T10:00:05Z")
				s.noAnswer = true
			},
			"ok The VPN is up.", "broken Sharer lost its network when Tunnel restarted.", "blocked sharer/network", "blocked sharer/network",
		},
		{
			"the VPN's container was replaced", func(s *shared) { s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:" + replaced} },
			"ok The VPN is up.", "broken Sharer uses the network of a container that no longer exists.", "blocked sharer/network", "blocked sharer/network",
		},
		{
			"no VPN", alone,
			"ok The VPN is up.", "", "skipped Sharer doesn't go through a VPN that Croft knows.", "ok It moves.",
		},
		{
			"a container that Croft doesn't know", func(s *shared) {
				s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:stranger"}
				s.extra = []map[string]any{onNetwork("stranger", "media")}
			},
			"ok The VPN is up.", "ok Sharer uses the network of container stranger.", "skipped Sharer doesn't go through a VPN that Croft knows.", "ok It moves.",
		},
		{
			"a container in a stack that Croft doesn't look after", func(s *shared) {
				s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:" + replaced}
				s.sharer["Labels"] = map[string]any{"com.docker.compose.project": "mine"}
				s.tunnel["Labels"] = s.sharer["Labels"]
				s.extra = []map[string]any{onNetwork("stranger", "media")}
				s.extra[0]["Id"] = replaced
				s.scope.Project = "mine"
			},
			"ok The VPN is up.", "", "skipped Sharer doesn't go through a VPN that Croft knows.", "unknown Croft can't reach Sharer to ask.",
		},
		{
			"a stopped container that Croft doesn't know", func(s *shared) {
				s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:stranger"}
				s.extra = []map[string]any{onNetwork("stranger", "media")}
				s.extra[0]["State"] = map[string]any{}
			},
			"ok The VPN is up.", "broken Sharer has no network because container stranger isn't running.", "blocked sharer/network", "blocked sharer/network",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sharing()
			tt.change(s)
			r := s.check(t)
			for id, want := range map[string]string{"tunnel/connected": tt.connected, "sharer/network": tt.network, "sharer/through-vpn": tt.through, "sharer/moving": tt.moving} {
				if got := brief(find(r, id)); got != want {
					t.Errorf("%s: got %q, want %q", id, got, want)
				}
			}
			for _, result := range r.Results {
				if strings.Contains(strings.ToLower(result.Say+result.Remark), "protected") {
					t.Errorf("Croft can't know that: %+v", result)
				}
			}
			if strings.Contains(tt.name, "stopped") || strings.Contains(tt.name, "off") {
				if n := len(r.Problems()); n != 1 {
					t.Errorf("one cause gave %d problems: %+v", n, r.Problems())
				}
			}
		})
	}
}

func TestWhatToDoAboutTheNetwork(t *testing.T) {
	s := sharing()
	s.started("2026-12-22T11:00:00Z", "2026-12-22T10:00:05Z")
	s.noAnswer = true
	got := find(s.check(t), "sharer/network")
	if !got.Down || got.Fix == nil || got.Fix.Command != "docker restart sharer" || len(got.Fix.Steps) != 1 || got.Fix.Steps[0].ID != "sharer" {
		t.Errorf("the VPN restarted alone: %+v %+v", got, got.Fix)
	}

	s = sharing()
	s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:" + replaced}
	if got := find(s.check(t), "sharer/network"); got.Fix == nil || got.Fix.Command != "" || got.Fix.Steps != nil || !strings.Contains(got.Fix.Say, "Compose") {
		t.Errorf("the VPN was replaced, so a restart can't work: %+v", got.Fix)
	}

	s = sharing()
	s.sharer["HostConfig"] = map[string]any{"NetworkMode": "container:stranger"}
	s.extra = []map[string]any{onNetwork("stranger", "media")}
	s.extra[0]["State"] = map[string]any{}
	if got := find(s.check(t), "sharer/network"); got.Fix == nil || got.Fix.Command != "docker start stranger && docker restart sharer" || len(got.Fix.Steps) != 2 {
		t.Errorf("a container that Croft doesn't know stopped: %+v", got.Fix)
	}

	s = sharing()
	s.health = "unhealthy"
	got = find(s.check(t), "tunnel/connected")
	if !got.Down || got.Fix == nil || !slices.Contains(got.Evidence, "The health test in container tunnel fails.") {
		t.Errorf("nothing gets through: %+v", got)
	}
	s.status, s.health = "stopped", "healthy"
	if got := find(s.check(t), "tunnel/connected"); !slices.Contains(got.Evidence, `Tunnel gives its status as "stopped".`) {
		t.Errorf("switched off: %+v", got)
	}

	s = sharing()
	s.sharer = onNetwork("sharer", "media")
	got = find(s.check(t), "sharer/through-vpn")
	if want := "It hides your address. If your VPN runs somewhere else, such as on your router, you can ignore this."; got.Remark != want {
		t.Errorf("remark %q, want %q", got.Remark, want)
	}
}
