//go:build rig

package rig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const watchstate = "http://127.0.0.1:18081/v1/api"

// WatchState reads what somebody watched in Jellyfin, and writes it back there. A
// person would have two servers, but one is enough to see both dates.
//
// Source, read 23 December 2026:
// https://github.com/arabcoders/watchstate/tree/166612b9396df14f2b79f08e54cf7442d4c96971/src/API
func TestHelpersWatchHistory(t *testing.T) {
	s := healthy(t)
	folder := filepath.Join(s.dir, "config/watchstate")
	if err := os.MkdirAll(folder, 0o755); err != nil { //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	s.compose(t, "--profile", "helpers", "up", "--detach", "--no-deps", "watchstate")
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := s.command("docker", "logs", "--tail", "80", "rig-watchstate")
			t.Log(out)
		}
	})
	eventually(t, "WatchState to start", func() error {
		return service{url: watchstate}.call(t, "GET", "/system/healthcheck", nil, nil)
	})

	// Croft finds the key that WatchState made for itself.
	results, _, _ := s.check(t)
	for id, say := range map[string]string{
		"rig-watchstate/answers": "WatchState answers.",
		"rig-watchstate/set-up":  "Nobody has made the login for WatchState.",
		"rig-watchstate/servers": "WatchState has no media servers, so it copies nothing.",
	} {
		if results[id].Say != say {
			t.Errorf("a new one: %s says %q, want %q", id, results[id].Say, say)
		}
	}

	app := s.setUpWatchState(t, folder)
	results, _, _ = s.check(t)
	for id, say := range map[string]string{
		"rig-watchstate/set-up":   "WatchState has a login.",
		"rig-watchstate/reads":    "WatchState hasn't read the watch history of jellyfin in two days.",
		"rig-watchstate/writes":   "WatchState has never copied history to jellyfin.",
		"rig-watchstate/last-run": "WatchState's copy jobs haven't run yet.",
	} {
		if results[id].Say != say {
			t.Errorf("before the first copy: %s says %q, want %q", id, results[id].Say, say)
		}
	}

	for _, job := range []string{"import", "export"} {
		app.must(t, "POST", "/tasks/"+job+"/queue", object{}, nil)
		within(t, 4*time.Minute, "WatchState to "+job, func() error { return hasCopied(t, app, job) })
		app.must(t, "POST", "/system/env/WS_CRON_"+strings.ToUpper(job), object{"value": true}, nil)
	}
	s.expect(t, "WatchState to be fine", []string{
		"rig-watchstate/reaches-jellyfin-server@rig-jellyfin", "rig-watchstate/server-answers",
		"rig-watchstate/reads", "rig-watchstate/writes", "rig-watchstate/jobs", "rig-watchstate/last-run",
	}, nil)
	if t.Failed() {
		return
	}

	var servers []struct{ Token string }
	app.must(t, "GET", "/backends", nil, &servers)
	knows := func(t *testing.T, token string) {
		app.must(t, "PATCH", "/backend/jellyfin", []object{{"key": "token", "value": token}}, nil)
	}
	for _, f := range []bookFault{
		s.stopped("WatchState", "rig-watchstate/server-answers", "rig-watchstate/reads"),
		{
			name:     "WatchState has an old token for Jellyfin",
			sabotage: func(t *testing.T) { knows(t, "wrong") },
			repair:   func(t *testing.T) { knows(t, servers[0].Token) },
			problem:  "rig-watchstate/server-answers", say: "WatchState can't use jellyfin.",
			waiting: []string{"rig-watchstate/reads", "rig-watchstate/writes"},
		},
	} {
		if !t.Run(f.name, func(t *testing.T) { s.bookFault(t, f) }) {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}
}

// setUpWatchState makes the login and adds Jellyfin, with the calls that Croft's
// pack lists.
func (s *stack) setUpWatchState(t *testing.T, folder string) service {
	t.Helper()
	app := opensWatchState(t, watchstate, folder)
	app.must(t, "POST", "/system/auth/signup", object{"username": rigUser, "password": rigPassword}, nil)

	jellyfin := service{url: "http://127.0.0.1:18096", header: "Authorization", login: `MediaBrowser Client="Rig", Device="Rig", DeviceId="rig-history", Version="1"`}
	var session struct{ AccessToken string }
	jellyfin.must(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": rigPassword}, &session)
	server := object{"url": "http://jellyfin:8096", "token": session.AccessToken}
	var people []struct {
		ID              string
		Admin, Disabled bool
	}
	app.must(t, "POST", "/backends/users/jellyfin", server, &people)
	if len(people) != 1 || !people[0].Admin || people[0].Disabled {
		t.Fatalf("WatchState finds %+v in Jellyfin", people)
	}
	server["name"], server["type"], server["user"] = "jellyfin", "jellyfin", people[0].ID
	server["import"], server["export"] = object{"enabled": true}, object{"enabled": true}
	app.must(t, "POST", "/backends", server, nil)
	return app
}

// opensWatchState reads the key that WatchState made for itself.
func opensWatchState(t *testing.T, address, folder string) service {
	t.Helper()
	settings, err := os.ReadFile(filepath.Join(folder, "config/.env")) //nolint:gosec // The test chose the folder.
	if err != nil {
		t.Fatal(err)
	}
	_, key, ok := strings.Cut("\n"+string(settings), "\nWS_API_KEY=")
	if !ok {
		t.Fatal("WatchState made no key")
	}
	key, _, _ = strings.Cut(key, "\n")
	return service{url: address, header: "X-APIKEY", login: strings.TrimSpace(key)}
}

// hasCopied looks whether WatchState has a date for the last import or export.
func hasCopied(t *testing.T, app service, job string) error {
	var servers []map[string]any
	if err := app.call(t, "GET", "/backends", nil, &servers); err != nil {
		return err
	}
	if len(servers) != 1 {
		return fmt.Errorf("it has %d servers", len(servers))
	}
	if copies, ok := servers[0][job].(map[string]any); !ok || copies["lastSync"] == nil {
		return errors.New("it hasn't")
	}
	return nil
}

// The page builds a stack with WatchState, and Croft makes its login with what the
// person typed. It connects Jellyfin too, because it has a key by then, but starts no copy.
func TestHelpersWatchHistorySetup(t *testing.T) {
	s, _ := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"jellyfin", "watchstate"},
		"typed": object{"login.name": rigUser, "login.password": rigPassword},
	}}))
	if _, text := p.ask(t, "GET", "/api/job", "", ""); strings.Contains(text, rigPassword) || strings.Contains(text, "didn't accept") {
		t.Errorf("what Croft did: %s", text)
	}
	s.expect(t, "WatchState to have its login", []string{
		"croft-watchstate/answers", "croft-watchstate/set-up", "croft-watchstate/servers", "croft-watchstate/server-answers",
	}, nil)
	if results, _, _ := s.check(t); results["croft-watchstate/reads"].Status != "broken" {
		t.Errorf("it copies nothing yet, but Croft says %q", results["croft-watchstate/reads"].Say)
	}
	p.does(t, "undo", "")
	s.allGone(t)
}
