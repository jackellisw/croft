package packs_test

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const (
	helperApps = "sonarr, radarr, prowlarr, sabnzbd, qbittorrent, jellyfin, seerr, cleanuparr, maintainerr, neutarr"
	neutarrs   = "made-up-setup-token"
	emptySlot  = `[map[api_key: api_url: enabled:false name:Default]]`
)

// The helpers are a pretend Cleanuparr, Maintainerr and NeutArr. They do what the
// sources that their packs link say, and fail the test for any call that could
// delete or search.
type helpers struct {
	// Cleanuparr. Its key comes with its account.
	cleaner   string
	finished  bool
	instances map[string][]m
	loads     []m
	// Maintainerr answers 201 with a sentence when something goes wrong.
	rules    m
	managers map[string][]m
	plexes   []string
	// NeutArr. hunts has the settings of each app that it knows.
	hunter string
	hunts  map[string]m
	// deaf means that they answer as if they had saved something, but didn't.
	deaf bool
	next int
}

func (s *freshStack) withHelpers(t *testing.T, n int) *helpers {
	t.Helper()
	h := &helpers{
		instances: map[string][]m{}, managers: map[string][]m{"radarr": {}, "sonarr": {}},
		rules: m{"media_server_type": nil, "plex_name": nil, "plex_hostname": nil, "plex_port": 32400, "jellyfin_url": nil, "emby_url": nil, "seerr_url": nil},
		hunts: map[string]m{},
	}
	for app := range firstHunts() {
		h.hunts[app] = firstHunts()[app]
	}
	s.world.files["croft-neutarr"], s.world.files["croft-neutarr code"] = "neutarr-key", neutarrs
	s.world.files["croft-sabnzbd"], s.world.files["croft-qbittorrent"] = "sabnzbd-key", "qbittorrent-key"
	// The download clients have the person's login already, so this is only about the helpers.
	loads := func(w http.ResponseWriter, _ *http.Request, _ m) {
		reply(w, 200, m{"config": m{"misc": m{"username": ownerName, "password": "****"}}, "web_ui_username": ownerName})
	}
	s.startAt(t, n, 11, []pretendApp{
		{"cleanuparr", "ghcr.io/cleanuparr/cleanuparr", h.cleanuparr(t, s)},
		{"maintainerr", "ghcr.io/maintainerr/maintainerr", h.maintainerr(t, s)},
		{"neutarr", "iampuid0/neutarr", h.neutarr(t)},
		{"sabnzbd", "ghcr.io/linuxserver/sabnzbd", loads},
		{"qbittorrent", "ghcr.io/linuxserver/qbittorrent", loads},
	})
	return h
}

func (h *helpers) id() string { h.next++; return "id-" + strconv.Itoa(h.next) }

