package packs_test

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A new stack with torrents and downloaded usenet, from the real packs.
func TestNewStack(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte(`
format: 1
folder: /srv/media
user: "1000:1000"
timezone: Europe/London
apps: [seerr, sonarr, radarr, prowlarr, sabnzbd, qbittorrent, gluetun, jellyfin]
`), all)
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]struct {
			Ports       []string          `yaml:"ports"`
			Volumes     []string          `yaml:"volumes"`
			CapAdd      []string          `yaml:"cap_add"`
			Environment map[string]string `yaml:"environment"`
			NetworkMode string            `yaml:"network_mode"`
		} `yaml:"services"`
	}
	if err := yaml.Load(data, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Services) != 8 {
		t.Errorf("got %d apps, want 8", len(file.Services))
	}
	// One share holds the downloads and the library, or Radarr couldn't link files.
	if got := file.Services["radarr"].Volumes; !slices.Contains(got, "/srv/media/data:/data") {
		t.Errorf("Radarr has %q", got)
	}
	// SABnzbd and qBittorrent both want port 8080, and qBittorrent's must match on both sides.
	torrents, vpn := file.Services["qbittorrent"], file.Services["gluetun"]
	if torrents.NetworkMode != "service:gluetun" || len(torrents.Ports) != 0 || torrents.Environment["WEBUI_PORT"] != "8081" || !slices.Contains(vpn.Ports, "127.0.0.1:8081:8081") {
		t.Errorf("qBittorrent is %+v, and Gluetun %+v", torrents, vpn)
	}
	for name, app := range file.Services {
		for _, port := range app.Ports {
			// Only the apps that people use are open to the rest of the network.
			if open := !strings.HasPrefix(port, "127.0.0.1:"); open != (name == "jellyfin" || name == "seerr") {
				t.Errorf("%s has port %s", name, port)
			}
		}
		if len(app.CapAdd) > 0 && name != "gluetun" {
			t.Errorf("%s gets the permission %q", name, app.CapAdd)
		}
	}
	if notes := s.Notes(); len(notes) != 1 || !strings.Contains(notes[0], "/srv/media/gluetun.env") {
		t.Errorf("notes: %q", notes)
	}
}
