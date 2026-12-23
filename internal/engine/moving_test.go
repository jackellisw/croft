package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// heldPack is an app that can move. ID is its name, and MOVES what the test adds.
const heldPack = `
format: 1
id: ID
name: NAME
job: JOB
recognise: {images: ["*/ID"]}
run:
  image: example.org/ID
  version: 2.0.1.5-ls3
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
  folders: {config: /config}
  user_env: [PUID, PGID]
api:
  port: web
  header: X-Key
  value: "{key}"
  key: [{env: ID_KEY}, {file: /config/config.xml, format: xml, at: Key}]
calls:
  info: {get: /info, effect: none}
  roots: {get: /roots, effect: none}
  clients: {get: /clients, effect: none}
  apps: {get: /apps, effect: none}
  sites: {get: /sites, effect: none}
  names: {get: /names, effect: none}
  add-name: {post: /names, form: true, body: {value: "{names}"}, effect: change, why: Answers to one more name.}
  save-client: {put: "/clients/{id}", query: {force: "true"}, effect: change, why: Changes it.}
  save-app: {put: "/apps/{id}", effect: change, why: Changes it.}
checks:
  - {id: answers, call: info, must: {at: version, exists: true}, ok: Fine., broken: Not fine.}
MOVES`

const showsMoves = `needs: [{folder: library, access: write, where: {call: roots, each: ., paths: path}}]
moves:
  files: [config.xml, shows.db]
  to: /config
  version: {call: info, at: version}
  folders: [{call: info, paths: bin}]
  joins: [{call: clients, each: ., only: [{at: "on", is: true}], name: name, host: host, port: port, save: {call: save-client}}]
`

const loaderMoves = `source: usenet-downloaded
moves:
  files: [loader.ini]
  to: /config
  version: {call: info, at: version}
  folders: [{call: info, paths: complete, shared: true}]
  welcome: {call: names, each: names, add: add-name}
`

const finderMoves = `moves:
  files: [config.xml, finder.db]
  to: /config
  version: {call: info, at: version}
  joins:
    - {call: apps, each: ., name: name, url: url, own: mine, save: {call: save-app}}
    - {call: sites, each: ., name: name, url: url}
`

// A crowd is one container with several apps in it.
type crowd struct {
	c      map[string]any
	extra  []map[string]any
	places []appkey.Place
	part   bool
	// answers has each app's answers by ID and path. SHOWS, LOADER and OTHER stand for ports.
	answers map[string]string
	table   []mounts.Entry
	inside  []mounts.Entry
	noTable bool
	probe   map[string]mounts.State
	owner   mounts.Owner
	key     string
	ports   map[string]string
	// asked counts the calls to the apps.
	asked atomic.Int64
}

func newCrowd() *crowd {
	c := container("media", "example.org/everything", nil, "")
	c["HostConfig"] = map[string]any{"NetworkMode": "home", "RestartPolicy": map[string]any{"Name": "unless-stopped"}}
	c["Mounts"] = []map[string]any{
		{"Source": "/srv/old", "Destination": "/config", "RW": true, "Propagation": "rprivate"},
		{"Source": "/srv/media", "Destination": "/media", "RW": true, "Propagation": "rslave"},
		{"Source": "/etc/localtime", "Destination": "/etc/localtime", "RW": false},
	}
	return &crowd{
		c:      c,
		places: []appkey.Place{{ID: "shows", Folder: "shows"}, {ID: "loader", Folder: "loader"}, {ID: "finder", Folder: "finder"}, {ID: "other", Folder: "other"}},
		answers: map[string]string{
			"shows/info":    `{"version":"2.0.1.4","bin":""}`,
			"shows/roots":   `[{"path":"/media/tv"}]`,
			"shows/clients": `[{"id":3,"on":true,"name":"Loads","host":"localhost","port":LOADER}]`,
			"loader/info":   `{"version":"1.9","complete":"/media/done"}`,
			"loader/names":  `{"names":["media"]}`,
			"finder/info":   `{"version":"2.0.1"}`,
			"finder/apps":   `[{"id":1,"name":"TV","url":"http://localhost:SHOWS/tv","mine":"http://127.0.0.1:FINDER"}]`,
			"finder/sites":  `[{"id":1,"name":"Site","url":"https://site.example"}]`,
			"other/info":    `{"version":"1.0"}`,
		},
		probe: map[string]mounts.State{"/srv/media": mounts.Live, "/srv/media/tv": mounts.Live},
		owner: mounts.Owner{UID: 1000, GID: 100},
		key:   "right",
		ports: map[string]string{},
	}
}