func (h *helpers) cleanuparr(t *testing.T, s *freshStack) func(http.ResponseWriter, *http.Request, m) {
	return func(w http.ResponseWriter, r *http.Request, body m) {
		call := r.Method + " " + r.URL.Path
		switch call {
		case "GET /api/auth/status":
			reply(w, 200, m{"setupCompleted": h.finished})
			return
		case "POST /api/auth/setup/account":
			if h.cleaner != "" {
				reply(w, 409, nil)
				return
			}
			h.cleaner = fmt.Sprint(body["username"], " ", body["password"])
			s.world.files["croft-cleanuparr"] = "cleanuparr-key"
			reply(w, 201, nil)
			return
		case "POST /api/auth/setup/complete":
			h.finished = true
			reply(w, 200, nil)
			return
		}
		if !h.finished || r.Header.Get("X-Api-Key") != "cleanuparr-key" {
			reply(w, 401, nil)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/api/configuration/")
		app, more, _ := strings.Cut(rest, "/")
		switch known := slices.Contains([]string{"sonarr", "radarr", "lidarr", "whisparr", "chaptarr"}, app); {
		case r.Method == http.MethodGet && known && more == "":
			reply(w, 200, m{"failedImportMaxStrikes": -1, "instances": append([]m{}, h.instances[app]...)})
		case r.Method == http.MethodPost && known && more == "instances":
			if body["version"] == nil {
				reply(w, 400, nil)
				return
			}
			if body["id"] = h.id(); !h.deaf {
				h.instances[app] = append(h.instances[app], body)
			}
			reply(w, 201, body)
		case call == "GET /api/configuration/download_client":
			reply(w, 200, m{"clients": append([]m{}, h.loads...)})
		case call == "POST /api/configuration/download_client":
			if body["username"] != nil || body["password"] != nil {
				reply(w, 400, nil)
				return
			}
			if body["id"] = h.id(); !h.deaf {
				h.loads = append(h.loads, body)
			}
			reply(w, 201, body)
		default:
			t.Errorf("Croft did %s in Cleanuparr", call)
			reply(w, 404, nil)
		}
	}
}

func (h *helpers) maintainerr(t *testing.T, s *freshStack) func(http.ResponseWriter, *http.Request, m) {
	bad := m{"status": "NOK", "code": 0, "message": "Connection test failed"}
	fine := m{"status": "OK", "code": 1, "message": "Success"}
	return func(w http.ResponseWriter, r *http.Request, body m) {
		call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/settings")
		app := strings.TrimPrefix(r.URL.Path, "/api/settings/")
		if r.Header.Get("X-Api-Key") != "" {
			t.Error("Maintainerr has no key")
		}
		save := func(fields m) {
			if !h.deaf {
				maps.Copy(h.rules, fields)
			}
			reply(w, 201, fine)
		}
		switch call {
		case "GET ":
			reply(w, 200, h.rules)
		case "GET /radarr", "GET /sonarr":
			reply(w, 200, h.managers[app])
		case "POST /radarr", "POST /sonarr":
			if body["id"] = h.id(); !h.deaf {
				h.managers[app] = append(h.managers[app], body)
			}
			reply(w, 201, fine)
		case "POST /jellyfin":
			if body["jellyfin_url"] != "http://jellyfin:8096" || !s.lets(fmt.Sprint(body["jellyfin_api_key"])) {
				reply(w, 201, bad)
				return
			}
			save(m{"media_server_type": "jellyfin", "jellyfin_url": body["jellyfin_url"]})
		case "POST /emby/test":
			reply(w, 201, m{"status": "OK", "code": 1, "users": []m{{"id": "e1", "name": "sam"}, {"id": "e2", "name": "alex"}}})
		case "POST /emby":
			if body["emby_user_id"] != "e1" {
				t.Errorf("Maintainerr acts for %v", body["emby_user_id"])
			}
			save(m{"media_server_type": "emby", "emby_url": body["emby_url"]})
		case "POST /plex/token":
			h.plexes = append(h.plexes, fmt.Sprint(body["plex_auth_token"]))
			save(m{"media_server_type": "plex"})
		case "POST ":
			if len(h.plexes) == 0 {
				reply(w, 201, m{"status": "NOK", "code": 0, "message": "Authenticate with Plex before saving Plex server settings."})
				return
			}
			save(body)
		case "POST /seerr":
			save(m{"seerr_url": body["url"], "key": body["api_key"]})
		default:
			t.Errorf("Croft did %s in Maintainerr", call)
			reply(w, 404, nil)
		}
	}
}

// firstHunts are the first settings of NeutArr for each app. It searches with them.
func firstHunts() map[string]m {
	empty := func(more m) m {
		all := m{"instances": []any{m{"name": "Default", "api_url": "", "api_key": "", "enabled": false}}, "sleep_duration": 900.0, "monitored_only": true, "hourly_cap": 20.0}
		maps.Copy(all, more)
		return all
	}
	return map[string]m{
		"sonarr": empty(m{"hunt_missing_items": 1.0, "hunt_upgrade_items": 0.0, "upgrade_mode": "episodes", "hunt_missing_mode": "episodes", "missing_search_interval": nil, "upgrade_search_interval": nil, "skip_future_episodes": true}),
		"radarr": empty(m{
			"hunt_missing_movies": 1.0, "hunt_upgrade_movies": 0.0, "missing_search_interval": nil, "upgrade_search_interval": nil, "skip_future_releases": true,
			"respect_minimum_availability": true, "release_types": []any{"physical"}, "release_type": "physical",
		}),
		"lidarr":   empty(m{"hunt_missing_mode": "artist", "hunt_missing_items": 1.0, "hunt_upgrade_items": 0.0, "skip_future_releases": true}),
		"whisparr": empty(m{"hunt_missing_items": 1.0, "hunt_upgrade_items": 0.0, "skip_future_releases": true}),
		"eros":     empty(m{}), "swaparr": {"enabled": false},
	}
}

func (h *helpers) neutarr(t *testing.T) func(http.ResponseWriter, *http.Request, m) {
	return func(w http.ResponseWriter, r *http.Request, body m) {
		call := r.Method + " " + r.URL.Path
		switch call {
		case "GET /api/auth/status":
			reply(w, 200, m{"has_users": h.hunter != ""})
			return
		case "POST /api/auth/setup":
			switch {
			case h.hunter != "":
				reply(w, 400, m{"error": "Setup already completed"})
			case body["setup_token"] != neutarrs || body["password"] != body["confirm_password"]:
				reply(w, 403, m{"error": "Valid first-run setup token required, not " + fmt.Sprint(body["setup_token"])})
			default:
				h.hunter = fmt.Sprint(body["username"], " ", body["password"])
				reply(w, 201, m{"success": true})
			}
			return
		}
		if r.Header.Get("X-Api-Key") != "neutarr-key" {
			reply(w, 401, nil)
			return
		}
		app := strings.TrimPrefix(r.URL.Path, "/api/settings/")
		switch {
		case call == "GET /api/settings":
			reply(w, 200, h.hunts)
		case r.Method == http.MethodPost && slices.Contains([]string{"sonarr", "radarr", "lidarr", "whisparr"}, app):
			// What isn't in the call goes back to its first setting.
			all := firstHunts()[app]
			for name := range body {
				if _, known := all[name]; !known {
					t.Errorf("NeutArr has no setting %s for %s", name, app)
				}
			}
			if maps.Copy(all, body); !h.deaf {
				h.hunts[app] = all
			}
			reply(w, 200, m{"success": true})
		default:
			t.Errorf("Croft did %s in NeutArr", call)
			reply(w, 404, nil)
		}
	}
}

// searches names what NeutArr would search for by itself.
func (h *helpers) searches() (list []string) {
	for app, all := range h.hunts {
		for name, value := range all {
			if strings.HasPrefix(name, "hunt_") && value != 0.0 && !strings.HasSuffix(name, "_mode") && !strings.Contains(fmt.Sprint(all["instances"]), "enabled:false") {
				list = append(list, app+" "+name)
			}
		}
	}
	return list
}

// After setup, the helpers know the other apps, and none of them deletes or
// searches anything. The pretend apps fail the test for any call that could.
func TestHelpersAreConnected(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 60)
	h := s.withHelpers(t, 60)
	typed := firstTyped()
	_, work := s.work(t, helperApps, typed, nil)
	if out := s.carry(t, work, typed); out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	left := strings.Join(work.Finish, "\n")
	for _, want := range []string{
		"Cleanuparr removes nothing yet. Choose at http://localhost:11011 what it may remove. That can take away downloads together with their files.",
		"Maintainerr deletes nothing until you make a rule at http://localhost:6246.",
		"NeutArr searches for nothing yet. Choose at http://localhost:9705 how many missing films and episodes it may look for.",
	} {
		if !strings.Contains(left, want) {
			t.Errorf("Croft doesn't say %q:\n%s", want, left)
		}
	}
	if strings.Contains(left, "make your account") || strings.Contains(left, "Add ") {
		t.Errorf("Croft leaves too much to the person:\n%s", left)
	}

	if h.cleaner != ownerName+" "+ownerPassword || h.hunter != ownerName+" "+ownerPassword {
		t.Errorf("Cleanuparr has the login %q, and NeutArr %q", h.cleaner, h.hunter)
	}
	for app, port := range map[string]string{"sonarr": "8989", "radarr": "7878"} {
		if got := fmt.Sprint(h.instances[app]); !strings.Contains(got, "apiKey:"+app+"-key") || !strings.Contains(got, "url:http://"+app+":"+port) || !strings.Contains(got, "enabled:true") || len(h.instances[app]) != 1 {
			t.Errorf("Cleanuparr has %s", got)
		}
		if got := fmt.Sprint(h.managers[app]); !strings.Contains(got, "apiKey:"+app+"-key") || !strings.Contains(got, "url:http://"+app+":"+port) || len(h.managers[app]) != 1 {
			t.Errorf("Maintainerr has %s", got)
		}
		if got := fmt.Sprint(h.hunts[app]["instances"]); !strings.Contains(got, "api_key:"+app+"-key") || !strings.Contains(got, "api_url:http://"+app+":"+port) || !strings.Contains(got, "enabled:true") {
			t.Errorf("NeutArr has %s", got)
		}
		if h.hunts[app]["hourly_cap"] != 20.0 || h.hunts[app]["sleep_duration"] != 900.0 || h.hunts[app]["monitored_only"] != true {
			t.Errorf("Croft changed how NeutArr searches: %v", h.hunts[app])
		}
	}
	if got := h.searches(); len(got) > 0 {
		t.Errorf("NeutArr would search by itself: %v", got)
	}
	if fmt.Sprint(h.hunts["swaparr"]["enabled"]) != "false" {
		t.Error("NeutArr would remove downloads")
	}
	var clients []string
	for _, c := range h.loads {
		clients = append(clients, fmt.Sprint(c["name"], " ", c["typeName"], " ", c["host"], " ", c["apiKey"]))
	}
	slices.Sort(clients)
	if want := []string{"SABnzbd Sabnzbd http://sabnzbd:8080 sabnzbd-key", "qBittorrent qBittorrent http://qbittorrent:8081 qbittorrent-key"}; !slices.Equal(clients, want) {
		t.Errorf("Cleanuparr has %q, want %q", clients, want)
	}
	if h.rules["media_server_type"] != "jellyfin" || h.rules["jellyfin_url"] != "http://jellyfin:8096" || h.rules["seerr_url"] != "http://seerr:5055" || h.rules["key"] != "seerr-key" {
		t.Errorf("Maintainerr has %v", h.rules)
	}
	for _, step := range work.Steps {
		for _, secret := range []string{neutarrs, "sonarr-key"} {
			if strings.Contains(step.Say()+step.Command(), secret) {
				t.Errorf("the plan shows a secret: %s", step.Command())
			}
		}
	}

	t.Run("a second time", func(t *testing.T) {
		h.hunts["sonarr"]["hunt_missing_items"] = 3.0 // The person wants it to search now.
		if out := s.carry(t, work, firstTyped()); out.Result != history.Worked {
			t.Fatalf("got %+v", out)
		}
		s.sentNothing(t, "cleanuparr", "maintainerr", "neutarr")
		if h.hunts["sonarr"]["hunt_missing_items"] != 3.0 {
			t.Error("Croft changed what the person set")
		}
	})

	t.Run("without Radarr", func(t *testing.T) {
		all, err := packs.All()
		if err != nil {
			t.Fatal(err)
		}
		old, err := setup.Written([]byte(composeOf(t, work)), all) // It remembers which logins Croft made.
		if err != nil {
			t.Fatal(err)
		}
		_, work := s.work(t, strings.Replace(helperApps, "radarr, ", "", 1), nil, &old)
		var gone []string
		for _, step := range work.Steps {
			if step.Do == engine.Remove {
				gone = append(gone, step.Container)
			}
			if step.Do == engine.Add && step.Entry.KeyOf != "" && !step.Entry.Again {
				t.Errorf("Croft would connect this again: %s", step.Say())
			}
		}
		for _, id := range []string{"cleanuparr", "maintainerr", "neutarr"} {
			if !slices.Contains(gone, "croft-"+id) {
				t.Errorf("%s keeps looking for a Radarr that is gone", id)
			}
		}
	})
}

