package packs_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A lock is how one app takes its login. It follows the source that the pack
// links, at the commit named there.
type lock struct {
	// list is the call that tells of a login, with its answers before and after.
	list, before, after string
	// sets are the calls that make the login, in order, with what they send.
	sets []string
	// try is what a stranger asks for, and page where the app sends them. It
	// refuses them with 401 if page is empty.
	try, page string
	taken     int
	// makes means that the app makes itself a new key with the login.
	makes bool
}

const (
	twoFields = `{"password":"made-up-password-1","username":"sam"}`
	inHost    = `{"analyticsEnabled":true,"authenticationMethod":"forms","authenticationRequired":"enabled","id":1,"password":"made-up-password-1","passwordConfirmation":"made-up-password-1","username":"sam"}`
	noHost    = `{"id":1,"analyticsEnabled":true,"authenticationMethod":"none","authenticationRequired":"enabled","username":"","password":""}`
	hasHost   = `{"id":1,"analyticsEnabled":true,"authenticationMethod":"forms","authenticationRequired":"enabled","username":"sam","password":"hidden"}`
)

func manager(api string) lock {
	return lock{list: "/api/" + api + "/config/host", before: noHost, after: hasHost, sets: []string{"PUT /api/" + api + "/config/host/1 " + inHost}, try: "/", page: "/login"}
}

func locks() map[string]lock {
	all := map[string]lock{
		"radarr": manager("v3"), "sonarr": manager("v3"), "whisparr": manager("v3"), "prowlarr": manager("v1"), "lidarr": manager("v1"), "chaptarr": manager("v1"),
		"bazarr": {
			list: "/api/system/settings", before: `{"auth":{"type":null,"username":""}}`, after: `{"auth":{"type":"form","username":"sam"}}`,
			sets: []string{"POST /api/system/settings settings-auth-password=made-up-password-1&settings-auth-type=form&settings-auth-username=sam"}, try: "/bazarr.log",
		},
		"sabnzbd": {
			list: "/api", before: `{"config":{"misc":{"username":"","password":""}}}`, after: `{"config":{"misc":{"username":"sam","password":"****"}}}`,
			sets: []string{"POST /api?keyword=username&mode=set_config&output=json&section=misc value=sam", "POST /api?keyword=password&mode=set_config&output=json&section=misc value=made-up-password-1"}, try: "/", page: "/login",
		},
		"qbittorrent": {
			list: "/api/v2/app/preferences", before: `{"web_ui_username":"admin"}`, after: `{"web_ui_username":"sam"}`,
			sets: []string{`POST /api/v2/app/setPreferences json={"web_ui_password":"made-up-password-1","web_ui_username":"sam"}`}, try: "/api/v2/app/webapiVersion",
		},
		"navidrome": {sets: []string{"POST /auth/createAdmin " + twoFields}, try: "/api/user", taken: 403},
		"bindery":   {list: "/api/v1/auth/status", before: `{"setupRequired":true}`, after: `{"setupRequired":false}`, sets: []string{"POST /api/v1/auth/setup " + twoFields}, try: "/api/v1/rootfolder"},
		"cleanuparr": {
			list: "/api/auth/status", before: `{"setupCompleted":false}`, after: `{"setupCompleted":true}`,
			sets: []string{"POST /api/auth/setup/account " + twoFields, "POST /api/auth/setup/complete "}, try: "/api/configuration/sonarr", taken: 409,
		},
		"neutarr": {
			list: "/api/auth/status", before: `{"has_users":false}`, after: `{"has_users":true}`, try: "/api/settings",
			sets: []string{`POST /api/auth/setup {"confirm_password":"made-up-password-1","password":"made-up-password-1","setup_token":"` + neutarrs + `","username":"sam"}`},
		},
		"infinidysk-v2": {list: "/api/v1/auth", before: `{"setup_required":true}`, after: `{"setup_required":false}`, sets: []string{"POST /api/v1/auth/setup " + twoFields}, try: "/api/v1/settings"},
		"watchstate":    {list: "/v1/api/system/auth/has_user", after: `{"oidc_available":false}`, sets: []string{"POST /v1/api/system/auth/signup " + twoFields}, try: "/v1/api/backends"},
	}
	changed := all["chaptarr"]
	changed.makes = true
	all["chaptarr"] = changed
	return all
}

// A lockedApp plays such an app.
type lockedApp struct {
	lock
	mu    sync.Mutex
	key   string
	has   bool
	calls []string
}

func (l *lockedApp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	known := r.Header.Get("X-Test-Key") == l.key
	if r.Method == http.MethodGet {
		switch {
		case !known && r.URL.Path == l.try && !l.has:
		case !known && r.URL.Path == l.try && l.page != "":
			http.Redirect(w, r, l.page, http.StatusSeeOther)
		case !known && r.URL.Path == l.try:
			w.WriteHeader(http.StatusUnauthorized)
		case r.URL.Path == l.list && l.has:
			_, _ = io.WriteString(w, l.after)
		case r.URL.Path == l.list && l.before == "":
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == l.list:
			_, _ = io.WriteString(w, l.before)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		return
	}
	body, _ := io.ReadAll(r.Body)
	text := string(body)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") && strings.HasPrefix(text, "json=") {
		text, _ = url.QueryUnescape(text)
	}
	call := r.Method + " " + r.URL.RequestURI() + " " + text
	l.calls = append(l.calls, call)
	if l.has && l.taken != 0 {
		w.WriteHeader(l.taken)
		return
	}
	if call == l.sets[len(l.sets)-1] {
		l.has = true
		if l.makes {
			l.key = "another-key"
		}
	}
}

