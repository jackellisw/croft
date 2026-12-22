package web_test

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	changes "github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// A tunedHome is a stack whose apps show their speed settings.
type tunedHome struct {
	preset    string
	readAhead int
	// pictures means that the media server reads whole films to make pictures.
	pictures bool
	// silent means that the media server doesn't answer, and locked that somebody
	// set the streamer in the Compose file, and that there is no media server.
	silent, locked bool
}

func (h tunedHome) speeds(t *testing.T) engine.Speeds {
	t.Helper()
	own := object{"preset": h.preset}
	for _, name := range []string{"read_ahead_mb", "memory_cache_enabled", "memory_cache_mb", "read_ahead_memory_mb", "fuse_max_readahead_kb", "fuse_max_background"} {
		own[name] = nil
	}
	if h.readAhead > 0 {
		own["read_ahead_mb"] = h.readAhead
	}
	locked := []string{}
	if h.locked {
		locked = []string{"performance.preset", "performance.read_ahead_mb", "providers"}
	}
	provider := object{"id": "1f", "name": "Main", "hostname": "news.example.com", "enabled": true, "max_connections": 10}
	answers := map[string]http.HandlerFunc{
		"infinidysk-v2": serve(map[string]any{"/api/v1/settings": object{"settings": object{"performance": own, "providers": []object{provider}}, "locked": locked, "revision": "7"}}),
		"jellyfin": serve(map[string]any{"/Library/VirtualFolders": []object{{"Name": "Films", "ItemId": "a1", "LibraryOptions": object{
			"EnableChapterImageExtraction": h.pictures, "EnableTrickplayImageExtraction": h.pictures,
		}}}}),
	}
	if h.silent {
		delete(answers, "jellyfin")
	}
	var list []object
	for _, c := range containers(home) {
		config := c["Config"].(object)
		switch c["Name"] {
		case "/infinidysk":
			config["Image"], config["Env"] = "ghcr.io/infinidysk/infinidysk-next:latest", []string{"INFINIDYSK__AUTH__API_KEY=a-key"}
		case "/rclone":
			c["Args"] = []string{"mount", "usenet:", "/streams/usenet", "--vfs-read-ahead=128M", "--vfs-cache-max-size=20G", "--vfs-cache-min-free-space=20G"}
		case "/jellyfin":
			if h.locked {
				continue
			}
		case "/sabnzbd":
			continue
		}
		list = append(list, c)
	}
	cfg := configureFor(t, list, answers)
	cfg.Keys = map[string]string{"jellyfin": "a-key-that-was-typed"}
	found, err := engine.SpeedsOf(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// The plans to change a speed setting, and to use more connections.
func TestSpeedPlans(t *testing.T) {
	speeds := tunedHome{preset: "balanced", readAhead: 256, pictures: true}.speeds(t)
	report := stack()
	for i, a := range report.Apps {
		if a.Container == "infinidysk" {
			report.Apps[i].Restart = []engine.Step{{Do: engine.Restart, Container: a.Container}}
		}
	}
	faster, err := changes.Speed(report, speeds, pack.Fastest)
	if err != nil {
		t.Fatal(err)
	}
	more, err := changes.Connections(speeds, "news.example.com", 50)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 21, 31, 0, 0, time.UTC)
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	for name, p := range map[string]changes.Plan{"plan-speed": faster, "plan-connections": more} {
		d := &desk.Desk{
			Password: password, Life: t.Context(), Now: func() time.Time { return at },
			Make: func(context.Context, api.Ask) (desk.Work, error) {
				return desk.Work{Plan: p, Title: p.Title, Why: p.Say}, nil
			},
		}
		kind := api.KindPace
		if name == "plan-connections" {
			kind = api.KindConnections
		}
		plan, err := d.Plan(t.Context(), api.Ask{Kind: kind})
		if err != nil {
			t.Fatal(err)
		}
		compare(t, name, plan)
	}
}
