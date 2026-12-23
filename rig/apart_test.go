//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// These apps work beside the usual ones, or need nothing from them. The rig has no
// account for any of them, so it tests what Croft says without one. A person has
// to test the rest: a film that plays, a login that works, and an app's own mount.
func TestApart(t *testing.T) {
	s := newStack(t, "config/pulsarr", "config/riven", "config/altmount")
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	t.Cleanup(func() { s.stop(t) })
	s.setPassword(t)
	s.apart(t, "--wait", "apart-db")
	for _, name := range []string{"mediastorm", "aiostreams"} {
		s.must(t, "docker", "exec", "rig-apart-db", "createdb", "--username", "rig", name)
	}
	s.apart(t, "radarr", "prowlarr", "pulsarr", "riven", "clyde", "mediastorm", "aiostreams", "altmount")
	s.setUpPulsarr(t)

	const (
		database    = "rig-aiostreams/database"
		providers   = "rig-altmount/has-provider"
		rivenReach  = "rig-riven/reaches-indexer-manager@rig-prowlarr"
		radarrReach = "rig-pulsarr/reaches-film-manager@rig-radarr"
	)
	all := map[string]string{
		"rig-pulsarr/answers":    "ok: Pulsarr answers.",
		"rig-pulsarr/database":   "ok: Pulsarr can use its database.",
		"rig-pulsarr/watches":    "broken: Pulsarr isn't watching any watchlists, so nothing new is requested.",
		radarrReach:              "ok: Pulsarr can reach Radarr.",
		"rig-riven/answers":      "ok: Riven answers.",
		"rig-riven/debrid":       "broken: Riven could log in to no debrid service, so it can get no films.",
		rivenReach:               "ok: Riven can reach Prowlarr.",
		"rig-clyde/answers":      "ok: Clyde answers.",
		"rig-clyde/runs":         "unknown: Clyde says whether its program runs only to somebody who is signed in.",
		"rig-mediastorm/answers": "ok: mediastorm answers. Croft can't see whether its sources work.",
		"rig-aiostreams/answers": "ok: AIOStreams answers. Croft can't see which sources people chose in it.",
		database:                 "ok: AIOStreams can use its database.",
		"rig-altmount/answers":   "ok: AltMount answers.",
		providers:                "unknown: AltMount shows its usenet providers only to somebody who is signed in.",
	}
	s.says(t, all)

	for container, name := range map[string]string{
		"pulsarr": "Pulsarr", "riven": "Riven", "clyde": "Clyde", "mediastorm": "mediastorm", "aiostreams": "AIOStreams", "altmount": "AltMount",
	} {
		t.Run(name+" stops", func(t *testing.T) {
			s.must(t, "docker", "stop", "rig-"+container)
			s.says(t, map[string]string{"rig-" + container + "/running": "broken: " + name + " stopped."})
			s.fix(t, "rig-"+container+"/running")
			answers := "rig-" + container + "/answers"
			s.says(t, map[string]string{answers: all[answers]})
		})
	}
	t.Run("AIOStreams loses its database", func(t *testing.T) {
		s.must(t, "docker", "stop", "rig-apart-db")
		s.says(t, map[string]string{database: "broken: AIOStreams can't use its database."})
		s.must(t, "docker", "start", "rig-apart-db")
		s.says(t, map[string]string{database: "ok: AIOStreams can use its database."})
	})
	t.Run("Riven looks for Prowlarr on another port", func(t *testing.T) {
		t.Setenv("RIG_RIVEN_PROWLARR", "9697")
		s.apart(t, "riven")
		s.says(t, map[string]string{rivenReach: "broken: Riven looks for Prowlarr on the wrong port."})
	})
	t.Run("AltMount has no login and no provider", func(t *testing.T) {
		file := s.dir + "/config/altmount/config.yaml"
		s.must(t, "docker", "stop", "rig-altmount")
		s.must(t, "sudo", "-n", "sed", "--in-place", "s/login_required: true/login_required: false/", file)
		s.must(t, "sudo", "-n", "grep", "--quiet", "login_required: false", file)
		s.must(t, "docker", "start", "rig-altmount")
		s.says(t, map[string]string{providers: "broken: AltMount has no usenet provider, so its films can't play."})
	})
}

// apart starts apps, or makes them again if their settings changed.
func (s *stack) apart(t *testing.T, args ...string) {
	t.Helper()
	s.compose(t, append([]string{"--profile", "apart", "up", "--detach"}, args...)...)
}

// setUpPulsarr does what a person does on Pulsarr's page. It makes the first
// account and a key, and adds Radarr.
//
// Sources, read 22 December 2026:
//
//	https://github.com/jamcalli/Pulsarr/blob/c2594c90115ccc289b25b80b16c98c1af76ff932/src/routes/v1/users/create-admin.ts
//	https://github.com/jamcalli/Pulsarr/blob/c2594c90115ccc289b25b80b16c98c1af76ff932/src/routes/v1/api-keys/api-keys.ts
//	https://github.com/jamcalli/Pulsarr/blob/c2594c90115ccc289b25b80b16c98c1af76ff932/src/routes/v1/radarr/radarr-tst.ts
func (s *stack) setUpPulsarr(t *testing.T) {
	t.Helper()
	eventually(t, "Radarr to start", func() error { return radarr.call(t, "GET", "/system/status", nil, nil) })
	app := service{url: "http://127.0.0.1:18303"}
	eventually(t, "Pulsarr to start", func() error { return app.call(t, "GET", "/health", nil, nil) })
	app.must(t, "POST", "/v1/users/create-admin", object{"email": "rig@example.com", "username": rigUser, "password": rigPassword}, nil)
	app.must(t, "POST", "/v1/api-keys", object{"name": "Croft"}, nil)
	app.must(t, "POST", "/v1/radarr/instances", object{"name": "Films", "baseUrl": "http://radarr:7878", "apiKey": rigKey}, nil)
}

// says waits until each check has this status and sentence. It looks only at
// these, because an app without an account always has something to say. No
// password or key can be in what Croft says.
func (s *stack) says(t *testing.T, want map[string]string) {
	t.Helper()
	eventually(t, "Croft to say what it should", func() error {
		out, _ := s.command(s.croft, "check", "--json", "--keys", s.keys)
		for _, secret := range []string{"rig-only-database", rigKey} {
			if strings.Contains(out, secret) {
				t.Fatalf("Croft shows the secret %s", secret)
			}
		}
		var r report
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			return fmt.Errorf("can't read Croft's report: %w\n%s", err, out)
		}
		got := map[string]string{}
		for _, one := range r.Results {
			got[one.ID] = one.Status + ": " + one.Say
		}
		var wrong []error
		for id, say := range want {
			if got[id] != say {
				wrong = append(wrong, fmt.Errorf("%s is %q, want %q", id, got[id], say))
			}
		}
		return errors.Join(wrong...)
	})
}
