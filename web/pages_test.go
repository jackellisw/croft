package web_test

// The answers behind the pages, from the real packs and a stack that exists
// only in this file.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/appkey"
	changes "github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/pages"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

type object = map[string]any

const data = "/srv/media/data"

// home is a stack with a source on disk and one behind a mount.
var home = []struct{ name, image, folders string }{
	{"bazarr", "lscr.io/linuxserver/bazarr:latest", data + "/library:/library"},
	{"infinidysk", "ghcr.io/infinidysk/infinidysk:latest", ""},
	{"jellyfin", "lscr.io/linuxserver/jellyfin:latest", data + "/library:/library " + data + "/streams:/streams:rslave"},
	{"prowlarr", "lscr.io/linuxserver/prowlarr:latest", ""},
	{"radarr", "lscr.io/linuxserver/radarr:latest", data + ":/data:rslave"},
	{"rclone", "rclone/rclone:latest", data + "/streams:/streams:rshared"},
	{"sabnzbd", "lscr.io/linuxserver/sabnzbd:latest", data + "/downloads:/downloads"},
	{"seerr", "ghcr.io/seerr-team/seerr:latest", "/srv/media/settings/seerr:/app/config"},
	{"sonarr", "lscr.io/linuxserver/sonarr:latest", data + ":/data:rslave"},
	{"homepage", "example.org/homepage:latest", ""},
}

// containers describes home the way that Docker does.
func containers() []object {
	var list []object
	for _, h := range home {
		mounts := []object{{"Source": "/srv/media/settings/" + h.name, "Destination": "/config", "RW": true}}
		for _, share := range strings.Fields(h.folders) {
			parts := append(strings.Split(share, ":"), "")
			mounts = append(mounts, object{"Source": parts[0], "Destination": parts[1], "Propagation": parts[2], "RW": true})
		}
		c := object{
			"Id": h.name, "Name": "/" + h.name, "State": object{"Running": true}, "Config": object{"Image": h.image},
			"HostConfig": object{"NetworkMode": "media"}, "Mounts": mounts,
			"NetworkSettings": object{"Networks": object{"media": object{"IPAddress": "127.0.0.1"}}},
		}
		if h.name == "rclone" {
			c["Args"] = []string{"mount", "usenet:", "/streams/usenet"}
		}
		list = append(list, c)
	}
	return list
}

// configure connects the engine to home. answers has a server for each app that
// answers, by pack. The others don't.
func configure(t *testing.T, answers map[string]http.HandlerFunc) engine.Config {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].Run == nil || all[i].API == nil {
			continue
		}
		port := 1 // This machine can run a real stack, with every app on its usual port.
		if h := answers[all[i].ID]; h != nil {
			server := httptest.NewServer(h)
			t.Cleanup(server.Close)
			port = server.Listener.Addr().(*net.TCPAddr).Port
		}
		all[i].Run.Ports = map[string]int{all[i].API.Port: port}
	}
	return engine.Config{
		Packs: all, Docker: docker.New(serveDocker(t, containers())),
		HostMounts: func() ([]mounts.Entry, error) {
			return []mounts.Entry{
				{Path: "/srv/media", Type: "ext4", Device: "8:1"},
				{Path: data + "/streams/usenet", Type: "fuse.rclone", Device: "0:91"},
			}, nil
		},
		ReadKey: func(_ context.Context, root, _ string, source pack.KeySource) (string, appkey.State) {
			// The port is the usual one, and one app keeps its key where Croft can't read it.
			if strings.Contains(source.At, "ort") || filepath.Base(root) == "infinidysk" {
				return "", appkey.Missing
			}
			return "a-key-for-" + filepath.Base(root), appkey.Found
		},
	}
}

func serveDocker(t *testing.T, list []object) string {
	t.Helper()
	mux := http.NewServeMux()
	say := func(body any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(body) }
	}
	mux.HandleFunc("GET /containers/json", say(list))
	mux.HandleFunc("GET /networks", say([]object{}))
	for _, c := range list {
		mux.HandleFunc("GET /containers/"+c["Id"].(string)+"/json", say(c))
	}
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(mux)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	return socket
}

