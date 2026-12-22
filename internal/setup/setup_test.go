package setup_test

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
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
	// The fountain streams films and mounts them itself.
	fountain = made("fountain", "download-client", "source: usenet-streamed\nprovides: [streams]\noffers: [loading]\n"+
		run("fountain", "  user_env: [PUID, PGID]\n  ports: {web: 3000}\n  folders: {config: /config}\n  env: {PLACE: \"{streams}/fountain\"}\n"+
			"  permissions: {capabilities: [SYS_ADMIN], devices: [/dev/fuse], security: [\"apparmor:unconfined\"], why: Fountain mounts its films.}\n")+api)
	// Croft knows what the viewer's container is like, but has no image for it.
	viewer  = made("viewer", "statistics", "run:\n  ports: {web: 9000}\n"+api)
	watcher = made("watcher", "stream-mount", "provides: [streams]\n")
	// The shelver's image looks for its folders only at places of its own.
	shelver = made("shelver", "book-server", run("shelver", "  user_env: [PUID, PGID]\n  ports: {web: 8083}\n  folders: {config: /config}\n")+
		"needs:\n  - {folder: library, part: books, at: /shelf, access: write}\n  - {folder: downloads, part: new-books, at: /new, access: read}\n"+api)
	// The gauge downloads, but Croft has no image for it, so it can't offer it to the keeper.
	gauge = made("gauge", "download-client", "source: debrid\nrun:\n  ports: {web: 7100}\n"+api)
)

