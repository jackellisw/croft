package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

type object = map[string]any

// A composed stack is one that Docker Compose started.
type composed struct {
	containers []object
	// hashes are what the Compose file would give now, by service.
	hashes map[string]string
	newest string
	// label is the version in the labels of the newest image.
	label string
	table []mounts.Entry
	old   []string
	// pinned is the newer image for a Compose file that names one exact image.
	pinned *engine.Pinned
	// names are the images on this machine that aren't sha256:old, by name.
	names map[string]string
	// read answers for a value in an app's settings. Without it, there is none.
	read  func(pack.KeySource) (string, appkey.State)
	scope docker.Scope
	// packs take the place of the usual ones.
	packs []pack.Pack
}

// images answers what each container's image name stands for.
func (s composed) images(answer func(path string, body any)) {
	seen := map[string]bool{}
	for _, c := range s.containers {
		name := c["Config"].(object)["Image"].(string)
		if seen[name] {
			continue
		}
		seen[name] = true
		id := s.names[name]
		if id == "" {
			id = "sha256:old"
		}
		answer("/images/"+name+"/json", object{"Id": id})
	}
}

func service(name, image string, more object) object {
	c := object{
		"Id": "id-" + name, "Name": "/" + name, "Image": "sha256:old", "State": object{"Running": true},
		"Config": object{"Image": image, "Labels": object{
			"com.docker.compose.project": "media", "com.docker.compose.service": name, "com.docker.compose.config-hash": "same",
			"com.docker.compose.project.working_dir": "/srv", "com.docker.compose.project.config_files": "/srv/compose.yaml",
		}},
		"HostConfig": object{"NetworkMode": "media"},
	}
	for name, value := range more {
		c[name] = value
	}
	return c
}

func settings(source string) []object {
	return []object{{"Type": "bind", "Source": source, "Destination": "/config", "Propagation": "rprivate"}}
}

// config describes the stack to the engine.
func (s composed) config(t *testing.T) engine.Config {
	t.Helper()
	mux := http.NewServeMux()
	answer := func(path string, body any) {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(body) })
	}
	answer("/containers/json", s.containers)
	for _, c := range s.containers {
		answer("/containers/"+c["Id"].(string)+"/json", c)
	}
	s.images(answer)
	answer("/images/sha256:old/json", object{"RepoDigests": []string{"example.org/test/player@sha256:first"}})
	answer("/images/example.org/test/player@"+s.newest+"/json", object{"Config": object{"Labels": object{"org.opencontainers.image.version": s.label}}})
	for _, tag := range []string{"latest", "2", "1.9.0"} {
		answer("/distribution/example.org/test/player:"+tag+"/json", object{"Descriptor": object{"digest": s.newest}})
	}
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(mux)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	packs := s.packs
	if packs == nil {
		packs = []pack.Pack{parse(t, providerPack), parse(t, strings.ReplaceAll(playerPack, "PORT", "80")+inDatabase), parse(t, tablesPack)}
	}
	return engine.Config{
		Packs:      packs,
		Docker:     docker.New(socket).Only(s.scope),
		HostMounts: func() ([]mounts.Entry, error) { return s.table, nil },
		ReadKey: func(_ context.Context, _, _ string, source pack.KeySource) (string, appkey.State) {
			if s.read == nil {
				return "", appkey.Missing
			}
			return s.read(source)
		},
	}
}

func (s composed) plan(t *testing.T, container string) (engine.Update, error) {
	t.Helper()
	hash := func(_ context.Context, c docker.Compose) (string, error) {
		if h := s.hashes[c.Service]; h != "" {
			return h, nil
		}
		return "same", nil
	}
	newer := func(docker.Container) (engine.Pinned, error) {
		if s.pinned == nil {
			return engine.Pinned{}, engine.Refusal("it names one exact image")
		}
		return *s.pinned, nil
	}
	return engine.PlanUpdate(t.Context(), s.config(t), hash, newer, container, "/state/copies/films/2", s.old)
}

const player = "example.org/test/player:latest"

// inDatabase lets the player keep its data in the tables app.
const (
	inDatabase = `
links:
  - job: database
    settings:
      host: [{env: PLAYER_DATABASE}]
      usual_port: 5432
      hidden: [{env: PLAYER_LOGIN}, {file: /config/settings.json, format: json, at: login}]
`
	tablesPack = `
format: 1
id: tables
name: Tables
job: database
recognise: {images: ["*/tables"]}
run: {ports: {sql: 5432}}
api: {port: sql}
checks:
  - {id: answers, listens: true, ok: It answers., broken: It isn't answering.}
`
)

