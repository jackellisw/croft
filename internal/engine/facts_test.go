package engine_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestFacts(t *testing.T) {
	running := onNetwork("fetcher", "media")
	running["Config"] = map[string]any{"Image": "example.org/test/fetcher:1.2@sha256:0123", "Env": []string{"FETCHER_KEY=correct-horse", "OTHER=private"}}
	running["Mounts"] = []map[string]any{
		{"Source": "/srv/mnt", "Destination": "/data", "RW": true},
		{"Type": "volume", "Name": "settings", "Source": "/var/lib/docker/volumes/settings/_data", "Destination": "/config"},
	}
	stopped := onNetwork("asker", "media")
	stopped["State"] = map[string]any{"Running": false, "ExitCode": 137, "FinishedAt": "2026-12-21T21:14:00Z"}
	d := &stack{containers: []map[string]any{running, stopped, onNetwork("stranger", "media")}, logs: frame(1, "I use correct-horse\n")}
	cfg := engine.Config{Packs: []pack.Pack{parse(t, fetcherPackAt("80")), parse(t, strings.NewReplacer("PORT", "81", "HOW", "url: url").Replace(askerPack))}, Docker: docker.New(d.serveDocker(t)), HostMounts: noMounts}
	got, err := engine.FactsOf(t.Context(), cfg, []string{"fetcher", "stranger", "asker"}, 20)
	if err != nil || len(got.Apps) != 2 {
		t.Fatalf("got %+v and %v, want the two apps that Croft knows", got.Apps, err)
	}
	want := engine.Fact{
		Container: "fetcher", Image: "example.org/test/fetcher:1.2", State: "running", Networks: []string{"media"},
		Folders: []engine.Seen{{Here: "volume settings", Inside: "/config", ReadOnly: true}, {Here: "/srv/mnt", Inside: "/data"}},
		Log:     []string{"I use [hidden]"},
	}
	if !reflect.DeepEqual(got.Apps[0], want) {
		t.Errorf("got  %+v\nwant %+v", got.Apps[0], want)
	}
	if state := got.Apps[1].State; state != "stopped at 2026-12-21 21:14:00 with exit code 137" {
		t.Errorf("the app that stopped is %q", state)
	}
	if text := got.Hide.Text("correct-horse"); text != "[hidden]" {
		t.Errorf("another text still has the key: %q", text)
	}
}