func TestActivityAnswer(t *testing.T) {
	cfg := configure(t, nil)
	now := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	var entries []history.Entry
	add := func(at string, p changes.Plan, result history.Result, step int, say string) {
		t.Helper()
		started, err := time.Parse(time.RFC3339, at)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		e := history.Entry{ID: int64(len(entries) + 1), Title: p.Title, Plan: plan, Started: started, Result: result, Step: step, Say: say}
		entries = append([]history.Entry{e}, entries...)
	}
	fix := func(problem, wrong, say string, steps ...engine.Step) changes.Plan {
		p, _ := changes.For(engine.Result{ID: problem, Say: wrong, Fix: &engine.Fix{Say: say, Steps: steps}})
		return p
	}
	built := newStack(t)
	add("2026-12-19T18:05:00Z", built, history.Worked, len(built.Steps), built.Done)
	add("2026-12-20T10:20:00Z", fix("rclone/running", "The mount died because rclone stopped.", "Clear the dead mount, then start rclone again.", steps...),
		history.Failed, 1, `Step 2 of 2 didn't work. docker said "no such image".`)
	add("2026-12-20T21:03:00Z", updateOf("bazarr", "Bazarr"), history.Undone, 6, "Afterwards, something that worked was broken. Bazarr isn't answering. Croft put back how it was.")
	add("2026-12-21T08:15:00Z", fix("jellyfin/sees-mount@rclone", "Jellyfin can't see the mount, although this machine can.", "Restart it, so that it picks up the mount.",
		engine.Step{Do: engine.Restart, Container: "jellyfin"}), history.Worked, 1, "Fixed.")
	add("2026-12-21T20:42:00Z", updateOf("sonarr", "Sonarr"), history.Worked, 6, "Updated.")

	p := pages.Pages{
		Configure: func() (engine.Config, error) { return cfg, nil },
		Events:    func(context.Context) ([]api.Event, error) { return desk.Events(entries, false, now), nil },
	}
	answer, err := p.Activity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "activity", answer)
}

func TestCatalogAnswer(t *testing.T) {
	cfg := configure(t, nil)
	answer, err := pages.Pages{Configure: func() (engine.Config, error) { return cfg, nil }}.Catalog(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "catalog", answer)
}

func TestStorageAnswer(t *testing.T) {
	cfg := configure(t, nil)
	cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
	cfg.Space = func(context.Context, string) (mounts.Space, mounts.State) {
		return mounts.Space{Free: 5.6e12, Total: 14.3e12}, mounts.Live
	}
	answer, err := pages.Pages{Configure: func() (engine.Config, error) { return cfg, nil }}.Storage(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	compare(t, "storage", answer)
}

func TestSettingsAnswer(t *testing.T) {
	cfg := configure(t, map[string]http.HandlerFunc{
		"sonarr": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) },
	})
	cfg.Keys = map[string]string{"infinidysk": "a-key-that-was-typed"}
	answer, err := pages.Pages{
		Configure:   func() (engine.Config, error) { return cfg, nil },
		HasPassword: func() (bool, error) { return true, nil },
	}.Settings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf("%+v", answer); strings.Contains(text, "a-key") {
		t.Errorf("the settings hold a key: %s", text)
	}
	compare(t, "settings", answer)
}

// newStack is the plan for a stack of a few apps.
func newStack(t *testing.T) changes.Plan {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: []string{"jellyfin", "seerr", "radarr", "prowlarr", "sabnzbd"}}, all)
	if err != nil {
		t.Fatal(err)
	}
	work, err := stack.Work(nil, setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }})
	if err != nil {
		t.Fatal(err)
	}
	return changes.Build(changes.Plan{Title: work.Title, Say: work.Say, Steps: work.Steps, Undo: work.Undo, Done: work.Done})
}

// updateOf is the plan for an update, with the steps that the engine plans.
func updateOf(container, app string) changes.Plan {
	compose := &docker.Compose{Project: "media", Service: container, Dir: "/srv/media", Files: []string{"/srv/media/compose.yaml"}}
	image, copies := "lscr.io/linuxserver/"+container, "/home/sam/.local/state/croft/copies/"+container+"/1/1"
	step := func(do engine.Action, more engine.Step) engine.Step {
		more.Do, more.Container = do, container
		return more
	}
	on := engine.Step{Compose: compose, Services: []string{container}}
	folder := engine.Step{Image: "sha256:1f2e", From: engine.Folder{Path: "/srv/media/settings/" + container}, To: engine.Folder{Path: copies}}
	return changes.Update(engine.Update{
		Container: container, App: app, Newest: "sha256:3d4c", Affects: []string{container},
		Steps: []engine.Step{
			step(engine.Pull, engine.Step{Image: image + "@sha256:3d4c"}), step(engine.Measure, folder), step(engine.ComposeStop, on), step(engine.Copy, folder),
			step(engine.Tag, engine.Step{Image: image + "@sha256:3d4c", Ref: image + ":latest"}), step(engine.ComposeUp, on),
		},
		Back: []engine.Return{{Step: step(engine.ComposeUp, on), From: 6}},
	}, false)
}
