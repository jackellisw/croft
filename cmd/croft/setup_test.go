package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

func TestCanBuild(t *testing.T) {
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	pick := func(job pack.Job) string {
		return known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == job && p.Run != nil })].ID
	}
	player, vpn := pick(pack.MediaServer), pick(pack.VPN)
	name := "croft-" + player
	tests := []struct {
		name, apps string
		uid        int
		// there is a container's name and compose its folder, if there is one.
		there, compose string
		details        string
		want           string
	}{
		{name: "an empty machine", apps: player},
		{name: "a container with the usual name", apps: player, there: player},
		{name: "somebody else's container", apps: player, there: name, want: "there are containers with these names already: " + name},
		{name: "the same name in another folder", apps: player, there: name, compose: "/elsewhere", want: "there are containers with these names already: " + name},
		{name: "a mistake in the details", apps: vpn, details: "A=1\nsecret/word", want: "croft can't use FOLDER/" + vpn + ".env: line 2 doesn't look like NAME=value"},
		{name: "a container that Compose would remove", apps: player, there: "stranger", compose: "/elsewhere", want: "Croft didn't put them there: stranger"},
		{name: "its own container without its file", apps: player, there: name, compose: "FOLDER", want: "but FOLDER/compose.yaml is gone: " + name},
		{name: "an unrelated container", apps: player, there: "stranger"},
		{name: "another user", apps: player, uid: os.Getuid() + 1, want: "Croft can't make files for user"},
		{name: "details are missing", apps: vpn, want: "FOLDER/" + vpn + ".env, one NAME=value on each line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			in := func(text string) string { return strings.ReplaceAll(text, "FOLDER", dir) }
			if tt.details != "" {
				if err := os.WriteFile(dir+"/"+vpn+".env", []byte(tt.details), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.uid == 0 {
				tt.uid = os.Getuid()
			}
			stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s]\n", dir, tt.uid, os.Getgid(), tt.apps), known)
			if err != nil {
				t.Fatal(err)
			}
			var containers []string
			if tt.there != "" {
				containers = append(containers, inspected(tt.there, in(tt.compose)))
			}
			client := serveContainers(t, containers...)

			err = canBuild(t.Context(), engine.Config{Docker: client}, stack, nil)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), in(tt.want))) {
				t.Errorf("got %v, want %q", err, in(tt.want))
			}
		})
	}
}

