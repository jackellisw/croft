package packs_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const houseApps = "plex, seerr, radarr, sonarr, prowlarr, bazarr, profilarr, sabnzbd"

// takers are the apps of the household that the one login protects right away.
// Seerr waits for Plex, and Plex asks strangers for its owner by itself.
var takers = []string{"radarr", "sonarr", "prowlarr", "bazarr", "profilarr", "sabnzbd"}

// A household is a whole new stack in a real folder, so that a test can carry out
// every step of its plan. Only Docker is pretend.
type household struct {
	*plexStack
	folder    string
	sharer    *sharer
	subtitler *subtitler
	indexers  m // What Prowlarr is connected to, by name.
	// open are the apps that the home network could reach at the last start.
	open []string
	// starts has those of each start.
	starts [][]string
}

func newHousehold(t *testing.T, n int) *household {
	t.Helper()
	h := &household{plexStack: newPlexStack(t, n), folder: filepath.Join(t.TempDir(), "media"), indexers: m{}}
	if err := os.Mkdir(h.folder, 0o750); err != nil {
		t.Fatal(err)
	}
	h.home = h
	h.apps, h.quality, h.login = houseApps, "best", firstTyped
	h.sharer = sharerIn(t, n, h.freshStack)
	h.subtitler = h.subtitles(t, fmt.Sprintf("127.44.%d.10", n))
	h.world.files["croft-prowlarr"] = "prowlarr-key"
	h.prowlarr(t, fmt.Sprintf("127.44.%d.11", n))
	h.world.files["croft-sabnzbd"] = "sabnzbd-key"
	h.loader(t, fmt.Sprintf("127.44.%d.12", n))
	return h
}

// loader is a pretend SABnzbd.
func (h *household) loader(t *testing.T, ip string) {
	t.Helper()
	misc := m{"username": "", "password": ""}
	h.hosts["sabnzbd"] = misc
	h.join(t, "sabnzbd", ip, func(w http.ResponseWriter, r *http.Request, call string) {
		q := r.URL.Query()
		_ = r.ParseForm()
		switch {
		case r.URL.Path == "/" && (misc["username"] == "" || misc["password"] == ""):
		case r.URL.Path == "/":
			moved(w, "/login")
		case q.Get("apikey") != "sabnzbd-key" && r.PostForm.Get("apikey") != "sabnzbd-key":
			reply(w, 403, nil)
		case q.Get("mode") == "set_config":
			misc[q.Get("keyword")] = r.PostForm.Get("value")
			reply(w, 200, m{"config": m{"misc": misc}})
		case q.Get("section") == "misc":
			reply(w, 200, m{"config": m{"misc": misc}})
		default:
			t.Errorf("SABnzbd doesn't know %s", call)
			reply(w, 404, nil)
		}
	})
}

// join adds an app to the pretend stack.
func (h *household) join(t *testing.T, id, ip string, serve func(w http.ResponseWriter, r *http.Request, call string)) {
	t.Helper()
	h.world.ports[id] = fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		call := r.Method + " " + r.URL.Path
		h.calls = append(h.calls, id+" "+call)
		serve(w, r, call)
	})
	c := box("croft-"+id, "ghcr.io/linuxserver/"+id+":1", "media", ip)
	c["Mounts"] = []m{{"Source": "/nowhere/croft-" + id, "Destination": "/config"}}
	h.world.boxes = append(h.world.boxes, c)
	h.look = h.world.config(t)
}

func (h *household) prowlarr(t *testing.T, ip string) {
	t.Helper()
	host := m{"id": 1, "authenticationMethod": "none", "authenticationRequired": "enabled", "username": "", "password": ""}
	h.hosts["prowlarr"] = host
	h.join(t, "prowlarr", ip, func(w http.ResponseWriter, r *http.Request, call string) {
		var body m
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case r.URL.Path == "/" && host["authenticationMethod"] == "none":
		case r.URL.Path == "/":
			moved(w, "/login")
		case r.Header.Get("X-Api-Key") != "prowlarr-key":
			reply(w, 401, nil)
		case call == "GET /api/v1/config/host":
			reply(w, 200, host)
		case call == "PUT /api/v1/config/host/1":
			for name, value := range body {
				host[name] = value
			}
			reply(w, 202, host)
		case call == "GET /api/v1/applications":
			list := []any{}
			for _, one := range h.indexers {
				list = append(list, one)
			}
			reply(w, 200, list)
		case call == "POST /api/v1/applications":
			h.indexers[fmt.Sprint(body["name"])] = body
			reply(w, 201, body)
		default:
			reply(w, 404, nil)
		}
	})
}