// oneLogin plans a stack with every app that takes the login through its own
// settings, and keeps only the steps that are about it.
func oneLogin(t *testing.T, apps []string, compose string) []engine.Step {
	t.Helper()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\nopen_with_login: true\napps: ["+strings.Join(apps, ", ")+", jellyfin]\n"), all) // WatchState needs a media server.
	if err != nil {
		t.Fatal(err)
	}
	if err := stack.Take(firstTyped(), nil); err != nil {
		t.Fatal(err)
	}
	work, err := stack.Work(nil, setup.Now{Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	other := func(container string) bool { return !slices.Contains(apps, strings.TrimPrefix(container, "croft-")) }
	var steps []engine.Step
	for _, step := range work.Steps {
		switch {
		case step.File != nil && step.File.Path == stack.File():
			if err := os.WriteFile(compose, []byte(step.File.Text), 0o600); err != nil {
				t.Fatal(err)
			}
		case step.Do == engine.OpenUp:
			step.Opening.Gates = slices.DeleteFunc(step.Opening.Gates, func(g engine.Gate) bool { return other(g.Container) })
			step.Opening.Path, step.Opening.UID, step.Opening.GID = compose, os.Getuid(), os.Getgid()
			steps = append(steps, step)
		case step.Entry != nil && step.Entry.Login != nil && !other(step.Container):
			steps = append(steps, step)
		}
		if strings.Contains(step.Say()+step.Command(), ownerPassword) {
			t.Errorf("the plan shows the password: %s", step.Command())
		}
	}
	return steps
}

// Every app gets the login in its own way, and Croft makes sure of it as a
// stranger before the network can reach the app.
func TestOneLogin(t *testing.T) {
	t.Parallel()
	apps := map[string]*lockedApp{}
	doors := map[string]string{}
	var ids []string
	for id, how := range locks() {
		apps["croft-"+id] = &lockedApp{lock: how, key: id + "-key"}
		server := httptest.NewServer(apps["croft-"+id])
		t.Cleanup(server.Close)
		doors["croft-"+id] = server.URL
		ids = append(ids, id)
	}
	slices.Sort(ids)
	dir := t.TempDir()
	compose := filepath.Join(dir, "compose.yaml")
	steps := oneLogin(t, ids, compose)

	for _, round := range []string{"a new stack", "a second time"} {
		plan := change.Build(change.Plan{Title: "Build a new stack.", Done: "Your apps are running.", Steps: steps})
		dir := t.TempDir()
		file := filepath.Join(dir, "password.json")
		approvaltest.Save(t, file, "a good one")
		yes, err := approval.Give(file, "a good one", plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		log, err := history.Open(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		out, err := change.Changer{
			Look:   func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
			Docker: func(context.Context, ...string) (string, error) { return "", nil },
			Open: func(_ context.Context, container string) (engine.Door, error) {
				app := apps[container]
				app.mu.Lock()
				defer app.mu.Unlock()
				return engine.Door{URL: doors[container], Header: "X-Test-Key", Value: app.key, Code: neutarrs}, nil
			},
			Tell: func(string) {}, Typed: firstTyped(), Log: log, Settle: 5 * time.Second, Pause: time.Millisecond, Down: time.Hour,
		}.Apply(t.Context(), plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
		_ = log.Close()
		if err != nil || out.Result != history.Worked || len(out.Left) > 0 && round == "a new stack" {
			t.Fatalf("%s: %+v, %v", round, out, err)
		}
		for name, app := range apps {
			want := app.sets
			if round != "a new stack" { // Only a try can tell whether Navidrome has a login.
				if want = nil; app.list == "" {
					want = app.sets
				}
			}
			if !slices.Equal(app.calls, want) {
				t.Errorf("%s, %s: Croft sent\n%s\nwant\n%s", round, name, strings.Join(app.calls, "\n"), strings.Join(want, "\n"))
			}
			app.calls = nil
		}
		now, err := os.ReadFile(compose) //nolint:gosec // The test made it.
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(string(now), engine.OnlyHere) != 1 { // Jellyfin's, which this test leaves out.
			t.Errorf("%s: some apps stay closed:\n%s", round, now)
		}
	}
}

// Every app with a page either gets the login or stays on the server. This list
// keeps a new pack from being neither by accident.
func TestWhichAppsTakeTheLogin(t *testing.T) {
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	takes := locks()
	for _, id := range []string{"jellyfin", "emby", "seerr", "profilarr", "audiobookshelf", "kavita", "komga", "calibre-web", "calibre-web-automated"} { // Croft signs in to these, in readers_ready_test.go and first_login_test.go.
		takes[id] = lock{}
	}
	stays := []string{
		"comet", "decypharr", "gluetun", "infinidysk-v1", "lazylibrarian", "maintainerr", "plex",
		"stremthru", "zurg", "zurg-free",
	}
	for _, p := range all {
		if p.Run == nil || p.Run.Image == "" || p.Run.Ports[pack.Page] == 0 {
			continue
		}
		_, want := takes[p.ID]
		got := slices.ContainsFunc(p.Run.Accounts, func(a pack.Account) bool { return a.Ask == pack.Login && a.Refuses != nil })
		if got != want {
			t.Errorf("%s takes the login: %v", p.ID, got)
		}
		if !got && !slices.Contains(stays, p.ID) {
			t.Errorf("%s stays on the server, and nobody has said why", p.ID)
		}
	}
}

// The apps call each other, and Croft calls them, with a key. A login on the
// page must not be the only way in.
func TestKeysWorkBesideTheLogin(t *testing.T) {
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		for name, c := range p.Connect {
			text, err := json.Marshal(p.Calls[c.Call])
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(text), "{login.") {
				t.Errorf("%s connects to %s with the person's login", p.ID, name)
			}
		}
	}
}
