package setup_test

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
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
		"nothing":                     {"{}", "format must be 1"},
		"a typo":                      {wanted("player", "aps: []"), "aps"},
		"not a full path":             {strings.Replace(wanted("player", ""), "/srv/media", "media", 1), "folder must be a full path"},
		"a path with a colon":         {strings.Replace(wanted("player", ""), "/srv/media", `"/srv/a:b"`, 1), "folder must be a full path"},
		"a path with a dollar":        {strings.Replace(wanted("player", ""), "/srv/media", "/srv/$HOME", 1), "folder must be a full path"},
		"a path that climbs":          {strings.Replace(wanted("player", ""), "/srv/media", "/srv/../etc", 1), "folder must be a full path"},
		"root":                        {strings.Replace(wanted("player", ""), "1000:1001", "0:0", 1), "ordinary user"},
		"a name for a user":           {strings.Replace(wanted("player", ""), "1000:1001", "me:me", 1), "ordinary user"},
		"no such time zone":           {strings.Replace(wanted("player", ""), "Europe/London", "Mars/Base", 1), "timezone must be"},
		"no apps":                     {wanted("", ""), "apps is empty"},
		"an unknown app":              {wanted("nobody", ""), `doesn't know the app "nobody". It can start keeper, loader,`},
		"an app twice":                {wanted("player, player", ""), "player is in the list twice"},
		"only checked":                {wanted("watcher", ""), "Croft can check Watcher, but it can't start it yet"},
		"nothing to fetch":            {wanted("keeper", ""), "Keeper needs one of these apps: loader, sharer, streamer"},
		"no mount":                    {wanted("streamer", ""), "Streamer needs an app that provides a mount"},
		"stops what isn't there":      {wanted("keeper, loader", "no_new_downloads: [sharer]"), `no_new_downloads names "sharer"`},
		"stops what doesn't download": {wanted("keeper, loader", "no_new_downloads: [keeper]"), `no_new_downloads names "keeper"`},
		"stops every download":        {wanted("keeper, loader", "no_new_downloads: [loader]"), "Keeper needs a download client that takes new downloads"},
		"open isn't in apps":          {wanted("player", "open: [loader]"), `open names "loader", which isn't in apps`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := setup.Read([]byte(tt.text), packs(t))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// linked are packs that say how to link the apps.
func linked(t *testing.T) []pack.Pack {
	t.Helper()
	known := packs(t)
	for i := range known {
		switch known[i].ID {
		case "sharer":
			known[i].Run.Makes = []string{"downloads/torrents"}
			known[i].Run.Files = []pack.File{{Path: "/config/deep/sharer.ini", Text: "folder={downloads}/torrents\nname={self.host}\nkey={random 8}\n"}}
			known[i].Offers = []string{"sharing"}
		case "loader":
			known[i].Offers = []string{"loading"}
		case "keeper":
			known[i].Calls["folders"] = pack.Call{Get: "/folders"}
			known[i].Calls["add-folder"] = pack.Call{Post: "/folders", Body: map[string]any{"path": "{library}/films"}}
			known[i].Calls["clients"] = pack.Call{Get: "/clients"}
			known[i].Calls["add-client"] = pack.Call{Post: "/clients", Query: map[string]string{"force": "1"}, Body: map[string]any{
				"name": "{peer.name}", "port": "{peer.port}", "fields": []any{map[string]any{"value": "http://{peer.host}/?key={peer.key}"}},
			}}
			known[i].First = []pack.First{{Call: "add-folder", What: "its library folder", List: "folders", Each: ".", Same: []pack.Test{{At: "path", Is: "{library}/films"}}}}
			known[i].Links = []pack.Link{{Job: pack.DownloadClient, Call: "clients", Each: ".", Host: "host", Port: "port"}}
			known[i].Calls["remove-client"] = pack.Call{Delete: "/clients/{id}"}
			known[i].Connect = map[string]pack.Connect{"sharing": {Call: "add-client", Undo: "remove-client"}, "loading": {Call: "add-client", Undo: "remove-client"}}
			known[i].Run.Finish = "Open Keeper at {page}. Films are in {library}/films."
		}
	}
	return known
}

// plan is the way from one croft.yaml to another. before is empty for a new stack.
func plan(t *testing.T, known []pack.Pack, before, after string) setup.Work {
	t.Helper()
	var old *setup.Stack
	if before != "" {
		built := built(t, known, before)
		old = &built
	}
	s, err := setup.Read([]byte(after), known)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(old)
	if err != nil {
		t.Fatal(err)
	}
	return work
}

// built is a stack as Croft reads it back from its own Compose file.
func built(t *testing.T, known []pack.Pack, text string) setup.Stack {
	t.Helper()
	s, err := setup.Read([]byte(text), known)
	if err != nil {
		t.Fatal(err)
	}
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if s, err = setup.Written(file, known); err != nil {
		t.Fatal(err)
	}
	return s
}

// What a new app needs, and the order of it all.
func TestSteps(t *testing.T) {
	known := linked(t)
	work := plan(t, known, "", wanted("loader, keeper, sharer, tunnel", ""))
	steps := work.Steps
	var did []string
	for _, step := range steps {
		did = append(did, string(step.Do))
	}
	if got, want := strings.Join(did, ", "), "make folders, pull, pull, pull, pull, write file, write file, compose up all, add, add, add"; got != want {
		t.Errorf("Croft would %s, want %s", got, want)
	}
	want := []string{
		"data/downloads", "settings/loader/config", "data/library", "settings/keeper/config", "data/downloads/torrents",
		"settings/sharer/config", "settings/sharer/config/deep", "settings/tunnel/config",
	}
	for i, folder := range steps[0].Folders.Paths {
		if i >= len(want) || folder != "/srv/media/"+want[i] || len(steps[0].Folders.Paths) != len(want) {
			t.Errorf("Croft would make %q, want %q", steps[0].Folders.Paths, want)
			break
		}
	}
	if f := steps[5].File; f.Path != "/srv/media/settings/sharer/config/deep/sharer.ini" || f.Text != "folder=/data/downloads/torrents\nname=tunnel\nkey={random 8}\n" || !f.Settings {
		t.Errorf("the first settings are %+v", f)
	}
	if e := steps[8].Entry; string(e.Body) != `{"path":"/data/library/films"}` || e.Same[0].Is != "/data/library/films" || e.KeyOf != "" {
		t.Errorf("the library folder: %+v", e)
	}
	// The sharer answers in the tunnel's network, on the port that the loader left free.
	e := steps[10].Entry
	if string(e.Body) != `{"fields":[{"value":"http://tunnel/?key={peer.key}"}],"name":"Sharer","port":8081}` || e.KeyOf != "sharer" || e.Address() != "/clients?force=1" || steps[10].Container != "keeper" {
		t.Errorf("the download client: %+v with %s", e, e.Body)
	}
	if sent, err := e.Request(`a"b`); err != nil || !strings.Contains(string(sent), `key=a\"b`) {
		t.Errorf("with a key: %s, %v", sent, err)
	}
	for answer, want := range map[string]bool{`[]`: false, `[{"host":"tunnel","port":8081}]`: true, `[{"host":"tunnel","port":1}]`: false} {
		var found any
		if err := json.Unmarshal([]byte(answer), &found); err != nil {
			t.Fatal(err)
		}
		if there, err := e.Find(found); err != nil || (there != nil) != want {
			t.Errorf("%s: %v, %v", answer, there, err)
		}
	}
	if len(work.Finish) != 1 || work.Finish[0] != "Open Keeper at http://localhost:7000. Films are in /data/library/films." {
		t.Errorf("finish: %q", work.Finish)
	}
	if len(work.Back) != 1 || work.Back[0].Do != engine.ComposeDown || work.Back[0].From != 8 || !strings.Contains(work.Undo, "Everything in /srv/media stays") {
		t.Errorf("undo: %q %+v", work.Undo, work.Back)
	}
}

// told is what a plan does, in a form that a person can read here.
func told(steps []engine.Step) string {
	var list []string
	for _, s := range steps {
		switch {
		case s.Entry != nil && s.Entry.Again:
			list = append(list, "keep "+s.Entry.What)
		case s.Entry != nil:
			list = append(list, string(s.Do)+" "+s.Entry.What)
		case s.File != nil && s.File.Settings:
			list = append(list, "settings "+s.Container)
		case s.Image != "":
			list = append(list, "pull "+strings.TrimPrefix(s.Image[:strings.Index(s.Image, "@")], "example.org/"))
		default:
			list = append(list, string(s.Do))
		}
	}
	return strings.Join(list, ", ")
}

func TestChange(t *testing.T) {
	tests := []struct {
		name, before, after    string
		title, say, does, back string
	}{
		{
			name: "one more app", before: wanted("keeper, loader", ""), after: wanted("keeper, loader, player", ""),
			title: "Change the stack in /srv/media: add Player.",
			does:  "make folders, pull player:1, write file, compose up all, keep its library folder, keep Loader",
			back:  "write file, compose up all",
		},
		{
			name: "one more download client", before: wanted("keeper, loader", ""), after: wanted("keeper, sharer, loader", ""),
			title: "Change the stack in /srv/media: add Sharer.",
			does:  "make folders, pull sharer:1, settings sharer, write file, compose up all, keep its library folder, add Sharer, keep Loader",
			back:  "remove Sharer, write file, compose up all",
		},
		{
			name: "no new downloads", before: wanted("keeper, loader, sharer", ""), after: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"),
			title: "Change the stack in /srv/media: send no new downloads to Loader.",
			say:   "What Loader already has stays there. Croft doesn't delete anything from your library.",
			does:  "make folders, settings sharer, remove Loader, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all, add Loader",
		},
		{
			name: "one app less, after that", before: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"), after: wanted("keeper, sharer", ""),
			title: "Change the stack in /srv/media: remove Loader.",
			say:   "The settings of Loader stay in /srv/media/settings.",
			does:  "make folders, settings sharer, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all",
		},
		{
			name: "the app that has the links goes away", before: wanted("keeper, loader, player", ""), after: wanted("loader, player", ""),
			title: "Change the stack in /srv/media: remove Keeper.",
			say:   "The settings of Keeper stay in /srv/media/settings.",
			does:  "make folders, write file, compose up all",
			back:  "write file, compose up all",
		},
		{
			// The app moves to the VPN's address, so the old link is wrong.
			name: "torrents go through a VPN from now on", before: wanted("keeper, sharer", ""), after: wanted("keeper, sharer, tunnel", ""),
			title: "Change the stack in /srv/media: add Tunnel.",
			does:  "make folders, pull tunnel:1, settings sharer, remove Sharer, write file, compose up all, keep its library folder, add Sharer",
			back:  "remove Sharer, write file, compose up all, add Sharer",
		},
		{
			name: "a setting", before: wanted("player", ""), after: wanted("player", "open: []"),
			title: "Change the stack in /srv/media.",
			does:  "make folders, write file, compose up all",
			back:  "write file, compose up all",
		},
		{
			name: "nothing", before: wanted("keeper, loader", ""), after: wanted("keeper, loader", ""),
			title: "Make sure that the stack in /srv/media is as croft.yaml says.",
			does:  "make folders, pull keeper:1, pull loader:1, write file, compose up all, keep its library folder, keep Loader",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := plan(t, linked(t), tt.before, tt.after)
			var back []engine.Step
			for _, b := range w.Back {
				back = append(back, b.Step)
			}
			if w.Title != tt.title || w.Say != tt.say {
				t.Errorf("title %q and %q", w.Title, w.Say)
			}
			if got := told(w.Steps); got != tt.does {
				t.Errorf("Croft would\n%s, want\n%s", got, tt.does)
			}
			if got := told(back); got != tt.back {
				t.Errorf("back:\n%s, want\n%s", got, tt.back)
			}
		})
	}
}