// wants is what the person asks for: one login, for every app that takes one.
func (h *household) wants(t *testing.T, apps string) (setup.Stack, error) {
	t.Helper()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	return setup.New(setup.Wanted{
		Folder: h.folder, User: fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), Timezone: "Europe/London", Apps: strings.Split(apps, ", "), OpenWithLogin: true,
	}, all)
}

func (h *household) compose(t *testing.T) string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(h.folder, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// locked reports whether an app has its login.
func (h *household) locked(id string) bool {
	switch id {
	case "plex":
		return true // Its maker sees to that.
	case "seerr":
		return h.byKey != "" && h.initialized
	case "bazarr":
		return h.subtitler.auth["type"] == "form"
	case "sabnzbd":
		return h.hosts[id]["username"] != "" && h.hosts[id]["password"] != ""
	case "profilarr":
		return h.sharer.owner != ""
	}
	return h.hosts[id]["authenticationMethod"] == "forms"
}

// docker watches each start of the stack. The apps that open restart then.
func (h *household) docker(t *testing.T, args []string) error {
	if h == nil || !slices.Contains(args, "up") {
		return nil
	}
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	var open []string
	text := h.compose(t)
	for id, port := range map[string]string{"plex": "32400:32400", "seerr": "5055:5055", "radarr": "7878:7878", "sonarr": "8989:8989", "prowlarr": "9696:9696", "bazarr": "6767:6767", "profilarr": "6868:6868", "sabnzbd": "8080:8080"} {
		if !strings.Contains(text, `- "`+port+`"`) {
			continue
		}
		open = append(open, id)
		if !h.locked(id) {
			t.Errorf("start %d: the home network can open %s, and it has no login", len(h.starts)+1, id)
		}
		if !slices.Contains(h.open, id) && len(h.starts) > 0 {
			h.restarts(t, id)
		}
	}
	slices.Sort(open)
	h.calls = append(h.calls, "docker up")
	h.open, h.starts = open, append(h.starts, open)
	return nil
}

// restarts fails if an app still does something that Croft asked for.
func (h *household) restarts(t *testing.T, id string) {
	t.Helper()
	if id != "profilarr" && id != "radarr" && id != "sonarr" {
		return
	}
	for _, a := range h.sharer.apps {
		for part, status := range a.status {
			if status != "idle" || !a.synced[part] {
				t.Errorf("%s restarts while Profilarr syncs %s to %s", id, part, a.name)
			}
		}
	}
	if len(h.sharer.sessions) > 0 {
		t.Errorf("%s restarts while Croft is signed in to Profilarr", id)
	}
}

func (h *household) connected(t *testing.T) {
	t.Helper()
	b := h.subtitler
	if b.general["use_sonarr"] != true || b.general["use_radarr"] != true || b.sonarr["apikey"] != "sonarr-key" || b.radarr["apikey"] != "radarr-key" ||
		!slices.Equal(b.languages, []string{"en"}) || b.auth["username"] != ownerName || b.auth["apikey"] != "bazarr-key" {
		t.Errorf("Bazarr has %v, %v, %v, %q and %v", b.general, b.sonarr, b.radarr, b.languages, b.auth)
	}
	if len(h.indexers) != 2 {
		t.Errorf("Prowlarr has %v", h.indexers)
	}
	if h.sharer.owner != ownerName || h.sharer.delays || len(h.sharer.apps) != 2 || !slices.Contains(h.profiles["radarr"], "2160p Remux") {
		t.Errorf("Profilarr belongs to %q, has %d apps, and gave Radarr %v", h.sharer.owner, len(h.sharer.apps), h.profiles["radarr"])
	}
}

func openWith(more ...string) []string {
	list := append(slices.Clone(takers), more...)
	slices.Sort(list)
	return list
}

// The logins come first, then the profiles, then the apps open, and only then does
// Croft connect them. Nothing of that waits for the sign-in to Plex.
func TestOneLoginInAWholeStack(t *testing.T) {
	t.Parallel()
	h := newHousehold(t, 241)
	h.build(t)
	if len(h.starts) != 2 || !slices.Equal(h.starts[0], []string{"plex"}) || !slices.Equal(h.starts[1], openWith("plex")) {
		t.Fatalf("before the sign-in, these are open at each start: %q", h.starts)
	}
	h.connected(t)
	second := slices.Index(h.calls, "docker up") + 1
	second += slices.Index(h.calls[second:], "docker up")
	for at, call := range h.calls {
		logs, connects := strings.Contains(call, "/config/host/1") || strings.HasPrefix(call, "profilarr POST"), call == "prowlarr POST /api/v1/applications"
		if logs && at > second || connects && at < second {
			t.Errorf("%s is on the wrong side of the restart", call)
		}
	}
	if h.byKey != "" || h.initialized {
		t.Error("Seerr didn't wait for the sign-in")
	}

	if out := h.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("got %+v", out)
	}
	h.ready(t)
	h.seerrPicks(t, "2160p Remux")
	h.connected(t)
	if len(h.starts) != 3 || !slices.Equal(h.open, openWith("plex", "seerr")) {
		t.Errorf("after the sign-in, these are open: %q", h.starts)
	}
	parts := slices.Compact(h.stack.OwnerParts(h.plan(t, true).Steps))
	want := []string{"Make the new Plex yours", "Add Films and Shows", "Connect Radarr and Sonarr to Plex", "Set up Seerr with Plex, Radarr and Sonarr", "Tell your TV where Plex is"}
	if !slices.Equal(parts, want) {
		t.Errorf("the page shows %q", parts)
	}

	// The same again finds everything there, and restarts nothing.
	open := h.compose(t)
	if out := h.signIn(t, map[string]string{}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("the second time: %+v", out)
	}
	if h.compose(t) != open {
		t.Error("the second time changed the Compose file")
	}
}