// sentNothing fails if Croft sent more than questions to these apps.
func (s *freshStack) sentNothing(t *testing.T, apps ...string) {
	t.Helper()
	for _, call := range s.calls {
		app, how, _ := strings.Cut(call, " ")
		if slices.Contains(apps, app) && !strings.HasPrefix(how, "GET ") {
			t.Errorf("Croft did %s", call)
		}
	}
}

// What somebody chose in a helper stays, also if it leads to another app.
func TestHelpersKeepWhatIsThere(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 61)
	h := s.withHelpers(t, 61)
	mine := []any{m{"name": "Mine", "api_url": "http://192.0.2.4:8989", "api_key": "k", "enabled": true}}
	h.hunts["sonarr"]["instances"] = mine
	h.rules["media_server_type"], h.rules["emby_url"], h.rules["seerr_url"] = "emby", "http://192.0.2.5:8096", "http://192.0.2.6:5055"
	h.cleaner, h.finished = "alex somebody-else", true
	h.hunter = "alex somebody-else"
	s.world.files["croft-cleanuparr"] = "cleanuparr-key"
	typed := firstTyped()
	_, work := s.work(t, helperApps, typed, nil)
	if out := s.carry(t, work, typed); out.Result != history.Worked {
		t.Fatalf("got %+v", out)
	}
	if got := fmt.Sprint(h.hunts["sonarr"]["instances"]); got != fmt.Sprint(mine) || h.hunts["sonarr"]["hunt_missing_items"] != 1.0 {
		t.Errorf("NeutArr has %s", got)
	}
	if h.rules["media_server_type"] != "emby" || h.rules["jellyfin_url"] != nil || h.rules["seerr_url"] != "http://192.0.2.6:5055" {
		t.Errorf("Maintainerr has %v", h.rules)
	}
	if h.cleaner != "alex somebody-else" || h.hunter != "alex somebody-else" {
		t.Error("Croft replaced somebody's login")
	}
	told := strings.Join(s.told, "\n")
	for _, want := range []string{"Somebody set up NeutArr without Sonarr already.", "Somebody set up Maintainerr without Jellyfin already.", "Somebody set up Maintainerr without Seerr already."} {
		if !strings.Contains(told, want) {
			t.Errorf("Croft doesn't say %q:\n%s", want, told)
		}
	}
}