func (w *crowd) config(t *testing.T) engine.Config {
	t.Helper()
	var packs []pack.Pack
	published := map[string]any{}
	for _, p := range [][4]string{{"shows", "Shows", "series-manager", showsMoves}, {"loader", "Loader", "download-client", loaderMoves}, {"finder", "Finder", "indexer-manager", finderMoves}, {"other", "Other", "series-manager", ""}} {
		id := p[0]
		app := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			w.asked.Add(1)
			body, ok := w.answers[id+r.URL.Path]
			switch {
			case r.Method != http.MethodGet:
				t.Errorf("%s got %s %s", id, r.Method, r.URL)
			case r.Header.Get("X-Key") != "right":
				rw.WriteHeader(http.StatusUnauthorized)
			case !ok:
				rw.WriteHeader(http.StatusNotFound)
			}
			for name, port := range w.ports {
				body = strings.ReplaceAll(body, name, port)
			}
			_, _ = io.WriteString(rw, body)
		}))
		app.Config.SetKeepAlivesEnabled(false)
		t.Cleanup(app.Close)
		port := strconv.Itoa(app.Listener.Addr().(*net.TCPAddr).Port)
		w.ports[strings.ToUpper(id)] = port
		packs = append(packs, parse(t, strings.NewReplacer("ID", id, "NAME", p[1], "JOB", p[2], "PORT", port, "MOVES", p[3]).Replace(heldPack)))
		published[port+"/tcp"] = []map[string]any{{"HostIp": "0.0.0.0", "HostPort": port}}
	}
	if w.c["NetworkSettings"] == nil {
		w.c["NetworkSettings"] = map[string]any{"Ports": published, "Networks": map[string]any{"home": map[string]any{"IPAddress": "127.0.0.1", "Aliases": []string{"media"}}}}
	}
	d := &stack{containers: append([]map[string]any{w.c}, w.extra...)}
	return engine.Config{
		Packs: packs, Docker: docker.New(d.serveDocker(t)), Keys: map[string]string{"media": "wrong"},
		HostMounts: func() ([]mounts.Entry, error) { return w.table, nil },
		Addresses:  []net.IP{net.ParseIP("192.0.2.7")},
		ContainerMounts: func(int) ([]mounts.Entry, error) {
			if w.noTable {
				return nil, errors.New("no")
			}
			return w.inside, nil
		},
		Dial:  func(context.Context, string) error { return nil },
		Owner: func(context.Context, string) (mounts.Owner, mounts.State) { return w.owner, mounts.Live },
		Probe: func(_ context.Context, path string) mounts.State {
			if state, ok := w.probe[path]; ok {
				return state
			}
			return mounts.Missing
		},
		FirstLink: func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live },
		ReadKey: func(_ context.Context, root, file string, _ pack.KeySource) (string, appkey.State) {
			if !strings.HasPrefix(root, "/srv/old/") || file != "config.xml" {
				t.Errorf("read a key from %s in %s", file, root)
			}
			if w.key == "" {
				return "", appkey.Denied
			}
			return w.key, appkey.Found
		},
		Seek: func(_ context.Context, root string, as []string, wants []appkey.Want) ([]appkey.Place, bool) {
			if root != "/srv/old" {
				return nil, true
			}
			if !slices.Equal(as, []string{"old", "config"}) || len(wants) != 4 {
				t.Errorf("looked for %v as %v", wants, as)
			}
			return w.places, !w.part
		},
	}
}

