package packs_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const (
	aSession    = "made-up-session-"
	sharersKey  = "made-up-key-in-profilarr-"
	qualityApps = firstApps + ", profilarr"
)

var threeProfiles = []string{"2160p Remux", "2160p Balanced", "1080p Balanced"}

// A shared is what the pretend Profilarr knows about a film or series manager.
type shared struct {
	id                       int
	name, kind, url, trigger string
	profiles                 []string
	names                    []string
	// status is how the last sync of each kind went, and synced whether one worked.
	status map[string]string
	synced map[string]bool
}

// A sharer is a new stack with a pretend Profilarr 2.3.1. It follows the sources
// that the pack links, and what somebody saw by hand in a real one.
type sharer struct {
	*freshStack
	owner, password string
	sessions        []string
	made            []m // The keys.
	settings        map[string]string
	delays          bool
	databases       []m
	apps            []*shared
	// fails counts how often a sync to an app still goes wrong, and looksFine
	// makes Profilarr say that it worked.
	fails     map[string]int
	looksFine bool
	// says replaces the answer to a call such as "POST /arr/new".
	says map[string]int
	// late is a call that opens a session and answers when Croft's time is up.
	late string
}

func newSharer(t *testing.T, n int) *sharer {
	t.Helper()
	return sharerIn(t, n, newFresh(t, n))
}

// sharerIn adds Profilarr to a new stack.
func sharerIn(t *testing.T, n int, stack *freshStack) *sharer {
	t.Helper()
	s := &sharer{
		freshStack: stack, delays: true, fails: map[string]int{}, says: map[string]int{},
		settings: map[string]string{
			"log_retention_days": "30", "log_min_level": "INFO", "log_enabled": "on", "log_file_logging": "on", "backup_schedule": "0 0 * * *",
			"backup_retention_days": "14", "backup_enabled": "on", "date_format": "dmy", "landing_page": "", "sync_prompt_enabled": "on",
		},
		databases: []m{{"id": 7, "name": "Mine", "enabled": true, "counts": m{"qualityProfiles": 3}}, {"id": 3, "name": "Dictionarry", "enabled": true, "counts": m{"qualityProfiles": 9}}},
	}
	ip := fmt.Sprintf("127.44.%d.9", n)
	s.world.ports["profilarr"] = fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.profilarr(t, w, r)
	})
	c := box("croft-profilarr", "ghcr.io/dictionarry-hub/profilarr:2.3.1", "media", ip)
	c["Mounts"] = []m{{"Source": "/nowhere/croft-profilarr", "Destination": "/config"}}
	s.world.boxes = append(s.world.boxes, c)
	s.look = s.world.config(t)
	return s
}

// flat writes a value the way that devalue does. Each value refers to its parts by number.
func flat(value any) []any {
	list := []any{}
	var add func(any) int
	add = func(value any) int {
		at := len(list)
		list = append(list, nil)
		switch v := value.(type) {
		case m:
			object := m{}
			for name, inner := range v {
				object[name] = add(inner)
			}
			list[at] = object
		default:
			list[at] = v
		}
		return at
	}
	add(value)
	return list
}

func answerForm(w http.ResponseWriter, status int, data any) {
	text, _ := json.Marshal(flat(data))
	kind := "success"
	if status >= 400 {
		kind = "failure"
	}
	reply(w, 200, m{"type": kind, "status": status, "data": string(text)})
}

func (s *sharer) signIn(w http.ResponseWriter, call string) {
	s.sessions = append(s.sessions, aSession+strconv.Itoa(len(s.calls)))
	if s.late == call {
		s.late = ""
		time.Sleep(1200 * time.Millisecond)
	}
	http.SetCookie(w, &http.Cookie{Name: "session", Value: s.sessions[len(s.sessions)-1], HttpOnly: true, Path: "/"}) //nolint:gosec // A pretend app without HTTPS, like the real one.
	reply(w, 200, m{"type": "redirect", "status": 303, "location": "/"})
}

func moved(w http.ResponseWriter, to string) {
	w.Header().Set("Location", to)
	w.WriteHeader(http.StatusSeeOther)
}

