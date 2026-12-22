package setup_test

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

func made(id, job, more string) string {
	return "format: 1\nid: " + id + "\nname: " + strings.ToUpper(id[:1]) + id[1:] + "\njob: " + job + "\nrecognise: {images: [test/" + id + "]}\n" + more
}

func run(image, more string) string {
	return "run:\n  image: example.org/" + image + "\n  version: \"1\"\n  digest: sha256:" + strings.Repeat("0", 64) + "\n" + more
}

const api = `api: {port: web, header: X-Key, value: "{key}", ask: Paste a key.}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: It answers., broken: It isn't answering.}
`

var (
	keeper = made("keeper", "film-manager", run("keeper", "  user_env: [PUID, PGID]\n  ports: {web: 7000}\n  folders: {config: /config}\n")+
		"needs:\n  - {job: download-client, many: true}\n  - {folder: library, access: write}\n  - {folder: downloads, access: write, optional: true}\n  - {folder: streams, access: read, optional: true}\n"+api)
	loader = made("loader", "download-client", "source: usenet-downloaded\n"+run("loader", "  user_env: [PUID, PGID]\n  ports: {web: 8080}\n  folders: {config: /config}\n")+
		"needs:\n  - {folder: downloads, access: write}\n"+api)
	sharer = made("sharer", "download-client", "source: torrents\n"+run("sharer", "  user_env: [PUID, PGID]\n  ports: {web: 8080}\n  folders: {config: /config}\n  port_env: WEB_PORT\n")+
		"needs:\n  - {folder: downloads, access: write}\n  - {job: vpn, network: true, optional: true, why: A VPN hides you.}\n"+api)
	player = made("player", "media-server", run("player", "  ports: {web: 8096}\n  folders: {config: /config, cache: /cache}\n  any_user: true\n")+
		"needs:\n  - {folder: library, access: read}\n  - {folder: streams, access: read, optional: true}\n"+api)
	tunnel = made("tunnel", "vpn", run("tunnel", "  ports: {web: 8000}\n  folders: {config: /tunnel}\n  details: Ask your provider.\n  permissions: {capabilities: [NET_ADMIN], devices: [/dev/net/tun], why: Tunnel changes the network.}\n")+
		strings.Replace(api, "exists: true}", "exists: true}, healthy: true", 1))
	mounter  = made("mounter", "stream-mount", "provides: [streams]\n"+run("mounter", "  folders: {config: /config}\n"))
	streamer = made("streamer", "download-client", "source: usenet-streamed\n"+run("streamer", "  ports: {web: 3000}\n  folders: {config: /config}\n")+
		"needs:\n  - {folder: streams, access: read}\n"+api)
	watcher = made("watcher", "stream-mount", "provides: [streams]\n")
)

func packs(t *testing.T) []pack.Pack {
	t.Helper()
	var all []pack.Pack
	for _, text := range []string{keeper, loader, mounter, player, sharer, streamer, tunnel, watcher} {
		p, err := pack.Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
	}
	return all
}

func wanted(apps, more string) string {
	return "format: 1\nfolder: /srv/media\nuser: \"1000:1001\"\ntimezone: Europe/London\napps: [" + apps + "]\n" + more
}

// The whole file, so that a person can read here what Croft writes.
func TestCompose(t *testing.T) {
	s, err := setup.Read([]byte(wanted("player, keeper, loader, sharer, tunnel, mounter", "")), packs(t))
	if err != nil {
		t.Fatal(err)
	}
	if notes := s.Notes(); len(notes) != 1 || notes[0] != "Ask your provider. Put them in /srv/media/tunnel.env, one NAME=value on each line." {
		t.Errorf("notes: %q", notes)
	}
	got, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("Croft wrote\n%s\nwant testdata/compose.yaml", got)
	}
}

func TestComposeDetails(t *testing.T) {
	type service struct {
		Ports       []string          `yaml:"ports"`
		Volumes     []string          `yaml:"volumes"`
		Environment map[string]string `yaml:"environment"`
		NetworkMode string            `yaml:"network_mode"`
	}
	services := func(t *testing.T, text string) map[string]service {
		t.Helper()
		s, err := setup.Read([]byte(text), packs(t))
		if err != nil {
			t.Fatal(err)
		}
		data, err := s.Compose()
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			Services map[string]service `yaml:"services"`
		}
		if err := yaml.Load(data, &file); err != nil {
			t.Fatal(err)
		}
		return file.Services
	}
	t.Run("without a VPN, the torrent app has its own network", func(t *testing.T) {
		if got := services(t, wanted("sharer", ""))["sharer"]; got.NetworkMode != "" || len(got.Ports) != 1 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("Croft says so when torrents go without a VPN", func(t *testing.T) {
		s, err := setup.Read([]byte(wanted("sharer", "")), packs(t))
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Notes(); len(got) != 1 || got[0] != "Sharer doesn't go through a VPN. A VPN hides you." {
			t.Errorf("got %q", got)
		}
	})
	t.Run("without a mount, nothing shares its folder", func(t *testing.T) {
		if got := services(t, wanted("player", ""))["player"]; strings.Contains(strings.Join(got.Volumes, " "), "streams") {
			t.Errorf("got %q", got.Volumes)
		}
	})
	t.Run("the user says what others can open", func(t *testing.T) {
		got := services(t, wanted("player, loader", "open: [loader]"))
		if got["player"].Ports[0] != "127.0.0.1:8096:8096" || got["loader"].Ports[0] != "8080:8080" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("nothing is open", func(t *testing.T) {
		if got := services(t, wanted("player", "open: []"))["player"]; got.Ports[0] != "127.0.0.1:8096:8096" {
			t.Errorf("got %+v", got)
		}
	})
}

func TestReadSaysWhatIsWrong(t *testing.T) {
	for name, tt := range map[string]struct{ text, want string }{
		"nothing":              {"{}", "format must be 1"},
		"a typo":               {wanted("player", "aps: []"), "aps"},
		"not a full path":      {strings.Replace(wanted("player", ""), "/srv/media", "media", 1), "folder must be a full path"},
		"a path with a colon":  {strings.Replace(wanted("player", ""), "/srv/media", `"/srv/a:b"`, 1), "folder must be a full path"},
		"a path with a dollar": {strings.Replace(wanted("player", ""), "/srv/media", "/srv/$HOME", 1), "folder must be a full path"},
		"a path that climbs":   {strings.Replace(wanted("player", ""), "/srv/media", "/srv/../etc", 1), "folder must be a full path"},
		"root":                 {strings.Replace(wanted("player", ""), "1000:1001", "0:0", 1), "ordinary user"},
		"a name for a user":    {strings.Replace(wanted("player", ""), "1000:1001", "me:me", 1), "ordinary user"},
		"no such time zone":    {strings.Replace(wanted("player", ""), "Europe/London", "Mars/Base", 1), "timezone must be"},
		"no apps":              {wanted("", ""), "apps is empty"},
		"an unknown app":       {wanted("nobody", ""), `doesn't know the app "nobody". It can start keeper, loader,`},
		"an app twice":         {wanted("player, player", ""), "player is in the list twice"},
		"only checked":         {wanted("watcher", ""), "Croft can check Watcher, but it can't start it yet"},
		"nothing to fetch":     {wanted("keeper", ""), "Keeper needs one of these apps: loader, sharer, streamer"},
		"no mount":             {wanted("streamer", ""), "Streamer needs an app that provides a mount"},
		"open isn't in apps":   {wanted("player", "open: [loader]"), `open names "loader", which isn't in apps`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := setup.Read([]byte(tt.text), packs(t))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}