func TestReadBuilt(t *testing.T) {
	file := t.TempDir() + "/compose.yaml"
	if built, err := readBuilt(file); built != nil || err != nil {
		t.Errorf("no file: %v, %v", built, err)
	}
	if err := os.WriteFile(file, []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBuilt(file); !errors.Is(err, setup.ErrNotOurs) || !strings.Contains(err.Error(), file) {
		t.Errorf("somebody else's file: %v", err)
	}
}

// inspected is what Docker says about a running container. folder is the one with its Compose file, if any.
func inspected(name, folder string) string {
	c := there{name: name, folder: folder, running: true}
	if folder != "" {
		c.project = "croft"
	}
	return c.String()
}

// there is a container that Docker knows.
type there struct {
	name, image, project, folder string
	running                      bool
	// port on this machine leads to inside, and shares is a folder of this machine that it uses.
	port, inside int
	shares       string
}

// String is both what Docker lists and what it says about one container.
func (c there) String() string {
	labels, ports, mounts := map[string]string{}, map[string]any{}, []any{}
	if c.project != "" {
		labels = map[string]string{
			"com.docker.compose.project": c.project, "com.docker.compose.service": "x",
			"com.docker.compose.project.config_files": "x", "com.docker.compose.project.working_dir": c.folder,
		}
	}
	if c.port != 0 {
		ports[strconv.Itoa(c.inside)+"/tcp"] = []any{map[string]string{"HostPort": strconv.Itoa(c.port)}}
	}
	if c.shares != "" {
		mounts = append(mounts, map[string]string{"Type": "bind", "Source": c.shares, "Destination": "/data"})
	}
	said, err := json.Marshal(struct {
		ID, Name                  string
		Names                     []string
		State, Config, HostConfig map[string]any
		Labels                    map[string]string
		Mounts                    []any
	}{
		c.name, "/" + c.name, []string{"/" + c.name},
		map[string]any{"Running": c.running}, map[string]any{"Image": cmp.Or(c.image, "x"), "Labels": labels}, map[string]any{"PortBindings": ports},
		labels, mounts,
	})
	if err != nil {
		panic(err)
	}
	return string(said)
}

func serveContainers(t *testing.T, containers ...string) *docker.Client {
	t.Helper()
	return docker.New(serveSocket(t, containers...))
}

func serveSocket(t *testing.T, containers ...string) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			_, _ = io.WriteString(w, "["+strings.Join(containers, ",")+"]")
			return
		}
		for _, c := range containers {
			if strings.HasPrefix(c, `{"ID":"`+strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/containers/"), "/json")+`"`) {
				_, _ = io.WriteString(w, c)
			}
		}
	}))
	_ = daemon.Listener.Close()
	daemon.Listener = l
	daemon.Start()
	t.Cleanup(daemon.Close)
	return socket
}

func TestCanTakeBack(t *testing.T) {
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	player := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == pack.MediaServer && p.Run != nil })].ID
	stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: /srv\nuser: \"1000:1000\"\ntimezone: Etc/UTC\napps: [%s]\n", player), known)
	if err != nil {
		t.Fatal(err)
	}
	text, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	down := engine.Step{Do: engine.ComposeDown, File: &engine.File{Old: string(text), Text: string(text)}}
	forget := engine.Step{Do: engine.Remove, Container: "keeper", Entry: &engine.Entry{What: "Loader"}}
	release := forget
	release.Do = engine.Release
	for _, tt := range []struct {
		name  string
		there []string
		steps []engine.Step
		want  string
	}{
		{"as Croft left it", []string{inspected("croft-"+player, "/srv")}, []engine.Step{down}, ""},
		{"somebody added a container", []string{inspected("croft-"+player, "/srv"), inspected("mine", "/srv")}, []engine.Step{down}, "Croft didn't put them there: mine"},
		{"an app that Croft has to ask is gone", []string{inspected("croft-"+player, "/srv")}, []engine.Step{forget, down}, "Container keeper isn't running"},
		{"an app that Croft has to ask for new downloads is gone", []string{inspected("croft-"+player, "/srv")}, []engine.Step{release, down}, "Container keeper isn't running"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := canTakeBack(t.Context(), engine.Config{Docker: serveContainers(t, tt.there...)}, change.Plan{Steps: tt.steps})
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

// player returns the pack of a media server that Croft can set up.
func player(t *testing.T) pack.Pack {
	t.Helper()
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	return known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == pack.MediaServer && p.Run != nil })]
}

// onMachine makes a machine with these containers, where nobody chose a stack yet.
func onMachine(t *testing.T, containers ...there) {
	t.Helper()
	said := make([]string, 0, len(containers))
	for _, c := range containers {
		said = append(said, c.String())
	}
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, said...))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

func TestKeepsApart(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	shares := func(folder string) there { return there{name: "films", shares: folder} }
	for _, tt := range []struct {
		name, folder string
		other        there
		want         string
	}{
		{"apart", "/srv/new", shares("/srv/old"), ""},
		{"a name that only starts the same", "/srv/media2", shares("/srv/media"), ""},
		{"the same", "/srv/media", shares("/srv/media"), "croft can't use /srv/media, because container films uses /srv/media."},
		{"inside", "/srv/media/new", shares("/srv/media"), "container films uses /srv/media."},
		{"above", "/srv", shares("/srv/media/films"), "container films uses /srv/media/films."},
		{"through a link", link + "/new", shares(dir), "container films uses " + dir},
		{"with its Compose file", "/opt/media", there{name: "films", project: "media", folder: "/opt/media"}, "the Compose file of container films is there"},
		// A tool that watches the machine sees everything, and uses none of it.
		{"the whole machine", "/srv/media", shares("/"), ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			containers := all(t, tt.other)
			if err := keepsApart(containers, tt.folder); tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
	// A tool that makes backups of the stack can come later.
	if err := keepsApart(all(t, shares("/srv/media"), there{name: "croft-films", project: "croft", folder: "/srv/media"}), "/srv/media"); err != nil {
		t.Errorf("the stack is there already: %v", err)
	}
}

func all(t *testing.T, containers ...there) []docker.Container {
	t.Helper()
	onMachine(t, containers...)
	found, err := docker.New(strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")).Everything(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestListening(t *testing.T) {
	for network, address := range map[string]string{"tcp4": "127.0.0.1:0", "tcp6": "[::1]:0"} {
		l, err := (&net.ListenConfig{}).Listen(t.Context(), network, address)
		if err != nil {
			t.Logf("no %s here: %v", network, err)
			continue
		}
		port := l.Addr().(*net.TCPAddr).Port
		if ports, err := listening(); err != nil || !ports[port] {
			t.Errorf("%s: Croft doesn't see that something listens on %d: %v", network, port, err)
		}
		_ = l.Close()
		if ports, err := listening(); err != nil || ports[port] {
			t.Errorf("%s: nothing listens on %d any more: %v", network, port, err)
		}
	}
}

// A person who picks a quality gets the app that brings it about, and reads what
// a film takes before they say yes.
func TestPlanNewWithAQuality(t *testing.T) {
	onMachine(t)
	found, err := findChoices(t.Context(), "")
	if err != nil || found.Quality == nil {
		t.Fatalf("Croft asks %+v, %v", found.Quality, err)
	}
	apps := []string{found.Quality.For[0]}
	for _, job := range []pack.Job{pack.IndexerManager, pack.DownloadClient} {
		i := slices.IndexFunc(found.Apps, func(c api.Choice) bool {
			return c.Job == string(job) && (c.Usual || job == pack.IndexerManager) && c.Takes == nil && !c.Alone
		})
		if i < 0 {
			t.Fatalf("there is no %s", job)
		}
		apps = append(apps, found.Apps[i].ID)
	}
	pick := found.Quality.Choices[1]
	wanted := api.Wanted{Folder: t.TempDir() + "/media", Apps: apps, Quality: pick.ID, Typed: map[string]string{"login.name": "sam", "login.password": "a made-up one"}}
	work, err := planNew(t.Context(), "", wanted)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(work.Review.Apps, found.Quality.Name) || !strings.Contains(work.Why, pick.Name) || !strings.Contains(work.Why, pick.Size) || !strings.Contains(work.Review.Compose, "quality: "+pick.ID+"\n") {
		t.Errorf("the plan has %v, and says %q", work.Review.Apps, work.Why)
	}
	wanted.Quality = ""
	if work, err = planNew(t.Context(), "", wanted); err != nil || slices.Contains(work.Review.Apps, found.Quality.Name) || strings.Contains(work.Why, found.Quality.Choices[0].Name) {
		t.Errorf("nobody picked a quality, and the plan has %v and says %q, %v", work.Review.Apps, work.Why, err)
	}
	wanted.Quality = "huge"
	if _, err = planNew(t.Context(), "", wanted); err == nil || !strings.Contains(err.Error(), "uality must be one of") {
		t.Errorf("got %v", err)
	}
}

// Somebody made a stack by hand, with the usual names and ports. A new one
// gets its own.
func TestPlanBesideAnotherStack(t *testing.T) {
	p := player(t)
	usual := slices.Sorted(maps.Values(p.Run.Ports))[0]
	folder := t.TempDir()
	onMachine(t,
		there{name: p.ID, image: p.Recognise.Images[0], project: "media", folder: "/opt/media", port: usual, shares: folder + "/old"},
		there{name: "croft-" + p.ID},
	)
	found, err := findChoices(t.Context(), "")
	if err != nil || found.Why != "" {
		t.Fatalf("the page can't set up a stack: %q, %v", found.Why, err)
	}
	wanted := api.Wanted{Folder: folder + "/new", Apps: []string{p.ID}}
	if _, err := planNew(t.Context(), "", wanted); err == nil || !strings.Contains(err.Error(), "here are containers with these names already: croft-"+p.ID) {
		t.Errorf("a container with Croft's name for it: %v", err)
	}

	onMachine(t, there{name: p.ID, image: p.Recognise.Images[0], project: "media", folder: "/opt/media", port: usual, shares: folder + "/old"})
	work, err := planNew(t.Context(), "", wanted)
	if err != nil {
		t.Fatal(err)
	}
	if ports := work.Review.Ports; len(ports) != 1 || ports[0].App != p.Name || ports[0].Port == usual {
		t.Errorf("got ports %+v, and %d is taken", ports, usual)
	}
	if text := describePlan(work.Plan); len(work.Plan.Ports) != 1 || !strings.Contains(text, "where the apps answer") || !strings.Contains(text, work.Plan.Ports[0]) {
		t.Errorf("the plan doesn't show the port:\n%s", text)
	}
	for _, step := range work.Plan.Steps {
		if step.Container == p.ID {
			t.Errorf("the plan touches the other stack: %s", step.Say())
		}
	}
	if !strings.Contains(work.Review.Compose, "container_name: croft-"+p.ID+"\n") {
		t.Errorf("the container has the wrong name:\n%s", work.Review.Compose)
	}

	wanted.Folder = folder + "/old/new"
	if _, err := planNew(t.Context(), "", wanted); err == nil || !strings.Contains(err.Error(), "container "+p.ID+" uses "+folder+"/old") {
		t.Errorf("a folder of the other stack: %v", err)
	}
}
