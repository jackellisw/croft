package packs_test

import (
	"encoding/json"
	"fmt"
	"reflect"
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
	clients, late := map[string]string{}, []string{}
	loads := false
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
			if !loads {
				t.Errorf("Croft would add a folder that isn't there yet: %s", step.Entry.Body)
			}
			late = append(late, step.Container+" "+string(step.Entry.Body))
		case step.Do == engine.MakeInMount:
			if !loads || step.InMount.In != "/srv/media/data/streams" || step.InMount.UID != 1000 || step.InMount.GID != 1000 {
				t.Errorf("Croft would make a folder too early, or in the wrong place: %+v", step.InMount)
			}
			late = append(late, step.InMount.Path)
		case step.Do == engine.WaitFor:
			loads = step.Container == "croft-zurg"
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
	// The folders come with the mount, so Croft makes and adds them once Zurg has loaded.
	if want := []string{
		"zurg/__magic__/tv", `croft-sonarr {"path":"/data/streams/zurg/__magic__/tv"}`,
		"zurg/__magic__/movies", `croft-radarr {"path":"/data/streams/zurg/__magic__/movies"}`,
	}; !slices.Equal(late, want) {
		t.Errorf("after the wait, Croft would do %q, want %q", late, want)
	}
	finish := strings.Join(work.Finish, "\n")
	if want := "Add /data/streams/zurg/__magic__/movies as a library of films"; !strings.Contains(finish, want) {
		t.Errorf("Croft doesn't say %q:\n%s", want, finish)
	}
	for _, own := range []string{"In Radarr, add", "In Sonarr, add", "Make this folder"} {
		if strings.Contains(finish, own) {
			t.Errorf("Croft leaves its own work to the person:\n%s", finish)
		}
	}
}

// Going on needs no account again, and touches nothing that is there.
func TestFinishTheStackWithZurg(t *testing.T) {
	const apps = "sonarr, radarr, prowlarr, stremthru, zurg, jellyfin"
	s, first := zurgWork(t, apps, map[string]string{
		"debrid.service": "torbox", "debrid.token": "made-up-token", "sign-in-zurg.name": "sam", "sign-in-zurg.token": "made-up-token",
	})
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(file, all)
	if err != nil {
		t.Fatal(err)
	}
	again, err := zurgStack(t, apps)
	if err != nil {
		t.Fatal(err)
	}
	if err := again.Take(nil, nil); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{
		Containers: map[string]bool{}, Used: func(string) bool { return true }, Read: func(string) ([]byte, error) { return []byte("there: true\n"), nil },
		Has: func(string) bool { return true }, Unfinished: true,
	}
	for _, name := range s.Containers() {
		now.Containers[name] = true
	}
	work, err := again.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(first.Steps, func(step engine.Step) bool { return step.Do == engine.WaitFor })
	if len(work.Steps) != 7 || !reflect.DeepEqual(work.Steps, first.Steps[at:]) || len(work.Back) != 0 {
		t.Errorf("Croft would do %+v", work.Steps)
	}
}

// zurgWork plans a new stack with what somebody typed.
func zurgWork(t *testing.T, apps string, typed map[string]string) (setup.Stack, setup.Work) {
	t.Helper()
	s, err := zurgStack(t, apps)
	if err != nil {
		t.Fatal(err)
	}
	all, err := pack.LoadKnown(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Take(typed, all); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{
		Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false },
		SignIns: engine.SignIns{Folder: signin.Folder(t.TempDir()), Typed: typed},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, work
}

// Zurg answers as qBittorrent and as SABnzbd, so no other app is needed for
// usenet. This follows its public pages, and nobody has run it.
func TestZurgTakesUsenetToo(t *testing.T) {
	const secret = `made-up "password"`
	typed := map[string]string{
		"debrid.service": "realdebrid", "debrid.token": "made-up-token", "sign-in-zurg.name": "sam", "sign-in-zurg.token": "made-up-token",
		"usenet-provider@other.address": "news.example.test", "usenet-provider@other.name": "sam", "usenet-provider@other.password": secret, "usenet-provider@other.connections": "30", "usenet-provider@other.role": "main",
		"usenet-provider@other-2.address": "block.example.test:119", "usenet-provider@other-2.name": "sam", "usenet-provider@other-2.password": secret, "usenet-provider@other-2.connections": "8", "usenet-provider@other-2.role": "backup",
	}
	_, work := zurgWork(t, "sonarr, radarr, lidarr, prowlarr, zurg, jellyfin", typed)
	type server struct {
		Host, Username, Password string
		Port, Connections        int
		TLS, Backup              bool
	}
	var config struct {
		Providers []struct {
			Type string
			NNTP struct {
				server  `yaml:",inline"`
				Servers []server
			}
		}
		Magic    struct{ Enabled bool }
		Torrents struct {
			Enabled bool
			Key     string `yaml:"api_key"`
		} `yaml:"qbittorrent"`
		Usenet struct {
			Enabled    bool
			Key        string `yaml:"api_key"`
			Categories []string
		} `yaml:"sabnzbd"`
	}
	category := map[string]string{}
	for _, step := range work.Steps {
		if strings.Contains(step.Say()+step.Command(), "made-up") {
			t.Errorf("the plan shows a password: %s", step.Command())
		}
		if step.Do == engine.WriteFile && step.Container == "croft-zurg" {
			text, missing := step.File.Fill(typed)
			if err := yaml.Load([]byte(text), &config); err != nil || missing {
				t.Fatalf("%v, missing: %t", err, missing)
			}
		}
		if step.Do != engine.Add || step.Entry.KeyOf != "croft-zurg" {
			continue
		}
		var body struct {
			Name, Protocol, Implementation string
			Fields                         []struct {
				Name  string
				Value any
			}
		}
		if err := json.Unmarshal(step.Entry.Body, &body); err != nil {
			t.Fatal(err)
		}
		if step.Entry.What != body.Name || step.Entry.Same[2].Is != body.Protocol {
			t.Errorf("Croft would look for %+v, and add %+v", step.Entry.Same, body)
		}
		for _, f := range body.Fields {
			if strings.HasSuffix(f.Name, "Category") {
				category[step.Entry.App+" "+body.Implementation+" "+body.Name] = fmt.Sprint(f.Value)
			}
		}
	}
	want := server{Host: "news.example.test", Username: "sam", Password: secret, Port: 563, Connections: 30, TLS: true}
	backup := server{Host: "block.example.test", Username: "sam", Password: secret, Port: 119, Connections: 8, Backup: true}
	if len(config.Providers) != 2 || config.Providers[0].Type != "realdebrid" || config.Providers[1].Type != "nzb" ||
		config.Providers[1].NNTP.server != want || !slices.Equal(config.Providers[1].NNTP.Servers, []server{backup}) {
		t.Errorf("the accounts are %+v", config.Providers)
	}
	if !config.Magic.Enabled || !config.Torrents.Enabled || !config.Usenet.Enabled || config.Usenet.Key != config.Torrents.Key || config.Usenet.Key != "{random 32 apps}" {
		t.Errorf("Zurg's settings are %+v", config)
	}
	if len(category) != 6 {
		t.Errorf("the apps get %v", category)
	}
	for client, name := range category {
		// An app refuses a client without its category. For torrents it makes its own.
		if strings.HasSuffix(client, "Sabnzbd Zurg for usenet") && !slices.Contains(config.Usenet.Categories, name) {
			t.Errorf("%s has the category %s", client, name)
		}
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
