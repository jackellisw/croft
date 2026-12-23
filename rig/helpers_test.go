//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	cleanuparr  = "http://127.0.0.1:11012"
	maintainerr = "http://127.0.0.1:16246/api"
	profilarr   = "http://127.0.0.1:16868/api/v1"
	neutarr     = "http://127.0.0.1:19705/api"
)

// The apps that help the others run beside the usual stack. None of them removes
// or searches for anything here. A fault in one has one cause, and films still play.
func TestHelpers(t *testing.T) {
	s := healthy(t)
	s.startHelpers(t)

	results, r, code := s.check(t)
	for id, say := range map[string]string{
		"rig-whisparr/root-folders":                            "Whisparr can open its library folders.",
		"rig-whisparr/reaches-download-client@rig-sabnzbd":     "Whisparr can reach SABnzbd.",
		"rig-whisparr/download-clients":                        "Whisparr can use its download clients.",
		"rig-cleanuparr/set-up":                                "Cleanuparr is set up.",
		"rig-cleanuparr/reaches-film-manager@rig-radarr":       "Cleanuparr can reach Radarr.",
		"rig-cleanuparr/reaches-series-manager@rig-sonarr":     "Cleanuparr can reach Sonarr.",
		"rig-cleanuparr/reaches-download-client@rig-sabnzbd":   "Cleanuparr can reach SABnzbd.",
		"rig-maintainerr/set-up":                               "Maintainerr is set up.",
		"rig-maintainerr/reaches-jellyfin-server@rig-jellyfin": "Maintainerr can reach Jellyfin.",
		"rig-maintainerr/sees-libraries":                       "Maintainerr can see the libraries of your media server.",
		"rig-maintainerr/reaches-film-manager@rig-radarr":      "Maintainerr can reach Radarr.",
		"rig-profilarr/answers":                                "Profilarr answers.",
		"rig-profilarr/databases":                              "Profilarr can use its databases of settings.",
		"rig-profilarr/quality-profiles":                       "Profilarr has no Radarr or Sonarr yet.",
		"rig-neutarr/set-up":                                   "NeutArr is set up.",
		"rig-neutarr/reaches-film-manager@rig-radarr":          "NeutArr can reach Radarr.",
	} {
		if results[id].Say != say {
			t.Errorf("%s says %q, want %q", id, results[id].Say, say)
		}
	}
	if code != 0 {
		t.Errorf("Croft says %q, with exit code %d", r.says(), code)
	}
	if t.Failed() {
		return
	}
	for _, f := range s.helperFaults() {
		if !t.Run(f.name, func(t *testing.T) { s.bookFault(t, f) }) {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}
}

func (s *stack) helperFaults() []bookFault {
	return []bookFault{
		s.lostFolder("Whisparr", "library/adult", "Whisparr can't open its library folder /library/adult.", "rig-whisparr/used-folders"),
		s.stopped("Whisparr", "rig-whisparr/reaches-download-client@rig-sabnzbd"),
		s.stopped("Cleanuparr", "rig-cleanuparr/set-up", "rig-cleanuparr/reaches-film-manager@rig-radarr"),
		{
			name:     "Maintainerr has an old key for Radarr",
			sabotage: func(t *testing.T) { maintainerrKnows(t, "PUT", "/settings/radarr/1", "wrong") },
			repair:   func(t *testing.T) { maintainerrKnows(t, "PUT", "/settings/radarr/1", rigKey) },
			problem:  "rig-maintainerr/reaches-film-manager@rig-radarr", say: "Maintainerr's key for Radarr is wrong.",
		},
		s.stopped("Maintainerr", "rig-maintainerr/set-up", "rig-maintainerr/sees-libraries"),
		s.stopped("Profilarr", "rig-profilarr/answers"),
		{
			name:     "NeutArr has an old key for Radarr",
			sabotage: func(t *testing.T) { s.neutarrKnows(t, "wrong") },
			repair:   func(t *testing.T) { s.neutarrKnows(t, rigKey) },
			problem:  "rig-neutarr/reaches-film-manager@rig-radarr", say: "NeutArr's key for Radarr is wrong.",
		},
		s.stopped("NeutArr", "rig-neutarr/set-up"),
	}
}

// startHelpers starts the apps, and connects them the way a person does.
func (s *stack) startHelpers(t *testing.T) {
	t.Helper()
	for _, folder := range []string{"config/whisparr", "config/cleanuparr", "config/maintainerr", "config/profilarr", "config/neutarr", "library/adult", "downloads/adult"} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			for _, name := range []string{"rig-whisparr", "rig-cleanuparr", "rig-maintainerr", "rig-profilarr", "rig-neutarr"} {
				out, _ := s.command("docker", "logs", "--tail", "80", name)
				t.Log(name, out)
			}
		}
	})
	s.write(t, "config/whisparr/config.xml", "<Config><ApiKey>"+rigKey+"</ApiKey><AuthenticationMethod>External</AuthenticationMethod><AnalyticsEnabled>False</AnalyticsEnabled></Config>\n")
	s.write(t, "config/neutarr/users.json", `{"jwt_secret":"rig-only-secret-of-the-rig-itself-1","api_key":"`+rigKey+`","users":[{"username":"rig","password_hash":"none"}]}`)
	s.neutarrKnows(t, rigKey)
	s.compose(t, "--profile", "helpers", "up", "--detach", "--no-deps", "whisparr", "cleanuparr", "maintainerr", "profilarr", "neutarr")
	s.setUpWhisparr(t)
	s.setUpCleanuparr(t)
	setUpMaintainerr(t)
	eventually(t, "Profilarr to start", func() error { return service{url: profilarr}.call(t, "GET", "/health", nil, nil) })
	eventually(t, "NeutArr to start", func() error { return service{url: neutarr}.call(t, "GET", "/health", nil, nil) })
}