func (s *sharer) profilarr(t *testing.T, w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	action := ""
	for name := range r.URL.Query() {
		action = name
	}
	call = strings.TrimSuffix(call+"?"+action, "?")
	s.calls = append(s.calls, "profilarr "+call)
	if strings.Contains(r.URL.RawQuery, "made-up") {
		t.Errorf("%s has a secret in its address", call)
	}
	_ = r.ParseForm()
	form := r.PostForm
	page := strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded")
	if page && r.Header.Get("Origin") != "http://"+r.Host {
		reply(w, 403, m{"message": "Cross-site POST form submissions are forbidden"})
		return
	}
	if r.Method == http.MethodPost && r.URL.Path != "/auth/logout" && (!page || r.Header.Get("X-Sveltekit-Action") != "true" || r.Header.Get("Accept") != "application/json") {
		t.Errorf("%s isn't what a page sends: %v", call, r.Header)
	}
	session := ""
	if c, err := r.Cookie("session"); err == nil {
		session = c.Value
	}
	in := slices.Contains(s.sessions, session)
	api := strings.HasPrefix(r.URL.Path, "/api/")
	if key := r.Header.Get("X-Api-Key"); api && slices.ContainsFunc(s.made, func(k m) bool { return k["key"] == key }) {
		in = true
	}
	if status := s.says[call]; status >= 500 || status == 1 {
		if status == 1 { // It makes no sense.
			status = 200
		}
		reply(w, status, m{"message": "no, " + s.password + session + form.Get("api_key")})
		return
	} else if status != 0 {
		answerForm(w, status, m{"error": "no, " + form.Get("password") + s.password + session + form.Get("api_key")}) // The worst that an app can quote.
		return
	}
	open := r.URL.Path == "/auth/setup" || r.URL.Path == "/auth/login"
	switch {
	case s.owner == "" && r.URL.Path != "/auth/setup":
		moved(w, "/auth/setup")
	case s.owner != "" && r.URL.Path == "/auth/setup":
		moved(w, "/")
	case !in && api:
		reply(w, 401, m{"error": "Unauthorized"})
	case !in && !open:
		moved(w, "/auth/login")
	case call == "POST /auth/setup":
		if len(form.Get("username")) < 3 || len(form.Get("password")) < 8 || form.Get("password") != form.Get("confirmPassword") {
			answerForm(w, 400, m{"error": "Passwords do not match", "username": form.Get("username")})
			return
		}
		s.owner, s.password = form.Get("username"), form.Get("password")
		s.signIn(w, call)
	case call == "POST /auth/login":
		if form.Get("username") != s.owner || form.Get("password") != s.password {
			answerForm(w, 400, m{"error": "Invalid username or password"})
			return
		}
		s.signIn(w, call)
	case call == "POST /auth/logout":
		s.sessions = slices.DeleteFunc(s.sessions, func(one string) bool { return one == session })
		moved(w, "/auth/login")
	case call == "GET /api/v1/status":
		reply(w, 200, s.status())
	case call == "GET /api/v1/arr":
		list := []m{}
		for _, a := range s.apps {
			list = append(list, m{"id": a.id, "name": a.name, "type": a.kind, "url": a.url, "enabled": true})
		}
		reply(w, 200, list)
	case call == "GET /settings/general/__data.json":
		on := func(name string) bool { return s.settings[name] == "on" }
		reply(w, 200, m{"type": "data", "nodes": []any{
			m{"type": "data", "data": flat(m{"version": "2.3.1"}), "uses": m{}},
			m{"type": "data", "data": flat(m{
				"logSettings":     m{"retention_days": 30, "min_level": "INFO", "enabled": on("log_enabled"), "file_logging": on("log_file_logging"), "console_logging": on("log_console_logging")},
				"backupSettings":  m{"schedule": s.settings["backup_schedule"], "retention_days": 14, "enabled": on("backup_enabled"), "include_database": true},
				"tmdbSettings":    m{"hasApiKey": true},
				"generalSettings": m{"date_format": s.settings["date_format"], "landing_page": nil, "apply_default_delay_profiles": s.delays, "fail_on_referenced_delete": on("fail_on_referenced_delete"), "sync_prompt_enabled": on("sync_prompt_enabled")},
			}), "uses": m{}},
		}})
	case call == "POST /settings/general?/save":
		s.delays = form.Get("arr_apply_default_delay_profiles") == "on"
		s.settings = map[string]string{}
		for name := range form {
			s.settings[name] = form.Get(name)
		}
		answerForm(w, 200, m{"success": true})
	case call == "POST /settings/security/api-keys/new?/create":
		if form.Get("permissions") != `{"arr":"read","system":"read"}` || form.Get("expiry") != "never" || slices.ContainsFunc(s.made, func(k m) bool { return k["name"] == form.Get("name") }) {
			answerForm(w, 409, m{"error": "An API key with this name already exists"})
			return
		}
		key := m{"name": form.Get("name"), "key": sharersKey + strconv.Itoa(len(s.made))}
		s.made = append(s.made, key)
		answerForm(w, 200, m{"created": key})
	case call == "POST /arr/new":
		s.add(w, form)
	default:
		s.sync(t, w, r, action, form)
	}
}

