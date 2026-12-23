package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

func appOf(t *testing.T, r engine.Report, container string) engine.App {
	t.Helper()
	i := slices.IndexFunc(r.Apps, func(a engine.App) bool { return a.Container == container })
	if i < 0 {
		t.Fatalf("there is no app in %s", container)
	}
	return r.Apps[i]
}

func TestVersion(t *testing.T) {
	const digest = "@sha256:0"
	for _, tt := range []struct{ tag, label, want string }{
		{":7.0.3.10918-ls331" + digest, "", "7.0.3.10918"},
		{":v3.5.2", "", "3.5.2"},
		{":version-4.0.17.2952", "", "4.0.17.2952"},
		{":12.4ubu2604-ls64", "", "12.4"},
		{":2.0.0-beta.3", "", "2.0.0-beta.3"},
		{":latest", "4.0.17.2952-ls300", "4.0.17.2952"},
		{":latest", "nightly", ""},
		{":17-alpine", "", "17"},
		{":4", "4.0.17", "4.0.17"},
		{":pr-1234", "", ""},
		{digest, "", ""},
		{"", "", ""},
	} {
		s := healthy()
		s.containers[0]["Config"] = map[string]any{
			"Image": "registry.example:5000/test/player" + tt.tag, "Labels": map[string]any{"org.opencontainers.image.version": tt.label},
		}
		if got := appOf(t, s.check(t), "films").Version; got != tt.want {
			t.Errorf("tag %q and label %q: version %q, want %q", tt.tag, tt.label, got, tt.want)
		}
	}
}

func TestFolders(t *testing.T) {
	s := healthy()
	s.links = nil
	s.answers["/newest"] = `{"items":[]}`
	s.containers[0]["Mounts"] = []map[string]any{
		{"Source": "/srv/mnt", "Destination": "/data", "Propagation": "rslave"},
		{"Source": "/srv/settings", "Destination": "/config"},
		{"Source": "/srv/my_home-videos", "Destination": "/library/home"},
		{"Source": "/srv/tv/", "Destination": "/library/tv"},
		{"Source": "/srv/tv", "Destination": "/again"},
		{"Source": "/etc/localtime", "Destination": "/etc/localtime"},
		{"Source": "/var/run/docker.sock", "Destination": "/var/run/docker.sock"},
		{"Source": "/var/lib/docker/volumes/cache/_data", "Name": "cache", "Destination": "/cache"},
		{"Source": "", "Destination": "/tmp"},
	}
	want := []engine.Shared{{Path: "/srv/mnt", What: "Streamed films"}, {Path: "/srv/my_home-videos", What: "My home videos"}, {Path: "/srv/settings", What: "Settings"}, {Path: "/srv/tv", What: "TV"}}
	if got := appOf(t, s.check(t), "films").Folders; !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestPagePort(t *testing.T) {
	s := sharing()
	r := s.check(t)
	if got := appOf(t, r, "sharer").Port; got != 0 {
		t.Errorf("nothing leads to its page, but Croft says port %d", got)
	}
	if got := appOf(t, r, "tunnel").Port; got != 0 {
		t.Errorf("a VPN has no page, but Croft says port %d", got)
	}
	s.forwarded = true // On the VPN's container, because that has the network.
	if got := appOf(t, s.check(t), "sharer"); got.Port == 0 || got.Everywhere || got.At != "127.0.0.2" {
		t.Errorf("a port at one address of this machine: %+v", got.About)
	}
	if got := appOf(t, healthy().check(t), "films"); got.Port == 0 || !got.Everywhere || got.At != "" || got.Pack != "player" || got.Group != pack.Watch {
		t.Errorf("an app in this machine's network: %+v", got.About)
	}
}

// restarts names the containers that a restart of one app restarts, in order.
func restarts(t *testing.T, r engine.Report, container string) (names []string, no string) {
	t.Helper()
	a := appOf(t, r, container)
	for _, step := range a.Restart {
		if step.Do != engine.Restart || step.ID == "" {
			t.Errorf("got the step %+v", step)
		}
		names = append(names, step.Container)
	}
	return names, string(a.NoRestart)
}

func TestRestartAlone(t *testing.T) {
	tests := []struct {
		name, container string
		fault           func(*stack)
		no              string
	}{
		{"a media server", "films", func(*stack) {}, ""},
		{"a mount that the others see again", "source", func(*stack) {}, ""},
		{"a mount that the player would lose", "source", func(s *stack) {
			s.containers[0]["Mounts"].([]map[string]any)[0]["Propagation"] = "rprivate"
		}, "Player would lose the streamed films"},
		{"a mount that an unknown container would lose", "source", func(s *stack) {
			s.containers = append(s.containers, container("theatre", "example.org/unknown", nil, "rprivate"))
		}, "container theatre would lose the streamed films"},
		{"a mount that a stopped container shares", "source", func(s *stack) {
			theatre := container("theatre", "example.org/unknown", nil, "rprivate")
			theatre["State"] = map[string]any{"Running": false}
			s.containers = append(s.containers, theatre)
		}, ""},
		{"a player whose mount is dead", "films", func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Dead }, "the mount of Provider doesn't work"},
		{"a mount that is stuck", "source", func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Stuck }, "doesn't work. Fix that first"},
		{"an app that stopped", "films", func(s *stack) { s.containers[0]["State"] = map[string]any{"Running": false} }, "isn't running"},
		{"an app that is paused", "films", func(s *stack) { s.containers[0]["State"] = map[string]any{"Running": true, "Paused": true} }, "isn't running"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := healthy()
			tt.fault(s)
			names, no := restarts(t, s.check(t), tt.container)
			if tt.no == "" && (no != "" || !slices.Equal(names, []string{tt.container})) || tt.no != "" && (len(names) > 0 || !strings.Contains(no, tt.no)) {
				t.Errorf("it restarts %q (%q), want a reason with %q", names, no, tt.no)
			}
		})
	}
}

