package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

const movable = `api: {port: web, header: X-Key, value: "{key}", ask: Paste a key.}
calls: {info: {get: /info, effect: none}, roots: {get: /roots, effect: none}, add-root: {post: /roots, body: {path: "{tv}"}, effect: change, why: Adds a folder.}}
checks: [{id: answers, call: info, must: {at: name, exists: true}, ok: Fine., broken: Not fine.}]
moves: {files: [app.db], to: /config, version: {call: info, at: version}}
`

// comers are three packs. Two of them can come out of another container.
func comers(t *testing.T) []pack.Pack {
	t.Helper()
	var all []pack.Pack
	for _, text := range []string{
		made("getter", "download-client", run("getter", "  ports: {web: 80}\n  folders: {config: /config}\n")) + "source: usenet-downloaded\n" + movable,
		made("shows", "series-manager", run("shows", "  ports: {web: 90}\n  folders: {config: /config}\n  finish: Choose a login.\n")) +
			"needs: [{folder: library, access: write}, {job: download-client}]\nfirst: [{call: add-root, what: a folder, list: roots, each: ., same: [{at: path, is: \"{tv}\"}]}]\n" + movable,
		made("screen", "media-server", run("screen", "  ports: {web: 70}\n  folders: {config: /config}\n")) + "needs: [{folder: library, access: read}]\n" + movable,
	} {
		p, err := pack.Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, p)
	}
	return all
}

func moving(known []pack.Pack) engine.Moving {
	return engine.Moving{
		Several: engine.Several{Container: docker.Container{Name: "media", ID: "abc"}}, UID: 1000, GID: 100,
		Shares: []docker.Mount{{Source: "/mnt/films", Destination: "/films", RW: true, Propagation: "rslave"}, {Source: "/mnt/x", Destination: "/x", Propagation: "rprivate"}},
		Apps: []engine.Mover{
			{Held: engine.Held{Pack: known[0], Folder: "/srv/old/getter"}, Port: docker.Port{Inside: 81, Outside: 8000}, Welcome: &engine.Entry{App: "Getter", What: "the name getter"}},
			{Held: engine.Held{Pack: known[1], Folder: "/srv/old/shows"}, Port: docker.Port{Inside: 90, Outside: 90, IP: "127.0.0.1"}, Entries: []engine.Entry{{App: "Shows", What: "Getter"}}},
		},
	}
}

func oldThere() setup.Now {
	// The old container still listens on its ports.
	return setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Ports: map[int]bool{8000: true, 90: true, 70: true}}
}