// add takes a film or series manager in. This is the trap: with the default on, it
// gets a delay of 10 hours at once.
func (s *sharer) add(w http.ResponseWriter, form url.Values) {
	kind := form.Get("type")
	if s.has("croft-"+kind) && form.Get("api_key") != kind+"-key" || form.Get("name") == "" || form.Get("tags") != "[]" {
		answerForm(w, 400, m{"error": "Name, type, URL, and API key are required"})
		return
	}
	if slices.ContainsFunc(s.apps, func(a *shared) bool { return a.name == form.Get("name") }) {
		answerForm(w, 400, m{"error": "An instance with this name already exists"})
		return
	}
	s.apps = append(s.apps, &shared{id: len(s.apps) + 4, name: form.Get("name"), kind: kind, url: form.Get("url"), status: map[string]string{}, synced: map[string]bool{}})
	if s.delays {
		s.delay[kind] = 600
	}
	reply(w, 200, m{"type": "redirect", "status": 303, "location": "/arr"})
}

// status says how far each sync is. A sync goes on each time that somebody asks.
func (s *sharer) status() m {
	arrs := []m{}
	for _, a := range s.apps {
		is := func(part string) m {
			switch a.status[part] {
			case "pending":
				defer func() { a.status[part] = "in_progress" }()
			case "in_progress":
				defer s.finish(a, part)
			}
			last := any(nil)
			if a.synced[part] {
				last = "2026-12-23T10:00:00Z"
			}
			status := a.status[part]
			if status == "" {
				status = "idle"
			}
			return m{"status": status, "lastSyncedAt": last}
		}
		profiles, names := is("profiles"), is("names")
		profiles["count"], names["configured"] = len(a.profiles), len(a.names) > 0
		arrs = append(arrs, m{"id": a.id, "name": a.name, "type": a.kind, "enabled": true, "sync": m{"qualityProfiles": profiles, "mediaManagement": names, "delayProfiles": m{"status": "idle", "lastSyncedAt": nil}}})
	}
	return m{"databases": s.databases, "arrs": arrs}
}

func (s *sharer) finish(a *shared, part string) {
	a.status[part] = "idle"
	if s.fails[a.kind+" "+part] > 0 {
		s.fails[a.kind+" "+part]--
		if a.status[part] = "failed"; s.looksFine {
			a.status[part], a.synced[part] = "idle", true
		}
		return
	}
	a.synced[part] = true
	if part != "profiles" {
		return
	}
	for _, name := range a.profiles {
		if !slices.Contains(s.profiles[a.kind], name) {
			s.profiles[a.kind] = append(s.profiles[a.kind], name)
		}
	}
}

func (s *sharer) sync(t *testing.T, w http.ResponseWriter, r *http.Request, action string, form url.Values) {
	i := slices.IndexFunc(s.apps, func(a *shared) bool { return r.URL.Path == fmt.Sprintf("/arr/%d/sync", a.id) })
	if i < 0 {
		t.Errorf("Profilarr has no %s", r.URL)
		reply(w, 404, nil)
		return
	}
	a := s.apps[i]
	start := func(part string, chosen bool) {
		switch {
		case !chosen:
			answerForm(w, 400, m{"error": "Nothing configured"})
		case a.status[part] == "pending" || a.status[part] == "in_progress":
			answerForm(w, 409, m{"error": "Sync already in progress"})
		default:
			a.status[part] = "pending"
			answerForm(w, 200, m{"success": true})
		}
	}
	switch action {
	case "/saveQualityProfiles":
		var chosen []struct {
			DatabaseID  int    `json:"databaseId"`
			ProfileName string `json:"profileName"`
		}
		if err := json.Unmarshal([]byte(form.Get("selections")), &chosen); err != nil {
			t.Errorf("Profilarr can't read %q: %v", form.Get("selections"), err)
		}
		a.profiles, a.trigger = nil, form.Get("trigger")
		for _, c := range chosen {
			if c.DatabaseID != 3 {
				t.Errorf("%s comes from database %d", c.ProfileName, c.DatabaseID)
			}
			a.profiles = append(a.profiles, c.ProfileName)
		}
		answerForm(w, 200, m{"success": true})
	case "/saveMediaManagement":
		a.names = []string{form.Get("namingDatabaseId") + form.Get("namingConfigName"), form.Get("qualityDefinitionsDatabaseId") + form.Get("qualityDefinitionsConfigName"), form.Get("mediaSettingsDatabaseId") + form.Get("mediaSettingsConfigName")}
		answerForm(w, 200, m{"success": true})
	case "/syncQualityProfiles":
		start("profiles", len(a.profiles) > 0)
	case "/syncMediaManagement":
		start("names", len(a.names) > 0)
	default:
		t.Errorf("Croft did %s in Profilarr", action)
		reply(w, 404, nil)
	}
}