// The stack works without its helpers, so nothing that they refuse stops it.
func TestHelpersRefuse(t *testing.T) {
	t.Parallel()
	for i, tt := range []struct {
		name  string
		spoil func(*freshStack, *helpers)
		says  []string
	}{
		{"they save nothing", func(_ *freshStack, h *helpers) { h.deaf = true }, []string{
			"Cleanuparr answered, but it doesn't have Sonarr now", "Maintainerr answered", "it doesn't have Jellyfin now", "NeutArr answered", "it doesn't have Radarr now",
		}},
		{"Maintainerr can't use Jellyfin", func(s *freshStack, _ *helpers) { s.answer["POST /api/settings/jellyfin"] = 500 }, []string{"Croft couldn't add Jellyfin to Maintainerr"}},
		{"NeutArr wants another code", func(s *freshStack, _ *helpers) { s.world.files["croft-neutarr code"] = "made-up-other-code" }, []string{"NeutArr didn't accept your login, and answered with HTTP status 403"}},
		{"there is no code", func(s *freshStack, _ *helpers) { delete(s.world.files, "croft-neutarr code") }, []string{"croft can't read the setup code of NeutArr"}},
		{"Cleanuparr refuses the login", func(s *freshStack, _ *helpers) { s.answer["POST /api/auth/setup/account"] = 400 }, []string{"Cleanuparr didn't accept your login"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newFresh(t, 62+i)
			h := s.withHelpers(t, 62+i)
			tt.spoil(s, h)
			typed := firstTyped()
			_, work := s.work(t, helperApps, typed, nil)
			out := s.carry(t, work, typed)
			left := strings.Join(out.Left, "\n")
			if out.Result != history.Worked {
				t.Fatalf("the stack is gone because of a helper: %+v", out)
			}
			for _, want := range tt.says {
				if !strings.Contains(left, want) {
					t.Errorf("Croft doesn't say %q:\n%s", want, left)
				}
			}
			for _, secret := range []string{neutarrs, "made-up-other-code", "sonarr-key"} {
				if strings.Contains(left+strings.Join(s.told, "\n"), secret) {
					t.Errorf("Croft shows %s", secret)
				}
			}
			if len(s.roots["radarr"]) != 1 || !s.initialized {
				t.Error("the rest of the stack isn't finished")
			}
		})
	}
}