func TestFindSeveral(t *testing.T) {
	found := func(change func(*crowd)) (string, int, []string, int) {
		w := newCrowd()
		change(w)
		s, err := engine.FindSeveral(t.Context(), w.config(t))
		if err != nil {
			t.Fatal(err)
		}
		return s.Container.Name, len(s.Held), s.Unseen, int(w.asked.Load())
	}
	for _, tt := range []struct {
		name   string
		change func(*crowd)
		in     string
		held   int
		unseen string
	}{
		{"four apps", func(*crowd) {}, "media", 4, ""},
		{"two apps", func(w *crowd) { w.places = w.places[:2] }, "media", 2, ""},
		{"one app", func(w *crowd) { w.places = w.places[:1] }, "", 0, ""},
		{"one app twice", func(w *crowd) {
			w.places = []appkey.Place{{ID: "shows", Folder: "shows/a"}, {ID: "shows", Folder: "shows/b"}}
		}, "", 0, ""},
		{"none", func(w *crowd) { w.places = nil }, "", 0, ""},
		{"a folder that Croft can't open", func(w *crowd) { w.places, w.part = nil, true }, "", 0, "/srv/old"},
		{"a part that Croft can't open", func(w *crowd) { w.part = true }, "media", 4, "/srv/old"},
		{"a folder that is somewhere else", func(w *crowd) { w.table = []mounts.Entry{{Path: "/srv/old", Type: "nfs4"}} }, "", 0, "/srv/old"},
		{"an app that Croft knows", func(w *crowd) { w.c["Config"].(map[string]any)["Image"] = "example.org/some/shows" }, "", 0, ""},
		{"stopped", func(w *crowd) { w.c["State"] = map[string]any{"Running": false} }, "", 0, ""},
	} {
		in, held, unseen, asked := found(tt.change)
		if in != tt.in || held != tt.held || strings.Join(unseen, " ") != tt.unseen || asked != 0 {
			t.Errorf("%s: got %q with %d apps, unseen %v, %d calls", tt.name, in, held, unseen, asked)
		}
	}
}

func staying(m engine.Moving) string {
	var list []string
	for _, s := range m.Stay {
		list = append(list, s.Pack.ID+": "+s.Why)
	}
	return strings.Join(list, "; ")
}

func TestFindMoving(t *testing.T) {
	w := newCrowd()
	m, err := engine.FindMoving(t.Context(), w.config(t), 1000)
	if err != nil || m.No != "" || len(m.Apps) != 3 || staying(m) != "other: Croft can't move it yet" {
		t.Fatalf("got %+v, %v", m, err)
	}
	if m.UID != 1000 || m.GID != 100 || len(m.Shares) != 1 || m.Shares[0].Source != "/srv/media" {
		t.Errorf("got user %d:%d and shares %v", m.UID, m.GID, m.Shares)
	}
	finder, loader, shows := m.Apps[0], m.Apps[1], m.Apps[2]
	if fmt.Sprint(shows.Port.Outside) != w.ports["SHOWS"] || shows.Port.IP != "" || shows.Folder != "/srv/old/shows" {
		t.Errorf("shows is %+v", shows)
	}
	if e := loader.Welcome; e == nil || string(e.Body) != `{"value":"media, loader"}` || !e.Form || e.Post != "/names" || len(loader.Entries) != 0 {
		t.Errorf("the welcome is %+v", e)
	}
	step := engine.Step{Do: engine.Move, Container: "croft-finder", Entry: &finder.Entries[0]}
	want := fmt.Sprintf("In Finder, change the address of TV from http://localhost:%[1]s/tv and http://127.0.0.1:%[2]s to http://shows:%[1]s/tv and http://finder:%[2]s.", w.ports["SHOWS"], w.ports["FINDER"])
	if step.Say() != want {
		t.Errorf("got %q, want %q", step.Say(), want)
	}
	var item any
	if err := json.Unmarshal([]byte(strings.NewReplacer("LOADER", w.ports["LOADER"]).Replace(`{"id":3,"name":"Loads","host":"localhost","port":LOADER,"tag":"mine"}`)), &item); err != nil {
		t.Fatal(err)
	}
	path, body, err := shows.Entries[0].Change(item)
	if err != nil || path != "/clients/3?force=true" || !strings.Contains(string(body), `"host":"loader"`) || !strings.Contains(string(body), `"tag":"mine"`) {
		t.Errorf("got %s %s, %v", path, body, err)
	}
}