// Without the sign-in, the other apps are ready, and Seerr stays on the server.
func TestOneLoginWithoutTheSignIn(t *testing.T) {
	t.Parallel()
	h := newHousehold(t, 242)
	h.build(t)
	starts := len(h.starts)
	out := h.signIn(t, map[string]string{engine.OwnerCode: "claim-too_old_1234"})
	if out.Result != history.Unfinished || len(out.Left) != 1 || out.Rest[0].Claim == nil {
		t.Fatalf("got %+v", out)
	}
	if !slices.ContainsFunc(out.Rest, func(step engine.Step) bool { return step.Do == engine.OpenUp }) || len(h.starts) != starts || !slices.Equal(h.open, openWith("plex")) {
		t.Errorf("Croft opened something: %q, and still has to do %+v", h.starts, out.Rest)
	}
	h.connected(t)
	if out := h.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("the second time: %+v", out)
	}
	h.ready(t)
	if !slices.Equal(h.open, openWith("plex", "seerr")) {
		t.Errorf("these are open: %q", h.open)
	}
}

// Seerr stays closed if it didn't become the person's, although Plex did.
func TestSeerrWithoutALoginStaysClosed(t *testing.T) {
	t.Parallel()
	h := newHousehold(t, 243)
	h.build(t)
	h.mu.Lock()
	h.answer["POST /api/v1/auth/plex"] = 403
	h.mu.Unlock()
	out := h.signIn(t, map[string]string{engine.OwnerCode: goodCode})
	if len(out.Left) == 0 || !slices.Equal(h.open, openWith("plex")) {
		t.Fatalf("got %+v, with %q open", out, h.open)
	}
	if h.prefs["customConnections"] != atHome {
		t.Error("the TV doesn't know where Plex is, although that has nothing to do with Seerr")
	}
}