// Without a login, Croft connects what it can get into, and says what is left.
func TestHelpersWithoutALogin(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 70)
	h := s.withHelpers(t, 70)
	_, work := s.work(t, helperApps, nil, nil)
	if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	left := strings.Join(work.Finish, "\n")
	for _, want := range []string{
		"Open Cleanuparr at http://localhost:11011 to make your account and connect your apps.",
		"Open NeutArr at http://localhost:9705 to make your account. It asks for a setup token, which is in .setup-token, in the folder settings/neutarr/config of your stack.",
		"Add Jellyfin and Seerr in Maintainerr, at http://localhost:6246, once you have made your login for them.",
	} {
		if !strings.Contains(left, want) {
			t.Errorf("Croft doesn't say %q:\n%s", want, left)
		}
	}
	if h.cleaner+h.hunter != "" || h.rules["jellyfin_url"] != nil || len(h.instances) > 0 {
		t.Errorf("Croft made a login, or connected what it can't get into: %+v", h)
	}
	if len(h.managers["sonarr"]) != 1 || strings.Contains(fmt.Sprint(h.hunts["sonarr"]["instances"]), emptySlot) || len(h.searches()) > 0 {
		t.Errorf("the others know %v and %v, and search for %v", h.managers, h.hunts["sonarr"], h.searches())
	}
	for _, call := range s.calls {
		if strings.HasPrefix(call, "cleanuparr ") {
			t.Errorf("Croft did %s", call)
		}
	}
}