// Whatever Croft can't move whole stays, and says why. What uses it stays too.
func TestWhatStays(t *testing.T) {
	const other = "; other: Croft can't move it yet"
	for _, tt := range []struct {
		name   string
		change func(*crowd)
		want   string
	}{
		{"two of one app", func(w *crowd) { w.places = append(w.places, appkey.Place{ID: "loader", Folder: "loader2"}) },
			"finder: It uses Shows, which stays; loader: There are two of it; other: Croft can't move it yet; shows: It uses Loader, which stays"},
		{"a wrong key", func(w *crowd) { w.key = "old" }, "finder: It doesn't answer with its own key; loader: It doesn't answer with its own key; other: Croft can't move it yet; shows: It doesn't answer with its own key"},
		{"no key", func(w *crowd) { w.key = "" }, "finder: It doesn't answer with its own key; loader: It doesn't answer with its own key; other: Croft can't move it yet; shows: It doesn't answer with its own key"},
		{"newer", func(w *crowd) { w.answers["finder/info"] = `{"version":"2.0.2"}` }, "finder: It is newer than the one Croft starts" + other},
		{"no version", func(w *crowd) { w.answers["finder/info"] = `{}` }, "finder: Croft can't tell which version it is" + other},
		{"a variable", func(w *crowd) { w.c["Config"].(map[string]any)["Env"] = []string{"finder_KEY=right"} }, "finder: Some of its settings are variables of the old one" + other},
		{"a library that isn't shared", func(w *crowd) { w.answers["shows/roots"] = `[{"path":"/tv"}]` }, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: /tv is only in the old one"},
		{"a library that doesn't open", func(w *crowd) { w.probe["/srv/media/tv"] = mounts.Dead }, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: /media/tv doesn't open"},
		{"a bin with the settings", func(w *crowd) { w.answers["shows/info"] = `{"version":"2.0","bin":"/config/shows/bin"}` }, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: /config/shows/bin is only in the old one"},
		{"downloads with the settings", func(w *crowd) {
			w.answers["loader/info"], w.answers["shows/clients"] = `{"version":"1.9","complete":"Downloads"}`, `[]`
		}, "loader: Its downloads are with its settings" + other},
		{"another app in there", func(w *crowd) {
			w.answers["shows/clients"] = `[{"id":3,"on":true,"name":"x","host":"localhost","port":OTHER}]`
		}, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: It uses Other, which stays"},
		{"something else in there", func(w *crowd) {
			w.answers["shows/clients"] = `[{"id":3,"on":true,"name":"x","host":"127.0.0.1","port":5}]`
		}, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: It uses something else in the old one"},
		{"one that is switched off", func(w *crowd) {
			w.answers["shows/clients"] = `[{"id":3,"on":false,"name":"x","host":"127.0.0.1","port":5}]`
		}, "other: Croft can't move it yet"},
		{"another container", func(w *crowd) {
			w.answers["shows/clients"] = `[{"id":3,"on":true,"name":"x","host":"far","port":5}]`
			w.extra = []map[string]any{onNetwork("far", "home")}
		}, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: It uses container far, which it can't reach from a new one"},
		{"a name that nobody knows", func(w *crowd) { w.answers["shows/clients"] = `[{"id":3,"on":true,"name":"x","host":"nas","port":5}]` }, "finder: It uses Shows, which stays; other: Croft can't move it yet; shows: Croft can't tell where nas is"},
		{"another machine", func(w *crowd) {
			w.answers["shows/clients"] = `[{"id":3,"on":true,"name":"x","host":"192.0.2.90","port":5}]`
		}, "other: Croft can't move it yet"},
		{"a login in an address", func(w *crowd) {
			w.answers["finder/apps"] = `[{"id":1,"name":"TV","url":"http://me:secret@localhost:SHOWS"}]`
		}, "finder: Croft can't read all of its settings" + other},
		{"a site in there that has no save", func(w *crowd) { w.answers["finder/sites"] = `[{"id":1,"name":"x","url":"http://localhost:LOADER"}]` }, "finder: It uses Loader at an address that Croft can't change" + other},
		{"a site at this machine's address", func(w *crowd) { w.answers["finder/sites"] = `[{"id":1,"name":"x","url":"http://192.0.2.7:LOADER"}]` }, "other: Croft can't move it yet"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newCrowd()
			tt.change(w)
			m, err := engine.FindMoving(t.Context(), w.config(t), 1000)
			if got := staying(m); err != nil || got != tt.want {
				t.Errorf("got  %s\nwant %s, %v", got, tt.want, err)
			}
			if strings.Contains(fmt.Sprintf("%+v", m), "secret") {
				t.Error("the answer has a password in it")
			}
			if none := len(m.Apps) == 0; none != (m.No != "") {
				t.Errorf("%d apps move, and No is %q", len(m.Apps), m.No)
			}
		})
	}
}

func TestNothingMoves(t *testing.T) {
	host := func(w *crowd) map[string]any { return w.c["HostConfig"].(map[string]any) }
	for _, tt := range []struct {
		name   string
		change func(*crowd)
		want   string
	}{
		{"it always starts", func(w *crowd) { host(w)["RestartPolicy"] = map[string]any{"Name": "always"} }, "Docker would start it again by itself."},
		{"it goes away", func(w *crowd) { host(w)["AutoRemove"] = true }, "Docker deletes it when it stops."},
		{"a mount inside", func(w *crowd) { w.inside = []mounts.Entry{{Path: "/media/far", Type: "fuse.x", Device: "0:9"}} }, "A mount is made inside it, and that would be gone."},
		{"a mount that the machine sees too", func(w *crowd) {
			w.inside = []mounts.Entry{{Path: "/media/far", Type: "fuse.x", Device: "0:9"}}
			w.table = []mounts.Entry{{Path: "/srv/media/far", Type: "fuse.x", Device: "0:9"}}
			w.c["Mounts"].([]map[string]any)[1]["Propagation"] = "rshared"
		}, "The mount at /media/far could be made inside it, and then it would be gone."},
		{"no mount table", func(w *crowd) { w.noTable = true }, "Croft can't tell whether a mount is made inside it."},
		{"another user", func(w *crowd) { w.owner.UID = 99 }, "The settings belong to user 99, and Croft runs as user 1000."},
		{"a container on its network", func(w *crowd) {
			next := container("next", "example.org/next", nil, "")
			next["HostConfig"] = map[string]any{"NetworkMode": "container:media"}
			w.extra = []map[string]any{next}
		}, "Container next uses its network."},
		{"a folder that is gone", func(w *crowd) { w.probe["/srv/media"] = mounts.Dead }, "The folder /srv/media doesn't open."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newCrowd()
			tt.change(w)
			if m, err := engine.FindMoving(t.Context(), w.config(t), 1000); err != nil || m.No != tt.want {
				t.Errorf("got %q, %v, want %q", m.No, err, tt.want)
			}
		})
	}
	// A mount from this machine that the container only sees stays there without it.
	w := newCrowd()
	w.inside = []mounts.Entry{{Path: "/media/far", Type: "fuse.x", Device: "0:9"}}
	w.table = []mounts.Entry{{Path: "/srv/media/far", Type: "fuse.x", Device: "0:9"}}
	if m, err := engine.FindMoving(t.Context(), w.config(t), 1000); err != nil || m.No != "" || len(m.Apps) != 3 {
		t.Errorf("got %+v, %v", m, err)
	}
}

// A port that only this machine could open stays like that.
func TestMovingPorts(t *testing.T) {
	for _, tt := range []struct {
		ip   string
		want string
	}{{"127.0.0.1", "127.0.0.1"}, {"", ""}, {"192.0.2.7", "stays"}} {
		w := newCrowd()
		cfg := w.config(t)
		port := w.ports["SHOWS"]
		w.c["NetworkSettings"].(map[string]any)["Ports"].(map[string]any)[port+"/tcp"] = []map[string]any{{"HostIp": tt.ip, "HostPort": "4321"}}
		m, err := engine.FindMoving(t.Context(), cfg, 1000)
		got := "stays"
		for _, a := range m.Apps {
			if a.Pack.ID == "shows" && a.Port.Outside == 4321 && strconv.Itoa(a.Port.Inside) == port {
				got = a.Port.IP
			}
		}
		if err != nil || got != tt.want {
			t.Errorf("at %q: got %q, %v", tt.ip, got, err)
		}
	}
}