// share builds a new stack with Profilarr and this quality.
func (s *sharer) share(t *testing.T, quality string, typed map[string]string) (setup.Work, []string) {
	t.Helper()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	stack, err := setup.New(setup.Wanted{Folder: "/srv/media", User: "1000:1000", Timezone: "Europe/London", Apps: strings.Split(qualityApps, ", "), Quality: quality}, all)
	if err != nil {
		t.Fatal(err)
	}
	return s.plan(t, stack, typed, nil)
}

func (s *sharer) plan(t *testing.T, stack setup.Stack, typed map[string]string, old *setup.Stack) (setup.Work, []string) {
	t.Helper()
	if err := stack.Take(typed, nil); err != nil {
		t.Fatal(err)
	}
	there := map[string]bool{}
	if old != nil {
		for _, name := range old.Containers() {
			there[name] = true
		}
	}
	work, err := stack.Work(old, setup.Now{
		Containers: there, Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return false },
	})
	if err != nil {
		t.Fatal(err)
	}
	return work, work.Finish
}

// still fails if one of Profilarr's secrets got into what Croft says, or if a
// session is still open.
func (s *sharer) still(t *testing.T, work setup.Work, out any) {
	t.Helper()
	said := fmt.Sprintf("%+v %+v %+v", work, out, s.points) + strings.Join(s.told, "\n")
	for _, secret := range []string{aSession, sharersKey, ownerPassword} {
		if strings.Contains(said, secret) {
			t.Errorf("Croft wrote down %s", secret)
		}
	}
	if len(s.sessions) > 0 {
		t.Errorf("%d sessions are still open", len(s.sessions))
	}
}

func TestQuality(t *testing.T) {
	for i, tt := range []struct{ quality, profile, says string }{
		{"", "2160p Remux", "New downloads aim for 4K best. About 75 GB a film."},
		{"best", "2160p Remux", "New downloads aim for 4K best."},
		{"lighter", "2160p Balanced", "New downloads aim for 4K lighter. About 40 GB a film."},
		{"small", "1080p Balanced", "New downloads aim for 1080p. About 11 GB a film."},
	} {
		t.Run("choice "+tt.quality, func(t *testing.T) {
			t.Parallel()
			s := newSharer(t, 60+i)
			s.fails["sonarr profiles"] = 1 // Sonarr can say 409 the first time.
			typed := firstTyped()
			work, left := s.share(t, tt.quality, typed)
			if !strings.Contains(work.Say, tt.says) || strings.Contains(strings.Join(left, "\n"), "Profilarr") {
				t.Errorf("Croft says %q, and leaves %q", work.Say, left)
			}
			out := s.carry(t, work, typed)
			if out.Result != history.Worked || len(out.Left) > 0 {
				t.Fatalf("got %+v", out)
			}
			s.still(t, work, out)
			if s.owner != ownerName || s.password != ownerPassword || len(s.made) != 1 || s.world.keys["croft-profilarr"] != s.made[0]["key"] {
				t.Errorf("Profilarr belongs to %q, and has the keys %v", s.owner, s.made)
			}
			// Only the delay changes.
			if s.delays || s.settings["log_console_logging"] != "" || s.settings["log_enabled"] != "on" || s.settings["date_format"] != "dmy" || s.settings["backup_retention_days"] != "14" || s.settings["log_retention_days"] != "30" || s.settings["sync_prompt_enabled"] != "on" {
				t.Errorf("Profilarr has the settings %v", s.settings)
			}
			if len(s.apps) != 2 {
				t.Fatalf("Profilarr has %d apps", len(s.apps))
			}
			for _, a := range s.apps {
				name := map[string]string{"radarr": "Radarr", "sonarr": "Sonarr"}[a.kind]
				if a.name != name || a.url != map[string]string{"radarr": "http://radarr:7878", "sonarr": "http://sonarr:8989"}[a.kind] || !slices.Equal(a.profiles, threeProfiles) || a.trigger != "on_pull" ||
					!slices.Equal(a.names, []string{"3" + name, "3" + name, "3" + name}) || !a.synced["names"] {
					t.Errorf("Profilarr has %+v", a)
				}
				if s.delay[a.kind] != 0 {
					t.Errorf("%s waits %d minutes", name, s.delay[a.kind])
				}
				if len(s.managers[a.kind]) != 1 || s.managers[a.kind][0]["activeProfileName"] != tt.profile {
					t.Errorf("Seerr uses %v", s.managers[a.kind])
				}
			}

			// Once more, with what is there. Nothing changes any more.
			typed = firstTyped()
			if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 {
				t.Fatalf("got %+v", out)
			}
			s.still(t, work, out)
			for _, call := range s.calls {
				if strings.HasPrefix(call, "profilarr POST") && !strings.HasPrefix(call, "profilarr POST /auth/log") {
					t.Errorf("Croft did %s again", call)
				}
			}
		})
	}
}

