package packs_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/internal/signin"
	"github.com/jackellisw/croft/packs"
)

func zurgStack(t *testing.T, apps string) (setup.Stack, error) {
	t.Helper()
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	return setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+apps+"]\n"), all)
}

// Nobody has run the stack that this describes. It follows Zurg's public pages.
func TestNewStackWithZurg(t *testing.T) {
	const secret = "made-up-token" //nolint:gosec // It is made up.
	s, err := zurgStack(t, "seerr, sonarr, radarr, prowlarr, zurg, jellyfin")
	if err != nil {
		t.Fatal(err)
	}
	typed := map[string]string{
		"debrid.service": "torbox", "debrid.token": secret, "dmm.key": secret,
		"sign-in-zurg.name": "sam", "sign-in-zurg.token": secret,
	}
	if err := s.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{
		Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false },
		SignIns: engine.SignIns{Folder: signin.Folder(t.TempDir()), Typed: typed},
	})
	if err != nil {
		t.Fatal(err)
	}

	var config struct {
		Zurg      string
		Providers []struct{ Type, Token string }
		Mount     string   `yaml:"mount_path"`
		Mounts    bool     `yaml:"rclone_enabled"`
		Args      []string `yaml:"rclone_extra_args"`
		Magic     struct{ Enabled bool }
		Torrents  struct {
			Enabled    bool
			Key        string `yaml:"api_key"`
			Categories []string
		} `yaml:"qbittorrent"`
		DMM string `yaml:"dmm_api_key"`
	}
	var file struct {
		Services map[string]struct {
			Image, Command string
			Volumes        []string
			CapAdd         []string `yaml:"cap_add"`
			Devices        []string
		}
	}
	clients, roots := map[string]string{}, []string{}
	for _, step := range work.Steps {
		if strings.Contains(step.Say()+step.Command(), secret) {
			t.Errorf("the plan shows a key: %s", step.Command())
		}
		switch {
		case step.Do == engine.WriteFile && step.Container == "croft-zurg":
			if step.File.Path != "/srv/media/settings/zurg/config/config.yml" || !step.File.Settings {
				t.Errorf("Croft would write %+v", step.File)
			}
			text, missing := step.File.Fill(typed)
			if err := yaml.Load([]byte(text), &config); err != nil || missing {
				t.Fatal(err, missing)
			}
		case step.Do == engine.WriteFile && step.File.Path == s.File():
			if err := yaml.Load([]byte(step.File.Text), &file); err != nil {
				t.Fatal(err)
			}
		case step.Do == engine.Add && step.Entry.KeyOf == "croft-zurg":
			clients[step.Container] = string(step.Entry.Body)
		case step.Do == engine.Add && step.Entry.List == "/api/v3/rootfolder":
			roots = append(roots, string(step.Entry.Body))
		}
	}
	if len(config.Providers) != 1 || config.Providers[0].Type != "torbox" || config.Providers[0].Token != secret || config.DMM != secret {
		t.Errorf("the accounts are %+v", config)
	}
	if config.Zurg != "v1" || config.Mount != "/data/streams/zurg" || !config.Mounts || !config.Magic.Enabled || !config.Torrents.Enabled || !slices.Contains(config.Args, "50G") {
		t.Errorf("Zurg's settings are %+v", config)
	}
	zurg := file.Services["zurg"]
	if zurg.Image != "ghcr.io/debridmediamanager/zurg:latest" || !slices.Contains(zurg.Volumes, "/srv/media/data/streams:/data/streams:rshared") ||
		!slices.Equal(zurg.CapAdd, []string{"SYS_ADMIN"}) || !slices.Equal(zurg.Devices, []string{"/dev/fuse"}) {
		t.Errorf("Zurg is %+v", zurg)
	}
	// With two shares, each import would be a copy of the whole film.
	if got := file.Services["radarr"].Volumes; !slices.Contains(got, "/srv/media/data:/data:rslave") || len(got) != 2 {
		t.Errorf("Radarr has %q", got)
	}
	for _, app := range []string{"croft-sonarr", "croft-radarr"} {
		var body struct {
			Fields []struct {
				Name  string
				Value any
			}
		}
		if err := json.Unmarshal([]byte(clients[app]), &body); err != nil {
			t.Fatalf("%s doesn't get Zurg: %v", app, err)
		}
		got := map[string]string{}
		for _, f := range body.Fields {
			got[f.Name] = fmt.Sprint(f.Value)
		}
		category := got["movieCategory"] + got["tvCategory"]
		if got["host"] != "zurg" || got["port"] != "9999" || got["apiKey"] != "{peer.key}" || !slices.Contains(config.Torrents.Categories, category) {
			t.Errorf("%s gets %v", app, got)
		}
	}
	// The folders come with the mount, so a person has to add them later.
	finish := strings.Join(work.Finish, "\n")
	for _, want := range []string{"/srv/media/data/streams/zurg/__magic__/movies. In Radarr, add /data/streams/zurg/__magic__/movies", "In Sonarr, add /data/streams/zurg/__magic__/tv", "Add /data/streams/zurg/__magic__/movies as a library of films"} {
		if !strings.Contains(finish, want) {
			t.Errorf("Croft doesn't say %q:\n%s", want, finish)
		}
	}
	if len(roots) != 0 {
		t.Errorf("Croft would add folders that aren't there yet: %q", roots)
	}
}

func TestZurgIsTheOnlyDownloadClient(t *testing.T) {
	if _, err := zurgStack(t, "radarr, prowlarr, zurg, sabnzbd, jellyfin"); err == nil || !strings.Contains(err.Error(), "Zurg keeps your library in its own mount") {
		t.Errorf("got %v", err)
	}
}

// The free Zurg takes no downloads, so it never stands in for a download client.
func TestNewStackWithTheFreeZurg(t *testing.T) {
	const secret = "made-up-token" //nolint:gosec // It is made up.
	if _, err := zurgStack(t, "radarr, prowlarr, zurg-free, jellyfin"); err == nil || !strings.Contains(err.Error(), "Radarr needs one of these apps") {
		t.Errorf("got %v", err)
	}
	s, err := zurgStack(t, "zurg-free, jellyfin")
	if err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }}
	if _, err := s.Work(nil, now); err == nil || err.Error() != "croft needs your Real-Debrid account first" {
		t.Errorf("without a token: %v", err)
	}
	if err := s.Take(map[string]string{"real-debrid.token": secret}, nil); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(work.Finish[0], "can't add new films") || !strings.Contains(work.Finish[0], "/data/streams/zurg/movies") {
		t.Errorf("left to do: %q", work.Finish)
	}
	i := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Container == "croft-zurg-free" && step.Do == engine.WriteFile })
	if i < 0 || work.Steps[i].File.Path != "/srv/media/settings/zurg-free/data/config.yml" || !strings.Contains(work.Steps[i].File.Text, `token: "{typed real-debrid.token}"`) {
		t.Errorf("Croft would do %+v", work.Steps)
	}
	data, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"- /srv/media/data/streams:/data/streams:rshared\n", "- /srv/media/data/streams:/data/streams:ro,rslave\n", "      - -c\n      - /app/data/config.yml\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("%q isn't in\n%s", want, data)
		}
	}
}