func TestPlanUpdate(t *testing.T) {
	s := composed{newest: "sha256:second", old: []string{"/state/copies/films/1/1"}, containers: []object{
		service("films", player, object{"Mounts": settings("/srv/films settings")}),
		service("helper", "example.org/unknown", object{"HostConfig": object{"NetworkMode": "container:id-films"}}),
	}}
	u, err := s.plan(t, "films")
	if err != nil {
		t.Fatal(err)
	}
	const run = "docker run --rm --pull never --network none --user 0 --cap-drop ALL "
	const files = "docker compose --project-name media --project-directory /srv --file /srv/compose.yaml "
	const write = "--cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add FOWNER --cap-add FSETID "
	want := []string{
		"docker pull --quiet example.org/test/player@sha256:second",
		"docker tag sha256:old croft-undo/films:2",
		run + "--cap-add DAC_READ_SEARCH --mount 'type=bind,source=/srv/films settings,target=/croft,readonly' --entrypoint du sha256:old -x -s -k /croft",
		files + "stop films helper",
		run + write + "--mount 'type=bind,source=/srv/films settings,target=/croft/from,readonly' --mount type=bind,source=/state/copies/films/2/1,target=/croft/to --entrypoint cp sha256:old -a /croft/from/. /croft/to/",
		run + "--cap-add DAC_OVERRIDE --cap-add FOWNER --mount type=bind,source=/state/copies/films/1/1,target=/croft --entrypoint find sha256:old /croft -xdev -mindepth 1 -delete",
		"docker tag example.org/test/player@sha256:second example.org/test/player:latest",
		files + "up --detach --no-deps --no-build --pull never films helper",
	}
	var got []string
	for _, step := range u.Steps {
		got = append(got, step.Command())
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// What Croft takes back depends on how far it got.
	for started, want := range map[int]string{3: "", 4: "compose start", 6: "compose start", 7: "tag, compose start", 8: "compose stop, empty, copy, tag, compose up"} {
		var back []string
		for _, b := range u.Back {
			if started >= b.From && (b.Until == 0 || started < b.Until) {
				back = append(back, string(b.Do))
			}
		}
		if got := strings.Join(back, ", "); got != want {
			t.Errorf("after starting step %d, the way back is %q, want %q", started, got, want)
		}
	}
}

// Two containers can use one image under the same name.
func TestPlanUpdateOfASharedName(t *testing.T) {
	films := service("films", player, object{"Mounts": settings("/srv/films")})
	again := service("films-4k", player, object{"Mounts": settings("/srv/films-4k")})
	u, err := composed{newest: "sha256:second", containers: []object{films, again}}.plan(t, "films")
	if err != nil || !strings.Contains(strings.Join(u.Breaking, " "), "croft update films-4k") || len(u.Back) == 0 {
		t.Errorf("films-4k would get the new version with no copy of its data. The plan says only %q, %v", u.Breaking, err)
	}
	// The other one has been updated, so the name must not stay with the old image.
	again["Image"] = "sha256:second-id"
	u, err = composed{newest: "sha256:second", containers: []object{films, again}, names: map[string]string{player: "sha256:second-id"}}.plan(t, "films")
	if err != nil {
		t.Fatal(err)
	}
	if last := u.Back[len(u.Back)-1]; last.Command() != "docker tag sha256:second-id "+player {
		t.Errorf("the last step back is %s", last.Command())
	}
}

// The Compose file names the image with its digest, so Croft changes the file.
func TestPlanUpdateInTheFile(t *testing.T) {
	films := service("films", player+"@sha256:first", object{"Mounts": settings("/srv/films")})
	next := engine.Pinned{Image: "example.org/test/player:2@sha256:second", File: engine.File{Path: "/srv/compose.yaml", Old: "one\n", Text: "two\n"}}
	u, err := composed{containers: []object{films}, pinned: &next}.plan(t, "films")
	if err != nil {
		t.Fatal(err)
	}
	var steps, back []string
	for _, s := range u.Steps {
		steps = append(steps, string(s.Do))
		if s.Do == engine.Pull && s.Image != next.Image {
			t.Errorf("Croft would download %s", s.Image)
		}
		if s.File != nil && (s.File.Old != "one\n" || s.File.Text != "two\n") {
			t.Errorf("Croft would write %+v", s.File)
		}
	}
	for _, b := range u.Back {
		back = append(back, string(b.Do))
		if b.File != nil && (b.File.Old != "two\n" || b.File.Text != "one\n") {
			t.Errorf("Croft would put back %+v", b.File)
		}
	}
	if got, want := strings.Join(steps, ", "), "pull, tag, measure, compose stop, copy, write file, compose up"; got != want {
		t.Errorf("Croft would %s, want %s", got, want)
	}
	if got, want := strings.Join(back, ", "), "compose stop, empty, copy, write file, compose up, compose start"; got != want {
		t.Errorf("the way back is %s, want %s", got, want)
	}
	if u.Newest != "sha256:second" {
		t.Errorf("newest is %q", u.Newest)
	}
}

// A version is there only if something names it.
func TestVersions(t *testing.T) {
	const next = "sha256:second"
	in := func(labels object, env ...string) object {
		films := service("films", player, object{"Mounts": settings("/srv/films")})
		config := films["Config"].(object)
		config["Env"] = env
		for name, value := range labels {
			config["Labels"].(object)[name] = value
		}
		return films
	}
	const label = "org.opencontainers.image.version"
	below := in(object{label: "24.04"})
	below["Config"].(object)["Image"] = "example.org/test/player:1.9.0"
	moving := in(object{label: "2.0.1"})
	moving["Config"].(object)["Image"] = "example.org/test/player:2"
	fixed := in(nil)
	fixed["Config"].(object)["Image"] = "example.org/test/player:1.9.0@sha256:first"
	tests := []struct {
		name     string
		stack    composed
		from, to string
	}{
		{"nothing names one", composed{containers: []object{in(nil)}}, "", ""},
		{"the image's label", composed{containers: []object{in(object{label: "2.0.1-ls5"})}, label: "2.0.2-ls6"}, "2.0.1", "2.0.2"},
		{"another image with the same version", composed{containers: []object{in(object{label: "2.0.1"})}, label: "2.0.1"}, "2.0.1", ""},
		{"a tag that moves on", composed{containers: []object{moving}}, "2.0.1", ""},
		{"a label from the image underneath", composed{containers: []object{below}, label: ""}, "1.9.0", ""},
		{"a label that isn't a version", composed{containers: []object{in(object{label: "latest"})}, label: "a <b>"}, "", ""},
		{"the app's own variable", composed{containers: []object{in(nil, "PLAYER_VERSION=1.8")}}, "1.8", ""},
		{"the tags of exact images", composed{containers: []object{fixed}, pinned: &engine.Pinned{Image: "example.org/test/player:2@" + next}}, "1.9.0", "2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.stack.newest = next
			u, err := tt.stack.plan(t, "films")
			if err != nil {
				t.Fatal(err)
			}
			apps, err := engine.Apps(t.Context(), tt.stack.config(t))
			if err != nil || len(apps) != 1 {
				t.Fatal(apps, err)
			}
			if from := apps[0].Version; from != tt.from || u.To != tt.to {
				t.Errorf("got %q to %q, want %q to %q", from, u.To, tt.from, tt.to)
			}
		})
	}
}