// Without the login, nothing changes in the two, and Croft claims no quality.
func TestQualityWithoutALogin(t *testing.T) {
	t.Parallel()
	s := newSharer(t, 70)
	work, left := s.share(t, "best", nil)
	if !strings.Contains(strings.Join(left, "\n"), "Open Profilarr at http://localhost:6868 to make your account and connect Radarr and Sonarr. Until then, those two keep their own quality profiles.") {
		t.Errorf("Croft leaves %q", left)
	}
	if strings.Contains(work.Say, "4K") || slices.ContainsFunc(work.Steps, func(step engine.Step) bool { return step.Do == engine.ShareQuality }) {
		t.Errorf("Croft claims a quality: %s", work.Say)
	}
	if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(out.Left) > 0 || s.owner != "" {
		t.Errorf("got %+v, and Profilarr belongs to %q", out, s.owner)
	}
}

// Whatever goes wrong, the rest of the stack is there, and Croft says what is left.
func TestQualityGoesWrong(t *testing.T) {
	const account = "Open Profilarr at http://localhost:6868 to make your account"
	says := func(call string, status int) func(*sharer) {
		return func(s *sharer) { s.says[call] = status }
	}
	n := 150 // Each has addresses of its own.
	for name, tt := range map[string]struct {
		spoil func(s *sharer)
		left  []string // For Radarr, which comes after Sonarr.
		todo  bool
		// profile is what Seerr then uses for Radarr.
		profile string
	}{
		"somebody was faster":         {func(s *sharer) { s.owner, s.password = "alex", "somebody-else" }, []string{"Profilarr has another login already, so Croft left it as it is."}, true, "HD-1080p"},
		"it refuses the login":        {says("POST /auth/setup", 400), []string{`Profilarr didn't accept your login, and answered with HTTP status 400 and "no, (hidden)`}, true, "HD-1080p"},
		"it is too slow":              {says("GET /api/v1/status", 503), []string{"Croft couldn't add your login to Profilarr: Profilarr answered with HTTP status 503."}, true, "HD-1080p"},
		"the login makes no sense":    {says("POST /auth/setup", 1), []string{"Croft couldn't add your login to Profilarr: croft doesn't understand the answer."}, true, "HD-1080p"},
		"it gives no key":             {says("POST /settings/security/api-keys/new?/create", 500), []string{"Croft couldn't add your login to Profilarr: Profilarr made no key for Croft, and answered with HTTP status 500"}, true, "HD-1080p"},
		"it doesn't show the key":     {says("POST /settings/security/api-keys/new?/create", 200), []string{"Profilarr made a key for Croft, but didn't show it."}, true, "HD-1080p"},
		"it has too many logins":      {says("POST /auth/login", 429), []string{"Croft couldn't connect Profilarr to Radarr: Profilarr answered with HTTP status 429"}, false, "HD-1080p"},
		"it has no profiles":          {func(s *sharer) { s.databases = s.databases[:1] }, []string{"Croft couldn't connect Profilarr to Radarr: Profilarr has no quality profiles yet."}, false, "HD-1080p"},
		"it doesn't show its default": {says("GET /settings/general/__data.json", 500), []string{"Croft couldn't connect Profilarr to Radarr: Profilarr answered with HTTP status 500"}, false, "HD-1080p"},
		"its default makes no sense":  {says("GET /settings/general/__data.json", 1), []string{"Croft couldn't connect Profilarr to Radarr: croft doesn't understand the answer."}, false, "HD-1080p"},
		"it doesn't save its default": {says("POST /settings/general?/save", 400), []string{"Croft couldn't connect Profilarr to Radarr: Profilarr answered with HTTP status 400"}, false, "HD-1080p"},
		"the default stays on":        {says("POST /settings/general?/save", 200), []string{"Croft couldn't connect Profilarr to Radarr: Profilarr didn't keep a setting."}, false, "HD-1080p"},
		"it doesn't take Radarr":      {says("POST /arr/new", 400), []string{`Croft couldn't connect Profilarr to Radarr: it answered with HTTP status 400 and "no, (hidden)(hidden)(hidden)". You can still connect Radarr in Profilarr yourself.`}, false, "HD-1080p"},
		"it loses Radarr":             {says("POST /arr/new", 200), []string{"Croft couldn't connect Profilarr to Radarr: Profilarr doesn't have it."}, false, "HD-1080p"},
		"it doesn't take the choice":  {says("POST /arr/5/sync?/saveQualityProfiles", 500), []string{"Radarr didn't get the quality profiles from Profilarr: Profilarr answered with HTTP status 500"}, false, "HD-1080p"},
		"it is always busy":           {says("POST /arr/5/sync?/syncQualityProfiles", 409), []string{"Radarr didn't get the quality profiles from Profilarr: it isn't finished yet."}, false, "HD-1080p"},
		"each sync fails":             {func(s *sharer) { s.fails["radarr profiles"] = 99 }, []string{"Radarr didn't get the quality profiles from Profilarr: Profilarr tried 3 times, and it didn't work. You can still sync that in Profilarr yourself."}, false, "HD-1080p"},
		"each sync only looks fine":   {func(s *sharer) { s.fails["radarr profiles"], s.looksFine = 99, true }, []string{"Radarr didn't get the quality profiles from Profilarr: Profilarr tried 3 times"}, false, "HD-1080p"},
		"one sync only looks fine":    {func(s *sharer) { s.fails["radarr profiles"], s.looksFine = 1, true }, nil, false, "2160p Remux"},
		"the names don't arrive":      {func(s *sharer) { s.fails["radarr names"] = 99 }, []string{"Radarr didn't get the names and sizes from Profilarr: Profilarr tried 3 times"}, false, "2160p Remux"},
		"Radarr waits anyway":         {func(s *sharer) { s.delay["radarr"] = 600 }, []string{"Radarr waits 600 minutes before it downloads something new. You can change that in its delay profiles."}, false, "2160p Remux"},
	} {
		n++
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSharer(t, n)
			tt.spoil(s)
			typed := firstTyped()
			work, _ := s.share(t, "", typed)
			out := s.carry(t, work, typed)
			left := strings.Join(out.Left, "\n")
			if out.Result != history.Worked || len(tt.left) == 0 && left != "" {
				t.Errorf("got %s, %q, and left is\n%s", out.Result, out.Say, left)
			}
			for _, want := range tt.left {
				if !strings.Contains(left, want) {
					t.Errorf("left is\n%s\nwant %s", left, want)
				}
			}
			todo := slices.ContainsFunc(s.points, func(p change.Point) bool { return p.Missed && strings.HasPrefix(p.Say, account) })
			if todo != tt.todo {
				t.Errorf("the person has to make an account: %t", todo)
			}
			if len(s.managers["radarr"]) != 1 || s.managers["radarr"][0]["activeProfileName"] != tt.profile {
				t.Errorf("Seerr uses %v", s.managers["radarr"])
			}
			if name != "somebody was faster" && len(s.made) > 1 {
				t.Errorf("Profilarr has %d keys", len(s.made))
			}
			s.says = map[string]int{}
			s.still(t, work, out)
		})
	}
}