// setUpWhisparr gives Whisparr its folder, a client and an indexer. It refuses a
// SABnzbd that doesn't have its category.
func (s *stack) setUpWhisparr(t *testing.T) {
	t.Helper()
	whisparr := withKey("http://127.0.0.1:16969/api/v3", rigKey)
	eventually(t, "Whisparr to take its library folder", func() error {
		return whisparr.call(t, "POST", "/rootfolder", object{"path": "/library/adult"}, nil)
	})
	s.must(t, "docker", "exec", "rig-sabnzbd", "curl", "--fail", "--silent", "http://localhost:8080/api?mode=set_config&section=categories&keyword=adult&apikey="+sabnzbdKey)
	eventually(t, "Whisparr to accept SABnzbd", func() error {
		return whisparr.call(t, "POST", "/downloadclient", sabnzbdClient("tvCategory", "adult"), nil)
	})
	// Prowlarr's test site has no adult videos, and Whisparr's own test refuses an
	// indexer that finds nothing. forceSave skips that test.
	whisparr.must(t, "POST", "/indexer?forceSave=true", object{
		"name": "Rig", "enableRss": true, "protocol": "usenet", "priority": 25,
		"implementation": "Newznab", "configContract": "NewznabSettings",
		"fields": fields(object{"baseUrl": "http://prowlarr:9696/1", "apiPath": "/api", "apiKey": rigKey, "categories": []int{6000}}),
	}, nil)
}