// Croft can't always read an app's settings. Then it can't promise that an undo
// brings all the data back, so it has to say so first.
func TestPlanUpdateCannotSeeTheSettings(t *testing.T) {
	for state, warns := range map[appkey.State]bool{appkey.Denied: true, appkey.Failed: true, appkey.Missing: false} {
		films := service("films", player, object{"Mounts": settings("/srv/films")})
		u, err := composed{newest: "sha256:second", containers: []object{films}, read: func(pack.KeySource) (string, appkey.State) { return "", state }}.plan(t, "films")
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(strings.Join(u.Breaking, " "), "can't tell whether its data is in a database"); got != warns {
			t.Errorf("the settings are %s, and the plan says %q", state, u.Breaking)
		}
	}
}

func TestPlanUpdateRefuses(t *testing.T) {
	films := func(more object) object {
		all := object{"Mounts": settings("/srv/films")}
		for name, value := range more {
			all[name] = value
		}
		return service("films", player, all)
	}
	other := service("elsewhere", "example.org/unknown", object{"HostConfig": object{"NetworkMode": "container:id-films"}})
	other["Config"].(object)["Labels"].(object)["com.docker.compose.project"] = "another"
	byHand := films(nil)
	byHand["Config"].(object)["Labels"] = object{}
	tables := service("tables", "example.org/test/tables", nil)
	inTables := films(nil)
	inTables["Config"].(object)["Env"] = []string{"PLAYER_DATABASE=tables"}
	inHidden := films(nil)
	inHidden["Config"].(object)["Env"] = []string{"PLAYER_LOGIN=Host=tables;Password=rig-only"}
	exact := films(nil)
	exact["Config"].(object)["Image"] = player + "@sha256:first"
	mount := []object{{"Source": "/srv/mnt", "Destination": "/data", "Propagation": "rshared"}}
	seesOnce := append(settings("/srv/films"), object{"Source": "/srv/mnt", "Destination": "/data", "Propagation": "rprivate"})
	tests := []struct {
		name   string
		change func(*composed)
		ask    string
		say    string
	}{
		{"nothing is newer", func(s *composed) { s.newest = "sha256:first" }, "films", "already has the newest"},
		{"an app that Croft doesn't know", func(*composed) {}, "shows", "doesn't know"},
		{"it isn't running", func(s *composed) { s.containers[0]["State"] = object{} }, "films", "isn't running"},
		{"Compose didn't start it", func(s *composed) { s.containers[0] = byHand }, "films", "Docker Compose didn't start"},
		{"another version of a container in its network was downloaded", func(s *composed) {
			s.containers = append(s.containers, service("helper", "example.org/unknown", object{"HostConfig": object{"NetworkMode": "container:id-films"}}))
			s.names = map[string]string{"example.org/unknown": "sha256:other"}
		}, "films", "container helper"},
		{"it is fixed to one image", func(s *composed) { s.containers[0] = exact }, "films", "one exact image"},
		{"the file has other changes", func(s *composed) { s.hashes = map[string]string{"films": "other"} }, "films", "aren't running yet"},
		{"its data is in a database", func(s *composed) { s.containers = []object{inTables, tables} }, "films", "Player keeps its data in a database"},
		{"its environment holds a login for a database", func(s *composed) { s.containers = []object{inHidden} }, "films", "Player keeps its data in a database"},
		{"its settings hold a login for a database", func(s *composed) {
			s.read = func(pack.KeySource) (string, appkey.State) { return "Host=tables;Password=rig-only", appkey.Found }
		}, "films", "Player keeps its data in a database"},
		{"a pack without an image", func(s *composed) { s.containers = []object{tables} }, "tables", "it can't update it yet"},
		{"its data is inside the container", func(s *composed) { s.containers[0]["Mounts"] = nil }, "films", "inside its container"},
		{"something is mounted in its data", func(s *composed) { s.table = []mounts.Entry{{Path: "/srv/films/library", Type: "nfs"}} }, "films", "mounted at /srv/films/library"},
		{"another stack uses its network", func(s *composed) { s.containers = append(s.containers, other) }, "films", "isn't in the same Compose file"},
		{"a stack that Croft doesn't look after uses its network", func(s *composed) {
			s.scope.Project = "media"
			s.containers[0]["Labels"] = s.containers[0]["Config"].(object)["Labels"]
			s.containers = append(s.containers, other)
		}, "films", "isn't in the same Compose file"},
		{"it is in a stack that Croft doesn't look after", func(s *composed) { s.scope.Project = "mine" }, "films", "doesn't know"},
		{"another app would lose its mount", func(s *composed) {
			s.containers = []object{service("source", "test/provider:1", object{"Args": []string{"mount"}, "Mounts": mount}), films(object{"Mounts": seesOnce})}
		}, "source", "Player would lose the mount"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := composed{newest: "sha256:second", containers: []object{films(nil)}}
			tt.change(&s)
			u, err := s.plan(t, tt.ask)
			var no engine.Refusal
			if !errors.As(err, &no) || !strings.Contains(err.Error(), tt.say) || u.Steps != nil {
				t.Errorf("got %v and %d steps, want a refusal that says %q", err, len(u.Steps), tt.say)
			}
			if strings.Contains(fmt.Sprint(err, u), "rig-only") {
				t.Error("Croft shows the password")
			}
		})
	}
}

// An update makes an app begin again, which can take it more than an hour.
func TestPlanUpdateWhileLoading(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	t.Cleanup(app.Close)
	port := strconv.Itoa(app.Listener.Addr().(*net.TCPAddr).Port)
	sender := service("sender", "test/sender:1", object{"HostConfig": object{"NetworkMode": "host"}, "Mounts": settings("/srv/sender")})
	cfg := composed{newest: "sha256:second", containers: []object{sender}}.config(t)
	cfg.Packs = []pack.Pack{parse(t, strings.NewReplacer("LOADING", "status: 503", "PORT", port).Replace(loadingPack))}
	cfg.Addresses = []net.IP{net.IPv4(127, 0, 0, 1)}
	same := func(context.Context, docker.Compose) (string, error) { return "same", nil }
	_, err := engine.PlanUpdate(t.Context(), cfg, same, nil, "sender", "/state/copies/sender/1", nil)
	if err == nil || !strings.Contains(err.Error(), "isn't ready yet") {
		t.Errorf("got %v", err)
	}
}