// Croft can be cut off anywhere, and goes on with the same login later.
func TestQualityHalfway(t *testing.T) {
	for i, call := range []string{
		"POST /settings/security/api-keys/new?/create", "POST /settings/general?/save", "POST /arr/new", "POST /arr/4/sync?/saveQualityProfiles",
		"POST /arr/4/sync?/syncQualityProfiles", "POST /arr/4/sync?/saveMediaManagement", "POST /arr/5/sync?/syncMediaManagement",
	} {
		t.Run(call, func(t *testing.T) {
			t.Parallel()
			s := newSharer(t, 80+i)
			s.says[call] = 500
			typed := firstTyped()
			work, _ := s.share(t, "", typed)
			if out := s.carry(t, work, typed); len(out.Left) == 0 {
				t.Errorf("nothing is left: %+v", out)
			}
			clear(s.says)
			typed = firstTyped()
			out := s.carry(t, work, typed)
			if out.Result != history.Worked || len(out.Left) > 0 {
				t.Errorf("got %+v", out)
			}
			s.still(t, work, out)
			if len(s.apps) != 2 || len(s.made) != 1 || s.delays || s.delay["radarr"]+s.delay["sonarr"] != 0 {
				t.Fatalf("%d apps, %d keys", len(s.apps), len(s.made))
			}
			for _, a := range s.apps {
				if !slices.Equal(a.profiles, threeProfiles) || !a.synced["profiles"] || !a.synced["names"] || !slices.Contains(s.profiles[a.kind], "2160p Remux") {
					t.Errorf("Profilarr has %+v", a)
				}
			}
		})
	}
}