func TestMoveOver(t *testing.T) {
	known := comers(t)
	m := moving(known)
	s, err := setup.From(m, "/srv/croft", "Europe/London", known)
	if err != nil {
		t.Fatal(err)
	}
	w, parts, err := s.Move(m, oldThere())
	if err != nil {
		t.Fatal(err)
	}
	var did []string
	for i, step := range w.Steps {
		did = append(did, string(step.Do)+" "+step.Container+" | "+parts[i])
	}
	want := []string{
		"pull croft-getter | Download the apps", "pull croft-shows | Download the apps", "make folders  | Download the apps", "measure  | Download the apps",
		"stop old media | Stop the old one",
		"copy croft-getter | Copy the settings of 2 apps", "give owner croft-getter | Copy the settings of 2 apps",
		"copy croft-shows | Copy the settings of 2 apps", "give owner croft-shows | Copy the settings of 2 apps",
		"write file  | Start the apps and connect them again", "write file  | Start the apps and connect them again", "compose up all  | Start the apps and connect them again",
		"add croft-getter | Start the apps and connect them again", "move croft-shows | Start the apps and connect them again",
	}
	if !slices.Equal(did, want) {
		t.Errorf("got\n%s", strings.Join(did, "\n"))
	}
	if folders := w.Steps[2].Folders.Paths; !slices.Equal(folders, []string{"/srv/croft/settings/getter/config", "/srv/croft/settings/shows/config"}) {
		t.Errorf("made %v", folders)
	}
	if private := w.Steps[2].Folders.Private; !slices.Equal(private, []string{"/srv/croft/settings"}) {
		t.Errorf("only the owner can open %v", private)
	}
	for _, folder := range []engine.Folder{w.Steps[3].From, w.Steps[3].Also[0], w.Steps[5].From, w.Steps[7].From} {
		if !folder.Exact {
			t.Errorf("the old container can put a link in place of %s", folder)
		}
	}
	if got := strings.Join(w.Steps[3].Docker(), " "); !strings.Contains(got, "source=/srv/old/getter,target=/croft/1,readonly") || !strings.HasSuffix(got, "-x -s -k /croft/1 /croft/2") {
		t.Errorf("measures with %s", got)
	}
	if got := strings.Join(w.Steps[7].Docker(), " "); !strings.Contains(got, "source=/srv/old/shows,target=/croft/from,readonly") || !strings.Contains(got, "source=/srv/croft/settings/shows/config,target=/croft/to") {
		t.Errorf("copies with %s", got)
	}
	// A step that failed counts as started, so the old one comes back from the
	// moment that Croft tried to stop it.
	if len(w.Back) != 2 || w.Back[0].Do != engine.ComposeDown || w.Back[0].From != 12 || w.Back[1].Do != engine.StartOld || w.Back[1].From != 5 || w.Back[1].ID != "abc" {
		t.Errorf("goes back with %+v", w.Back)
	}
	file := w.Steps[10].File.Text
	for _, text := range []string{`- "8000:81"`, `- "127.0.0.1:90:90"`, "- /mnt/films:/films:rslave", "- /mnt/x:/x:ro", "- /srv/croft/settings/shows/config:/config"} {
		if !strings.Contains(file, text) {
			t.Errorf("the Compose file has no %s:\n%s", text, file)
		}
	}
	if strings.Contains(file, "/srv/old") || strings.Contains(file, "/data") {
		t.Errorf("the Compose file has a folder that it shouldn't:\n%s", file)
	}

	// An app that comes later has its own folders, and sees the old ones too.
	old, err := setup.Written([]byte(file), known)
	if err != nil {
		t.Fatal(err)
	}
	next, err := old.With([]string{"getter", "shows", "screen"}, "", known)
	if err != nil {
		t.Fatal(err)
	}
	now := oldThere()
	now.Containers = map[string]bool{"croft-getter": true, "croft-shows": true}
	change, err := next.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range change.Steps {
		if step.Do == engine.Add && step.Entry.What == "a folder" {
			t.Error("Croft adds a folder to an app that has its own")
		}
		if f := step.File; f != nil && strings.HasSuffix(f.Path, "compose.yaml") {
			if !strings.Contains(f.Text, "- /srv/croft/data/library:/data/library:ro\n      - /mnt/films:/films:rslave") || !strings.Contains(f.Text, `"8000:81"`) {
				t.Errorf("the new Compose file is\n%s", f.Text)
			}
		}
	}

	// A croft.yaml that somebody wrote without the old shares doesn't take them away.
	short, err := setup.Read([]byte("format: 1\nfolder: /srv/croft\nuser: \"1000:100\"\ntimezone: Europe/London\napps: [getter, shows]\n"), known)
	if err != nil {
		t.Fatal(err)
	}
	short.Settle(&old, now)
	if again, err := short.Compose(); err != nil || !strings.Contains(string(again), "/mnt/films:/films") {
		t.Errorf("got %v\n%s", err, again)
	}
}

func TestMoveOverRefuses(t *testing.T) {
	known := comers(t)
	m := moving(known)
	m.Apps = m.Apps[1:]
	if _, err := setup.From(m, "/srv/croft", "Europe/London", known); err == nil || !strings.Contains(err.Error(), "Shows needs one of these apps: getter") {
		t.Errorf("without a download client, got %v", err)
	}
	m = moving(known)
	s, err := setup.From(m, "/srv/croft", "Europe/London", known)
	if err != nil {
		t.Fatal(err)
	}
	now := oldThere()
	now.Used = func(string) bool { return true }
	if _, _, err := s.Move(m, now); err == nil || !strings.Contains(err.Error(), "there is something in") {
		t.Errorf("with something in the folder, got %v", err)
	}
	for _, text := range []string{"moved: {from: x, apps: [], shares: ['/a:/b:${X}']}", "moved: {from: x, apps: [], ports: {shows/web: 0}}"} {
		if _, err := setup.Read([]byte(wanted("player", text+"\n")), packs(t)); err == nil || !strings.Contains(err.Error(), "moved.") {
			t.Errorf("with %s, got %v", text, err)
		}
	}
}