// An app that is there keeps its port and its version, whatever else changes.
func TestWhatStays(t *testing.T) {
	known := linked(t)
	old := built(t, known, wanted("loader, keeper, sharer", ""))
	for i := range known {
		if known[i].Run != nil {
			known[i].Run.Version = "2"
		}
	}
	s, err := setup.Read([]byte(wanted("player, sharer, keeper", "")), known)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.Work(&old)
	if err != nil {
		t.Fatal(err)
	}
	var file *engine.File
	for _, step := range w.Steps {
		if step.File != nil && !step.File.Settings {
			file = step.File
		}
	}
	for _, want := range []string{"example.org/sharer:1@", "127.0.0.1:8081:8081", "example.org/player:2@"} {
		if !strings.Contains(file.Text, want) {
			t.Errorf("%s isn't in\n%s", want, file.Text)
		}
	}
	if shown := (engine.Step{Do: engine.WriteFile, File: file}).Command(); !strings.Contains(shown, "\n     - "+"  loader:") || !strings.Contains(shown, "\n     + "+"  player:") || !strings.Contains(shown, "\n     | services:") {
		t.Errorf("Croft doesn't show what changes:\n%s", shown)
	}
}

func TestWritten(t *testing.T) {
	known := linked(t)
	s, err := setup.Read([]byte(wanted("keeper, loader", "")), known)
	if err != nil {
		t.Fatal(err)
	}
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"somebody else's file": "services: {}\n",
		"an edited file":       strings.Replace(string(file), "7000", "7001", 1),
		"something at the end": string(file) + "volumes: {}\n",
		"nothing":              "",
	} {
		if _, err := setup.Written([]byte(text), known); !errors.Is(err, setup.ErrNotOurs) {
			t.Errorf("%s: %v", name, err)
		}
	}
	other, err := setup.Read([]byte(strings.Replace(wanted("keeper, loader", ""), "1000:1001", "1002:1001", 1)), known)
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(file, known)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Work(&old); err == nil || !strings.Contains(err.Error(), "belong to user 1000:1001") {
		t.Errorf("another user: %v", err)
	}
}