// Every container in a VPN's network loses it when the VPN restarts.
func TestRestartVPN(t *testing.T) {
	s := sharing()
	stranger, idle := onNetwork("stranger", "media"), onNetwork("idle", "media")
	for _, c := range []map[string]any{stranger, idle} {
		c["HostConfig"], c["NetworkSettings"] = map[string]any{"NetworkMode": "container:tunnel"}, nil
	}
	idle["State"] = map[string]any{"Running": false}
	s.extra = []map[string]any{stranger, idle}
	r := s.check(t)
	if names, no := restarts(t, r, "tunnel"); no != "" || !slices.Equal(names, []string{"tunnel", "sharer", "stranger"}) {
		t.Errorf("a restart of the VPN restarts %q (%q)", names, no)
	}
	if names, no := restarts(t, r, "sharer"); no != "" || !slices.Equal(names, []string{"sharer"}) {
		t.Errorf("a restart of the app restarts %q (%q)", names, no)
	}
	s.tunnel["State"] = map[string]any{"Running": false}
	if names, no := restarts(t, s.check(t), "sharer"); len(names) > 0 || !strings.Contains(no, "network") {
		t.Errorf("the app has no network to start in, but Croft would restart %q (%q)", names, no)
	}
}

// Croft looks after one stack, but a restart can also hurt a container of another one.
func TestRestartBesideAnotherStack(t *testing.T) {
	in := func(project string, containers ...map[string]any) {
		for _, c := range containers {
			c["Labels"] = map[string]any{"com.docker.compose.project": project}
		}
	}
	s := sharing()
	stranger := onNetwork("stranger", "media")
	stranger["HostConfig"], stranger["NetworkSettings"] = map[string]any{"NetworkMode": "container:tunnel"}, nil
	in("mine", s.tunnel, s.sharer)
	in("other", stranger)
	s.extra, s.scope.Project = []map[string]any{stranger}, "mine"
	r := s.check(t)
	if names, no := restarts(t, r, "tunnel"); len(names) > 0 || !strings.Contains(no, "container stranger, which isn't in this stack, uses its network") {
		t.Errorf("a restart of the VPN restarts %q (%q)", names, no)
	}
	if names, no := restarts(t, r, "sharer"); no != "" || !slices.Equal(names, []string{"sharer"}) {
		t.Errorf("a restart of the app restarts %q (%q)", names, no)
	}

	m := healthy()
	in("mine", m.containers...)
	theatre := container("theatre", "example.org/unknown", nil, "rprivate")
	in("other", theatre)
	m.containers, m.scope.Project = append(m.containers, theatre), "mine"
	if names, no := restarts(t, m.check(t), "source"); len(names) > 0 || !strings.Contains(no, "container theatre would lose the streamed films") {
		t.Errorf("a restart of the mount restarts %q (%q)", names, no)
	}
}

func TestTopicsAndNotes(t *testing.T) {
	s := healthy()
	s.checks = `  - id: news
    after: [answers]
    call: info
    must: {at: name, exists: true}
    note: {only: [{at: name, is: player}], say: "{name} has news", minor: true}
    short: {note: Player has news}
    ok: Player has something to say about itself that takes a long sentence.
    broken: Player is quiet.
`
	r := s.check(t)
	if got := find(r, "films/news"); !got.Minor || got.Short != "Player has news" || !slices.Equal(got.Notes, []string{"player has news"}) {
		t.Errorf("got %+v", got)
	}
	for id, want := range map[string]pack.Topic{
		"films/running": pack.Running, "films/answers": pack.Running, "films/folders": pack.Storage, "films/plays": pack.Playback,
		"films/plays@source": pack.Playback, "source/mount": pack.Storage, "films/news": pack.Reports,
	} {
		if got := find(r, id).Topic; got != want {
			t.Errorf("%s is about %q, want %q", id, got, want)
		}
	}
	for _, res := range r.Results {
		if res.Topic == "" {
			t.Errorf("%s is about nothing", res.ID)
		}
	}
	s.key = ""
	if got := find(s.check(t), "films/folders"); !got.NeedsKey || got.Short != "Player needs an API key" {
		t.Errorf("without a key: %+v", got)
	}
}