func packs(t *testing.T) []pack.Pack {
	t.Helper()
	var all []pack.Pack
	for _, text := range []string{fountain, gauge, keeper, loader, mounter, player, sharer, shelver, streamer, tunnel, viewer, watcher} {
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
	if notes := s.Notes(); len(notes) != 1 || notes[0] != "Ask your provider. Put them in /srv/media/tunnel.env, one NAME=value on each line. Put a value that has a $ or # in it in single quotes." {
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
		CapAdd      []string          `yaml:"cap_add"`
		Devices     []string          `yaml:"devices"`
		Security    []string          `yaml:"security_opt"`
		DependsOn   map[string]any    `yaml:"depends_on"`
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
	t.Run("an app mounts its films itself", func(t *testing.T) {
		all := services(t, wanted("keeper, fountain, player", ""))
		got := all["fountain"]
		// Its mount goes in a folder inside the shared one. A container that starts
		// after the mount would otherwise share the mount itself, and lose it with
		// the next restart.
		if got.Environment["PLACE"] != "/data/streams/fountain" || !slices.Contains(got.Volumes, "/srv/media/data/streams:/data/streams:rshared") {
			t.Errorf("the mount: %+v", got)
		}
		if !slices.Equal(got.CapAdd, []string{"SYS_ADMIN"}) || !slices.Equal(got.Devices, []string{"/dev/fuse"}) || !slices.Equal(got.Security, []string{"apparmor:unconfined"}) {
			t.Errorf("the permissions: %+v", got)
		}
		for name, share := range map[string]string{"keeper": "/srv/media/data:/data:rslave", "player": "/srv/media/data/streams:/data/streams:ro,rslave"} {
			// An app that waits for the mount would also keep films on disk from playing.
			if app := all[name]; !slices.Contains(app.Volumes, share) || len(app.DependsOn) > 0 {
				t.Errorf("%s: %+v", name, app)
			}
		}
	})
	t.Run("an app gets only a part of the shared folders, at places of its own", func(t *testing.T) {
		all := services(t, wanted("shelver, keeper, loader", ""))
		if got, want := all["shelver"].Volumes, []string{"/srv/media/settings/shelver/config:/config", "/srv/media/data/library/books:/shelf", "/srv/media/data/downloads/new-books:/new:ro"}; !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		if got := all["keeper"].Volumes; !slices.Contains(got, "/srv/media/data:/data") {
			t.Errorf("the other app has %q", got)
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
		"an unknown app":              {wanted("nobody", ""), `doesn't know the app "nobody". It can start fountain, keeper, loader,`},
		"an app twice":                {wanted("player, player", ""), "player is in the list twice"},
		"only checked":                {wanted("watcher", ""), "Croft can check Watcher, but it can't start it yet"},
		"only checked, with no image": {wanted("viewer", ""), "Croft can check Viewer, but it can't start it yet"},
		"nothing to fetch":            {wanted("keeper", ""), "Keeper needs one of these apps: fountain, loader, sharer, streamer"},
		"no mount":                    {wanted("streamer", ""), "Streamer needs an app that provides a mount"},
		"stops what isn't there":      {wanted("keeper, loader", "no_new_downloads: [sharer]"), `no_new_downloads names "sharer"`},
		"stops what doesn't download": {wanted("keeper, loader", "no_new_downloads: [keeper]"), `no_new_downloads names "keeper"`},
		"stops every download":        {wanted("keeper, loader", "no_new_downloads: [loader]"), "Keeper needs a download client that takes new downloads"},
		"open has nothing after it":   {wanted("player", "open:"), "open has nothing after it. For an empty list, write open: []"},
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
			known[i].Links = []pack.Link{{Job: pack.DownloadClient, Call: "clients", Each: ".", Name: "name", Host: "host", Port: "port", Save: &pack.Save{Call: "save-client", Without: []string{"kind"}}, Hold: &pack.Hold{
				First: pack.First{Call: "add-tag", What: "the tag wait", List: "tags", Each: ".", Same: []pack.Test{{At: "label", Is: "wait"}}}, At: "tags", ID: "id",
			}}}
			known[i].Calls["tags"] = pack.Call{Get: "/tags"}
			known[i].Calls["add-tag"] = pack.Call{Post: "/tags", Body: map[string]any{"label": "wait"}}
			known[i].Calls["save-client"] = pack.Call{Put: "/clients/{id}", Query: map[string]string{"force": "1"}}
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
	return planOn(t, known, old, after, running(old))
}

// running is a machine where all the apps of a stack run.
func running(old *setup.Stack) setup.Now {
	now := setup.Now{Containers: map[string]bool{"stranger": true}, Used: func(string) bool { return false }}
	if old != nil {
		for _, name := range old.Containers() {
			now.Containers[name] = true
		}
	}
	return now
}

func planOn(t *testing.T, known []pack.Pack, old *setup.Stack, after string, now setup.Now) setup.Work {
	t.Helper()
	s, err := setup.Read([]byte(after), known)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(old, now)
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
	if string(e.Body) != `{"fields":[{"value":"http://tunnel/?key={peer.key}"}],"name":"Sharer","port":8081}` || e.KeyOf != "croft-sharer" || e.Address() != "/clients?force=1" || steps[10].Container != "croft-keeper" {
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
			list = append(list, "settings "+strings.TrimPrefix(s.Container, "croft-"))
		case s.Image != "":
			list = append(list, "pull "+strings.TrimPrefix(s.Image[:strings.Index(s.Image, "@")], "example.org/"))
		default:
			list = append(list, string(s.Do))
		}
	}
	return strings.Join(list, ", ")
}

// Docker would make a folder that isn't there itself, and root would own it.
func TestStepsMakeThePartOfAFolder(t *testing.T) {
	made := plan(t, packs(t), "", wanted("shelver", "")).Steps[0].Folders.Paths
	for _, folder := range []string{"library", "library/books", "downloads", "downloads/new-books"} {
		if !slices.Contains(made, "/srv/media/data/"+folder) {
			t.Errorf("Croft would make %q, without %s", made, folder)
		}
	}
}

func TestChange(t *testing.T) {
	tests := []struct {
		name, before, after    string
		title, say, does, back string
		// costs is what going back takes away.
		costs string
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
			say:   "Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, pull sharer:1, settings sharer, write file, compose up all, keep its library folder, add Sharer, keep Loader",
			back:  "remove Sharer, write file, compose up all",
		},
		{
			name: "no new downloads", before: wanted("keeper, loader, sharer", ""), after: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"),
			title: "Change the stack in /srv/media: send no new downloads to Loader.",
			say:   "What Loader already has finishes, and still goes into your library. It is done when nothing from it is left in the queue of Keeper. Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, settings sharer, hold Loader, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all, release Loader",
		},
		{
			name: "nothing, while one gets no new downloads", before: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"), after: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"),
			title: "Make sure that the stack in /srv/media is as croft.yaml says.",
			say:   "Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, pull keeper:1, pull loader:1, pull sharer:1, settings sharer, write file, compose up all, keep its library folder, keep Loader, keep Sharer",
		},
		{
			name: "new downloads again", before: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"), after: wanted("keeper, loader, sharer", ""),
			title: "Change the stack in /srv/media: send new downloads to Loader again.",
			say:   "Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, settings sharer, release Loader, write file, compose up all, keep its library folder, keep Loader, keep Sharer",
			back:  "write file, compose up all, hold Loader",
		},
		{
			name: "no new downloads, and another address", before: wanted("keeper, loader, sharer", ""), after: wanted("keeper, loader, sharer, tunnel", "no_new_downloads: [sharer]"),
			title: "Change the stack in /srv/media: add Tunnel, send no new downloads to Sharer.",
			say:   "What Sharer already has finishes, and still goes into your library. It is done when nothing from it is left in the queue of Keeper.",
			does:  "make folders, pull tunnel:1, settings sharer, move Sharer, hold Sharer, write file, compose up all, keep its library folder, keep Loader",
			back:  "write file, compose up all, move Sharer, release Sharer",
		},
		{
			// If somebody changed the entry, it is still there, and the app refuses a second one on the way back.
			name: "one app less at once", before: wanted("keeper, loader, sharer", ""), after: wanted("keeper, sharer", ""),
			title: "Change the stack in /srv/media: remove Loader.",
			say:   "The settings of Loader stay in /srv/media/settings. What Loader hasn't finished doesn't get into your library any more. Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, settings sharer, remove Loader, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all, keep Loader",
		},
		{
			name: "one app less, after that", before: wanted("keeper, loader, sharer", "no_new_downloads: [loader]"), after: wanted("keeper, sharer", ""),
			title: "Change the stack in /srv/media: remove Loader.",
			say:   "The settings of Loader stay in /srv/media/settings. What Loader hasn't finished doesn't get into your library any more. Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, settings sharer, remove Loader, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all, keep Loader, hold Loader",
		},
		{
			name: "a source that streams", before: wanted("keeper, loader", ""), after: wanted("keeper, loader, fountain", ""),
			title: "Change the stack in /srv/media: add Fountain.",
			does:  "make folders, pull fountain:1, write file, compose up all, keep its library folder, keep Loader, add Fountain",
			back:  "remove Fountain, write file, compose up all",
			costs: "Films that come through Fountain stop playing, because they were never saved on this machine. Croft deletes nothing from your library, so the links to them stay there and lead nowhere, and your other apps can still list them as films that you have. They play again if you add Fountain again.",
		},
		{
			name: "no new downloads for a source that streams", before: wanted("keeper, loader, fountain", ""), after: wanted("keeper, loader, fountain", "no_new_downloads: [fountain]"),
			title: "Change the stack in /srv/media: send no new downloads to Fountain.",
			say:   "What Fountain already has finishes, and still goes into your library. It is done when nothing from it is left in the queue of Keeper. Films that come through Fountain still play until you take Fountain out of apps.",
			does:  "make folders, hold Fountain, write file, compose up all, keep its library folder, keep Loader",
			back:  "write file, compose up all, release Fountain",
		},
		{
			name: "a source that streams goes away", before: wanted("keeper, loader, fountain", "no_new_downloads: [fountain]"), after: wanted("keeper, loader", ""),
			title: "Change the stack in /srv/media: remove Fountain.",
			say:   "Films that come through Fountain stop playing, because they were never saved on this machine. Croft deletes nothing from your library, so the links to them stay there and lead nowhere, and your other apps can still list them as films that you have. They play again if you add Fountain again. The settings of Fountain stay in /srv/media/settings. What Fountain hasn't finished doesn't get into your library any more.",
			does:  "make folders, remove Fountain, write file, compose up all, keep its library folder, keep Loader",
			back:  "write file, compose up all, keep Fountain, hold Fountain",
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
			does:  "make folders, pull tunnel:1, settings sharer, move Sharer, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all, move Sharer",
		},
		{
			name: "torrents go without a VPN from now on", before: wanted("keeper, sharer, tunnel", ""), after: wanted("keeper, sharer", ""),
			title: "Change the stack in /srv/media: remove Tunnel.",
			say:   "The settings of Tunnel stay in /srv/media/settings. Sharer doesn't go through a VPN. A VPN hides you.",
			does:  "make folders, settings sharer, move Sharer, write file, compose up all, keep its library folder, keep Sharer",
			back:  "write file, compose up all, move Sharer",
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
			if w.Costs != tt.costs {
				t.Errorf("going back costs %q, want %q", w.Costs, tt.costs)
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
	w, err := s.Work(&old, running(&old))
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
	if _, err := other.Work(&old, running(&old)); err == nil || !strings.Contains(err.Error(), "belong to user 1000:1001") {
		t.Errorf("another user: %v", err)
	}
}

// What is on the machine decides as much as the file does.
func TestWorkOnThisMachine(t *testing.T) {
	known := linked(t)
	old := built(t, known, wanted("keeper, sharer, tunnel", ""))
	after := wanted("keeper, sharer", "")
	t.Run("the first try failed, so only the file is left", func(t *testing.T) {
		w := planOn(t, known, &old, after, running(nil))
		if got, want := told(w.Steps), "make folders, pull keeper:1, pull sharer:1, settings sharer, write file, compose up all, add its library folder, add Sharer"; got != want {
			t.Errorf("Croft would\n%s, want\n%s", got, want)
		}
		if len(w.Back) != 1 || w.Back[0].Do != engine.ComposeDown || !strings.HasPrefix(w.Title, "Build") || len(w.Finish) != 1 {
			t.Errorf("got %q with the way back %+v", w.Title, w.Back)
		}
		if !strings.Contains(w.Say, "doesn't go through a VPN") {
			t.Errorf("Croft says only %q", w.Say)
		}
	})
	t.Run("the same again after a failed try can be undone", func(t *testing.T) {
		w := planOn(t, known, &old, wanted("keeper, sharer, tunnel", ""), running(nil))
		if len(w.Back) != 1 || w.Back[0].Do != engine.ComposeDown {
			t.Errorf("the way back is %+v", w.Back)
		}
	})
	t.Run("an app that has to learn something is stopped", func(t *testing.T) {
		now := running(&old)
		now.Containers["croft-keeper"] = false
		s, err := setup.Read([]byte(after), known)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Work(&old, now); err == nil || !strings.Contains(err.Error(), "container croft-keeper isn't running") {
			t.Errorf("got %v", err)
		}
	})
	t.Run("an app comes back to settings from before", func(t *testing.T) {
		now := running(&old)
		now.Used = func(folder string) bool { return folder == "/srv/media/settings/loader/config" }
		w := planOn(t, known, &old, wanted("keeper, sharer, tunnel, loader", ""), now)
		if !strings.Contains(w.Say, "Loader finds settings from before in /srv/media/settings/loader.") {
			t.Errorf("Croft says only %q", w.Say)
		}
	})
}

func TestMove(t *testing.T) {
	known := linked(t)
	w := plan(t, known, wanted("keeper, sharer", ""), wanted("keeper, sharer, tunnel", ""))
	i := slices.IndexFunc(w.Steps, func(s engine.Step) bool { return s.Do == engine.Move })
	d := json.NewDecoder(strings.NewReader(`[{"id":1000000,"host":"sharer","port":8080,"tags":[3],"kind":"x"}]`))
	d.UseNumber()
	var answer any
	if err := d.Decode(&answer); err != nil {
		t.Fatal(err)
	}
	e := w.Steps[i].Entry
	item, err := e.Find(answer)
	if err != nil || item == nil {
		t.Fatal(item, err)
	}
	after := w.Steps[len(w.Steps)-1]
	if named := after.Entry.Named; named == nil || named.At != "name" || named.Is != "Sharer" || after.Say() != "Add Sharer to Keeper, unless Keeper still has something with that name." {
		t.Errorf("Croft wouldn't leave a changed entry as it is: %q, %+v", after.Say(), named)
	}
	path, body, err := e.Change(item)
	if err != nil || path != "/clients/1000000?force=1" || string(body) != `{"host":"tunnel","id":1000000,"port":8080,"tags":[3]}` {
		t.Errorf("%s %s %v", path, body, err)
	}
	if want := "In Keeper, change the address of Sharer from sharer:8080 to tunnel:8080."; w.Steps[i].Say() != want {
		t.Errorf("got %q", w.Steps[i].Say())
	}
}

// The app that gets nothing new also moves, so each step has to look for it where it is by then.
func TestHoldAtTheRightAddress(t *testing.T) {
	w := plan(t, linked(t), wanted("keeper, loader, sharer", ""), wanted("keeper, loader, sharer, tunnel", "no_new_downloads: [sharer]"))
	at := func(steps []engine.Step, do engine.Action) any {
		i := slices.IndexFunc(steps, func(s engine.Step) bool { return s.Do == do })
		if i < 0 {
			return nil
		}
		return steps[i].Entry.Same[0].Is
	}
	var back []engine.Step
	for _, b := range w.Back {
		back = append(back, b.Step)
	}
	if there, after := at(w.Steps, engine.Hold), at(back, engine.Release); there != "tunnel" || after != "sharer" {
		t.Errorf("Croft would look at %v, and at %v on the way back", there, after)
	}
}

func TestCheckDetails(t *testing.T) {
	for text, wrong := range map[string]string{
		"# mine\nA=1\n\nB='pa$ss # word'\nC=\"two words\"\nD=\n": "",
		"A=1\nwOEI9rqq/AbCd+fake=\n":                             "line 2",
		"A='secret":                                              "line 1",
		"A=pa$sword":                                             "line 1",
		`A="pa$sword"`:                                           "line 1",
		"A=pass#word":                                            "line 1",
		"secret":                                                 "line 1",
	} {
		err := setup.CheckDetails([]byte(text))
		if wrong == "" && err != nil || wrong != "" && (err == nil || !strings.HasPrefix(err.Error(), wrong+" ")) {
			t.Errorf("%q: %v", text, err)
		}
		if err != nil && (strings.Contains(err.Error(), "sword") || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "wOEI")) {
			t.Errorf("the error repeats the line: %v", err)
		}
	}
}

// A stack doesn't need films. The page says what each one keeps.
func TestWhatTheLibraryIsFor(t *testing.T) {
	known := packs(t)
	for _, text := range []string{
		made("tuner", "music-server", run("tuner", "  any_user: true\n  ports: {web: 4500}\n  folders: {data: /data}\n")+"needs:\n  - {folder: library, access: read}\n"+api),
		made("reader", "book-server", run("reader", "  any_user: true\n  ports: {web: 8083}\n  folders: {config: /config}\n")+"needs:\n  - {folder: library, access: read}\n"+api),
	} {
		p, err := pack.Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		known = append(known, p)
	}
	for apps, want := range map[string]string{
		"player, keeper, loader":                "for films and TV",
		"player, tuner":                         "for films, TV and music",
		"player, keeper, loader, tuner, reader": "for films, TV, music and books",
		"player, reader":                        "for films, TV and books",
		"tuner, reader":                         "for music and books",
		"tuner":                                 "for music",
		"reader, shelver":                       "for books",
	} {
		s, err := setup.Read([]byte(wanted(apps, "")), known)
		if err != nil {
			t.Fatal(err)
		}
		sum, err := s.Summary()
		if err != nil {
			t.Fatal(err)
		}
		if got := sum.Folders[0]; got != (setup.Place{Path: "/srv/media/data/library", Say: want}) {
			t.Errorf("with %s, the library is %q, want it %q", apps, got, want)
		}
	}
}

// Some apps take a password only as a variable. It is in a file, so that neither
// the plan nor the Compose file shows it.
func TestVariablesInAFile(t *testing.T) {
	known := linked(t)
	for i := range known {
		if known[i].ID == "sharer" {
			known[i].Run.Files = append(known[i].Run.Files, pack.File{Path: "/config/own.env", Text: "PASSWORD={random 8}\n"})
			known[i].Run.EnvFile = "/config/own.env"
		}
	}
	s, err := setup.Read([]byte(wanted("sharer", "")), known)
	if err != nil {
		t.Fatal(err)
	}
	file, err := s.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(file), "env_file:\n      - /srv/media/settings/sharer/config/own.env\n") || strings.Contains(string(file), "PASSWORD") {
		t.Errorf("got\n%s", file)
	}
}