// Croft was cut off right before it opened the apps, and doesn't have the password
// any more. It can still tell that each of them has a login.
func TestOneLoginAfterACut(t *testing.T) {
	t.Parallel()
	h := newHousehold(t, 244)
	h.build(t)
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	closed := h.compose(t)
	for _, step := range h.whole.Steps {
		if step.Opening != nil {
			closed = engine.Shut(closed, step.Opening.Ports())
		}
	}
	if err := os.WriteFile(filepath.Join(h.folder, "compose.yaml"), []byte(closed), 0o600); err != nil {
		t.Fatal(err)
	}
	h.open, h.starts = nil, nil
	stack, err := setup.Written([]byte(closed), all)
	if err != nil {
		t.Fatal(err)
	}
	old := stack
	now := setup.Now{
		Containers: map[string]bool{}, Unfinished: true, Used: func(string) bool { return true },
		Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true },
	}
	for _, name := range stack.Containers() {
		now.Containers[name] = true
	}
	stack.At([]string{"192.168.1.20"})
	work, err := stack.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	plan := change.Build(change.Plan{Title: work.Title, Done: work.Done, Steps: work.Steps})
	file := filepath.Join(h.dir, "password.json")
	yes, err := approval.Give(file, "a good one", plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.stack = stack
	out := h.carry(t, plan, yes, map[string]string{})
	if out.Result != history.Unfinished || out.Broke || len(out.Left) != 0 || !slices.Equal(h.open, openWith("plex")) {
		t.Errorf("got %+v, with %q open", out, h.open)
	}
}

// The TV can only use the address of a Plex that the home network can open.
func TestTheTVsAddressNeedsAnOpenPlex(t *testing.T) {
	t.Parallel()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		open *[]string
		want bool
	}{"as usual": {nil, true}, "with nothing open": {&[]string{}, false}, "with only Radarr open": {&[]string{"radarr"}, false}} {
		for _, login := range []bool{true, false} {
			w := setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: strings.Split(houseApps, ", "), Open: tt.open, OpenWithLogin: login}
			stack, err := setup.New(w, all)
			if err != nil {
				t.Fatal(err)
			}
			stack.At([]string{"192.168.1.20"})
			work, err := stack.Work(nil, setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }})
			if err != nil {
				t.Fatal(err)
			}
			tells, opens := false, false
			for _, step := range work.Steps {
				tells = tells || step.Entry != nil && step.Entry.Query["customConnections"] == atHome
				opens = opens || step.File != nil && strings.Contains(step.File.Text, `- "32400:32400"`)
			}
			if tells != tt.want || opens != tt.want {
				t.Errorf("%s, and one login %t: Croft tells the TV an address: %t, and Plex is open: %t", name, login, tells, opens)
			}
		}
	}
}

// Profilarr has its login from the setup, because of the quality. Croft can't
// change that later, and opens it all the same. Seerr goes by Plex.
func TestOpenAppsThatHaveTheirLogin(t *testing.T) {
	t.Parallel()
	old := built(t, houseApps, "best", firstTyped())
	stack, err := old.OpenAll(allPacks(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(map[string]string{"login.name": "alex", "login.password": "another-made-up-one"}, nil); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return true }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }}
	for _, name := range old.Containers() {
		now.Containers[name] = true
	}
	work, err := stack.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	var logins, opens []string
	for _, step := range work.Steps {
		if step.Entry != nil && step.Entry.Login != nil {
			logins = append(logins, step.Entry.App)
		}
		if step.Opening != nil {
			for _, g := range step.Opening.Gates {
				opens = append(opens, g.App)
			}
		}
	}
	if slices.Contains(logins, "Profilarr") || !slices.Contains(opens, "Profilarr") || !slices.Contains(logins, "Radarr") || !strings.Contains(work.Say, "Seerr and Profilarr keep the logins that they have.") {
		t.Errorf("Croft sets a login in %q and opens %q, and says %q", logins, opens, work.Say)
	}
}

// Someone opens the apps before they signed in to Plex. That plan still waits for the
// sign-in, or nobody could finish the setup.
func TestOpenAppsBeforeTheSignIn(t *testing.T) {
	t.Parallel()
	old := built(t, houseApps, "", firstTyped())
	stack, err := old.OpenAll(allPacks(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(firstTyped(), nil); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Containers: map[string]bool{}, Unfinished: true, Used: func(string) bool { return true }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }}
	for _, name := range old.Containers() {
		now.Containers[name] = true
	}
	work, err := stack.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	claim := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Claim != nil })
	var early, late []string
	for i, step := range work.Steps {
		if step.Opening == nil {
			continue
		}
		for _, g := range step.Opening.Gates {
			if i < claim {
				early = append(early, g.App)
			} else {
				late = append(late, g.App)
			}
		}
	}
	if claim < 0 || len(early) != len(takers) || !slices.Equal(late, []string{"Seerr"}) {
		t.Errorf("the sign-in is step %d. Before it, %q open, and after it %q", claim+1, early, late)
	}
}