// Maintainerr asks for the person that it acts for in Emby.
func TestMaintainerrWithEmby(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 71)
	h := s.withHelpers(t, 71)
	s.startAt(t, 71, 21, []pretendApp{{"emby", "ghcr.io/linuxserver/emby", func(w http.ResponseWriter, _ *http.Request, _ m) { reply(w, 404, nil) }}})
	s.world.keys["croft-emby"] = "emby-key"
	s.look = s.world.config(t)
	_, work := s.work(t, "sonarr, radarr, prowlarr, sabnzbd, emby, maintainerr", firstTyped(), nil)
	work.Steps = slices.DeleteFunc(work.Steps, func(step engine.Step) bool { return step.Container != "croft-maintainerr" })
	for _, again := range []bool{false, true} {
		if out := s.carry(t, work, firstTyped()); out.Result != history.Worked || len(out.Left) > 0 {
			t.Fatalf("got %+v", out)
		}
		if again {
			s.sentNothing(t, "maintainerr")
		}
	}
	if h.rules["media_server_type"] != "emby" || h.rules["emby_url"] != "http://emby:8096" {
		t.Errorf("Maintainerr has %v", h.rules)
	}
}

// Maintainerr takes the token of a Plex first, and calls itself set up from then
// on. Croft can be cut off right after that, and finishes it the next time.
func TestMaintainerrWithPlex(t *testing.T) {
	t.Parallel()
	s := newPlexStack(t, 215)
	h := s.withHelpers(t, 215)
	s.apps += ", maintainerr"
	h.rules["media_server_type"], h.plexes = "plex", nil
	s.build(t)
	if len(h.plexes) > 0 || h.rules["plex_hostname"] != nil {
		t.Fatal("Croft didn't wait for the sign-in")
	}
	if out := s.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("got %+v", out)
	}
	if !slices.Equal(h.plexes, []string{serversKey}) || h.rules["plex_hostname"] != "plex" || h.rules["plex_port"] != 32400.0 || h.rules["plex_name"] != "Plex" || h.rules["plex_ssl"] != 0.0 {
		t.Errorf("Maintainerr has %v, with the tokens %d", h.rules, len(h.plexes))
	}
	if out := s.signIn(t, map[string]string{}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("the second time: %+v", out)
	}
	s.sentNothing(t, "maintainerr")
	if parts := s.stack.OwnerParts(s.plan(t, true).Steps); !slices.Contains(parts, "Connect Maintainerr, Sonarr and Radarr to Plex") {
		t.Errorf("the page shows %q", slices.Compact(parts))
	}
}
