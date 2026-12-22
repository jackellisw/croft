package packs_test

import (
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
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

// Somebody has a stack, and wants to try a second media server beside the first.
func TestTrySecondServer(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	read := func(apps string) setup.Stack {
		t.Helper()
		s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+apps+"]\n"), all)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	text, err := read("jellyfin").Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(text, all)
	if err != nil {
		t.Fatal(err)
	}
	work, err := read("emby, jellyfin").Work(&old, setup.Now{Containers: map[string]bool{"croft-jellyfin": true}, Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]struct {
			Ports   []string `yaml:"ports"`
			Volumes []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	for _, step := range work.Steps {
		if step.File != nil {
			if err := yaml.Load([]byte(step.File.Text), &file); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Both use port 8096. The one that people use already keeps it.
	first, second := file.Services["jellyfin"], file.Services["emby"]
	if !slices.Equal(first.Ports, []string{"8096:8096"}) || !slices.Equal(second.Ports, []string{"8097:8096"}) {
		t.Errorf("Jellyfin has %q, and Emby %q", first.Ports, second.Ports)
	}
	for _, server := range file.Services {
		if !slices.Contains(server.Volumes, "/srv/media/data/library:/data/library:ro") {
			t.Errorf("a server has %q", server.Volumes)
		}
	}
	if len(work.Finish) != 1 || !strings.Contains(work.Finish[0], "Open Emby at http://localhost:8097 ") {
		t.Errorf("left to do: %q", work.Finish)
	}
}

// A new stack that streams films from usenet, and saves none.
func TestNewStreamingStack(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte(`
format: 1
folder: /srv/media
user: "1000:1000"
timezone: Europe/London
apps: [seerr, sonarr, radarr, prowlarr, infinidysk-v2, jellyfin]
`), all)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	clients := map[string]string{}
	for _, step := range work.Steps {
		if step.Do == engine.Add && step.Entry.KeyOf == "croft-infinidysk-v2" {
			clients[strings.TrimPrefix(step.Container, "croft-")] = string(step.Entry.Body)
		}
	}
	for app, category := range map[string]string{"radarr": `{"name":"movieCategory","value":"movies"}`, "sonarr": `{"name":"tvCategory","value":"tv"}`} {
		for _, want := range []string{`"value":"infinidysk-v2"`, `"value":3000`, `"value":"{peer.key}"`, category} {
			if !strings.Contains(clients[app], want) {
				t.Errorf("%s gets the download client %s, without %s", app, clients[app], want)
			}
		}
	}
	if !slices.ContainsFunc(work.Finish, func(say string) bool {
		return strings.HasPrefix(say, "Open InfiniDysk at http://localhost:3000 to make your account")
	}) {
		t.Errorf("finish: %q", work.Finish)
	}
	data, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  # InfiniDysk needs these to mount its films as a folder.",
		"INFINIDYSK__MOUNT__DIR: /data/streams/infinidysk\n",
		"- apparmor:unconfined\n",
		"- /srv/media/data/streams:/data/streams:rshared\n",
		"- /srv/media/data:/data:rslave\n",
		"- /srv/media/data/streams:/data/streams:ro,rslave\n",
		`- "127.0.0.1:3000:3000"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%q isn't in\n%s", want, data)
		}
	}
}

// Sonarr and Radarr follow only the clients that they have and that are switched on.
// So the entry has to stay, or what SABnzbd still downloads never gets into the library.
func TestNoNewDownloads(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	read := func(more string) setup.Stack {
		t.Helper()
		s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: [sonarr, radarr, prowlarr, sabnzbd, qbittorrent]\n"+more), all)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	text, err := read("").Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(text, all)
	if err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Containers: map[string]bool{"croft-sonarr": true, "croft-radarr": true, "croft-prowlarr": true, "croft-sabnzbd": true, "croft-qbittorrent": true}, Used: func(string) bool { return false }}
	work, err := read("no_new_downloads: [sabnzbd]\n").Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	var held []string
	for _, step := range work.Steps {
		if step.Do == engine.Remove {
			t.Errorf("Croft would do this: %s", step.Say())
		}
		if step.Do != engine.Hold {
			continue
		}
		held = append(held, step.Container)
		if tag := step.Entry.Hold; string(tag.Body) != `{"label":"croft-no-new-downloads"}` || tag.Post != "/api/v3/tag" || tag.List != "/api/v3/tag" || tag.At != "tags" {
			t.Errorf("%s gets %+v", step.Container, tag)
		}
	}
	if !slices.Equal(held, []string{"croft-sonarr", "croft-radarr"}) {
		t.Errorf("Croft tells only %q", held)
	}
}

// The page suggests one app for each job, and one for each way to get films. It
// asks once which app handles torrents, whether that streams them or saves them.
func TestOneUsualApp(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	usual := map[string][]string{}
	for _, p := range all {
		if !p.Starts() || p.Run.Choice == nil {
			continue
		}
		way := string(p.Job)
		if p.Job == pack.DownloadClient {
			way = strings.TrimSuffix(strings.TrimSuffix(string(p.Source), "-streamed"), "-downloaded")
			if p.Source == pack.Debrid {
				way = string(pack.Torrents)
			}
		}
		if usual[way] = append(usual[way], ""); p.Run.Choice.Usual {
			usual[way][0] += p.ID + " "
		}
	}
	for way, ids := range usual {
		if len(strings.Fields(ids[0])) != 1 {
			t.Errorf("for %s, the page suggests %q", way, ids[0])
		}
	}
	for _, way := range []string{"media-server", "music-server", "book-server", "book-manager", "usenet", "torrents", "vpn"} {
		if usual[way] == nil {
			t.Errorf("the page has nothing to choose for %s", way)
		}
	}
}

// A person can want music or books without films, and several apps to read in.
func TestStacksWithoutFilms(t *testing.T) {
	for apps, keeps := range map[string]string{
		"navidrome, lidarr, prowlarr, sabnzbd":                          "for music",
		"jellyfin, lidarr, prowlarr, infinidysk-v2":                     "for films, TV and music",
		"audiobookshelf, kavita, komga":                                 "for books",
		"audiobookshelf, bindery, prowlarr, qbittorrent, gluetun":       "for books",
		"calibre-web, calibre-web-automated":                            "for books",
		"navidrome, lidarr, audiobookshelf, bindery, prowlarr, sabnzbd": "for music and books",
	} {
		t.Run(apps, func(t *testing.T) {
			s, _ := readerStack(t, apps)
			if _, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }}); err != nil {
				t.Fatal(err)
			}
			sum, err := s.Summary()
			if err != nil {
				t.Fatal(err)
			}
			if got := sum.Folders[0].Say; got != keeps {
				t.Errorf("the library is %q, want %q", got, keeps)
			}
			ports := map[int]string{}
			for _, p := range sum.Ports {
				if other := ports[p.Port]; other != "" {
					t.Errorf("%s and %s both have port %d", other, p.App, p.Port)
				}
				ports[p.Port] = p.App
			}
		})
	}
}