// setUpCleanuparr makes the account, and connects three apps. Every job that can
// remove something stays off.
//
// Source, read 22 December 2026:
// https://github.com/Cleanuparr/Cleanuparr/tree/651a6eb6a69a9dfca5b1e743726d8d14a9797f62/code/backend/Cleanuparr.Api/Features
func (s *stack) setUpCleanuparr(t *testing.T) {
	t.Helper()
	app := service{url: cleanuparr + "/api"}
	eventually(t, "Cleanuparr to start", func() error { return app.call(t, "GET", "/auth/status", nil, nil) })
	app.must(t, "POST", "/auth/setup/account", object{"username": rigUser, "password": rigPassword}, nil)
	app.must(t, "POST", "/auth/setup/complete", nil, nil)
	// Croft gets the key out of the database. The test signs in, like the page does.
	var session struct {
		Tokens struct{ AccessToken string }
	}
	app.must(t, "POST", "/auth/login", object{"username": rigUser, "password": rigPassword}, &session)
	app.header, app.login = "Authorization", "Bearer "+session.Tokens.AccessToken
	app.must(t, "POST", "/configuration/radarr/instances", object{"enabled": true, "name": "Radarr", "url": "http://radarr:7878", "apiKey": rigKey, "version": 5}, nil)
	app.must(t, "POST", "/configuration/sonarr/instances", object{"enabled": true, "name": "Sonarr", "url": "http://sonarr:8989", "apiKey": s.sonarr(t).login, "version": 4}, nil)
	app.must(t, "POST", "/configuration/download_client", object{"enabled": true, "name": "SABnzbd", "typeName": "Sabnzbd", "host": "http://sabnzbd:8080", "apiKey": sabnzbdKey}, nil)
}