// Croft signs out even if the answer to its sign-in comes too late.
func TestQualityLate(t *testing.T) {
	for i, call := range []string{"POST /auth/setup", "POST /auth/login"} {
		t.Run(call, func(t *testing.T) {
			t.Parallel()
			s := newSharer(t, 95+i)
			s.late = call
			typed := firstTyped()
			work, _ := s.share(t, "", typed)
			out := s.carry(t, work, typed)
			if s.late != "" || len(out.Left) == 0 {
				t.Errorf("the answer wasn't late: %+v", out)
			}
			s.still(t, work, out)
		})
	}
}

// What a person chose in Profilarr stays as it is.
func TestQualityOfAPerson(t *testing.T) {
	t.Parallel()
	s := newSharer(t, 90)
	s.owner, s.password = ownerName, ownerPassword
	s.apps = []*shared{
		{id: 4, name: "My films", kind: "radarr", url: "http://radarr:7878", trigger: "none", profiles: []string{"1080p Balanced", "2160p Remux"}, names: []string{"mine"}, status: map[string]string{}, synced: map[string]bool{"profiles": true, "names": true}},
		{id: 5, name: "My shows", kind: "sonarr", url: "http://sonarr:8989", trigger: "none", names: []string{"mine"}, status: map[string]string{}, synced: map[string]bool{"profiles": true, "names": true}},
	}
	s.profiles["radarr"] = append(s.profiles["radarr"], "1080p Balanced", "2160p Remux")
	typed := firstTyped()
	work, _ := s.share(t, "", typed)
	out := s.carry(t, work, typed)
	if left := strings.Join(out.Left, "\n"); out.Result != history.Worked || left != "Sonarr didn't get the quality profiles from Profilarr: somebody took that out in Profilarr. You can still sync that in Profilarr yourself." {
		t.Errorf("got %+v", out)
	}
	s.still(t, work, out)
	if len(s.apps) != 2 || !slices.Equal(s.apps[0].profiles, []string{"1080p Balanced", "2160p Remux"}) || len(s.apps[1].profiles) > 0 || s.apps[0].trigger != "none" || !s.delays {
		t.Errorf("Croft changed %+v and %+v", s.apps[0], s.apps[1])
	}
	for _, call := range s.calls {
		if strings.HasPrefix(call, "profilarr POST") && !strings.HasPrefix(call, "profilarr POST /auth/log") && !strings.HasSuffix(call, "/create") {
			t.Errorf("Croft did %s", call)
		}
	}
	if s.managers["radarr"][0]["activeProfileName"] != "2160p Remux" || s.managers["sonarr"][0]["activeProfileName"] != "HD-1080p" {
		t.Errorf("Seerr uses %v", s.managers)
	}
}