// setUpMaintainerr connects it to Jellyfin and Radarr, and makes no rule.
//
// Source, read 22 December 2026:
// https://github.com/Maintainerr/Maintainerr/blob/c64d1d45a7d47836d6c8af327f324ec457964f2c/apps/server/src/modules/settings/settings.controller.ts
func setUpMaintainerr(t *testing.T) {
	t.Helper()
	jellyfin := service{url: "http://127.0.0.1:18096", header: "Authorization", login: `MediaBrowser Client="Rig", Device="Rig", DeviceId="rig-helpers", Version="1"`}
	var session struct{ AccessToken string }
	jellyfin.must(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": rigPassword}, &session)
	app := service{url: maintainerr}
	eventually(t, "Maintainerr to start", func() error { return app.call(t, "GET", "/health/ready", nil, nil) })
	var saved struct {
		Code    int
		Message string
	}
	app.must(t, "POST", "/settings/jellyfin", object{"jellyfin_url": "http://jellyfin:8096", "jellyfin_api_key": session.AccessToken}, &saved)
	if saved.Code != 1 {
		t.Fatalf("Maintainerr refuses Jellyfin: %s", saved.Message)
	}
	maintainerrKnows(t, "POST", "/settings/radarr", rigKey)
}

func maintainerrKnows(t *testing.T, method, path, key string) {
	t.Helper()
	service{url: maintainerr}.must(t, method, path, object{"serverName": "Radarr", "url": "http://radarr:7878", "apiKey": key}, nil)
}

// neutarrKnows writes the settings that NeutArr's page would. It asks for no
// searches. NeutArr reads the file again after five seconds.
//
// Source, read 22 December 2026:
// https://github.com/I-am-PUID-0/NeutArr/blob/fd4e0838f3fd1ce7899203b96698ddba88a74af8/src/primary/settings_manager.py
func (s *stack) neutarrKnows(t *testing.T, key string) {
	t.Helper()
	settings, err := json.Marshal(object{
		"instances":           []object{{"name": "Films", "api_url": "http://radarr:7878", "api_key": key, "enabled": true}},
		"hunt_missing_movies": 0, "hunt_upgrade_movies": 0, "sleep_duration": 3600,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "config/neutarr/radarr.json", string(settings))
	if out, _ := s.command("docker", "ps", "--quiet", "--filter", "name=rig-neutarr"); strings.TrimSpace(out) == "" {
		return // It reads the file when it starts.
	}
	eventually(t, "NeutArr to read its settings", func() error {
		var now struct {
			Instances []struct {
				Key string `json:"api_key"`
			}
		}
		if err := withKey(neutarr, rigKey).call(t, "GET", "/settings/radarr", nil, &now); err != nil {
			return err
		}
		if len(now.Instances) != 1 || now.Instances[0].Key != key {
			return errors.New("it still has the old ones")
		}
		return nil
	})
}

// Croft builds a stack with these apps without a login, and takes it away again.
// Nothing in it can delete or search yet.
func TestHelpersSetup(t *testing.T) {
	s, home := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	out := s.setUp(t, home, "jellyfin, radarr, prowlarr, sabnzbd, whisparr, cleanuparr, maintainerr, profilarr, neutarr", "")
	for app, port := range map[string]int{"Whisparr": 6969, "Cleanuparr": 11011, "Profilarr": 6868, "NeutArr": 9705} {
		if want := fmt.Sprintf("Open %s at http://localhost:%d", app, port); !strings.Contains(out, want) {
			t.Errorf("Croft doesn't say %q", want)
		}
	}
	s.expect(t, "the apps that help to answer", []string{
		"croft-whisparr/answers", "croft-whisparr/root-folders", "croft-cleanuparr/answers",
		"croft-maintainerr/answers", "croft-maintainerr/database", "croft-profilarr/answers", "croft-neutarr/answers",
	}, nil)
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
}

// With a login, Croft connects each helper to the others. After that none of them
// may delete or search by itself. This hasn't run yet.
//
// Sources, read 23 December 2026:
//
//	https://github.com/Cleanuparr/Cleanuparr/tree/651a6eb6a69a9dfca5b1e743726d8d14a9797f62/code/backend/Cleanuparr.Api/Features
//	https://github.com/I-am-PUID-0/NeutArr/blob/fd4e0838f3fd1ce7899203b96698ddba88a74af8/src/primary/settings_manager.py
//	https://github.com/Maintainerr/Maintainerr/blob/c64d1d45a7d47836d6c8af327f324ec457964f2c/apps/server/src/modules/rules/rules.controller.ts
func TestHelpersSetupConnects(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd", "cleanuparr", "maintainerr", "neutarr"},
		"typed": object{"login.name": rigUser, "login.password": rigPassword},
	}}))
	_, job := p.ask(t, "GET", "/api/job", "", "")
	s.keepsNoPassword(t, folder, job)
	s.expect(t, "the helpers to reach the others", []string{
		"croft-cleanuparr/set-up", "croft-cleanuparr/reaches-film-manager@croft-radarr", "croft-cleanuparr/reaches-series-manager@croft-sonarr", "croft-cleanuparr/reaches-download-client@croft-sabnzbd",
		"croft-maintainerr/set-up", "croft-maintainerr/reaches-jellyfin-server@croft-jellyfin", "croft-maintainerr/reaches-film-manager@croft-radarr",
		"croft-neutarr/set-up", "croft-neutarr/reaches-film-manager@croft-radarr",
	}, nil)

	cleaner := service{url: "http://127.0.0.1:11011/api"}
	var session struct {
		Tokens struct{ AccessToken string }
	}
	cleaner.must(t, "POST", "/auth/login", object{"username": rigUser, "password": rigPassword}, &session)
	cleaner.header, cleaner.login = "Authorization", "Bearer "+session.Tokens.AccessToken
	for _, job := range []string{"queue_cleaner", "malware_blocker", "download_cleaner", "seeker"} {
		var now struct{ Enabled, ProactiveSearchEnabled bool } // Its other search only replaces what it removed.
		cleaner.must(t, "GET", "/configuration/"+job, nil, &now)
		if now.Enabled || now.ProactiveSearchEnabled {
			t.Errorf("Cleanuparr has its %s on: %+v", job, now)
		}
	}

	text, err := os.ReadFile(folder + "/settings/neutarr/config/radarr.json") //nolint:gosec // It is in the folder of this test.
	if err != nil {
		t.Fatal(err)
	}
	var hunts object
	if err := json.Unmarshal(text, &hunts); err != nil || hunts["hunt_missing_movies"] != 0.0 || hunts["hunt_upgrade_movies"] != 0.0 {
		t.Errorf("NeutArr would look for films: %v", err)
	}
	var rules []object
	service{url: "http://127.0.0.1:6246/api"}.must(t, "GET", "/rules", nil, &rules)
	if len(rules) != 0 {
		t.Errorf("Maintainerr has %d rules", len(rules))
	}

	p.does(t, "undo", "")
	s.allGone(t)
}
