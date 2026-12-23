//go:build rig

package rig

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"
)

// The apps that guard or open a server run beside the films. Croft only checks
// them. Nobody has run this test yet.
func TestServer(t *testing.T) {
	s := newStack(t, "config/authelia", "config/cloudflared", "config/silo", "config/traefik/routes")
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	t.Cleanup(func() { s.stop(t) })
	s.setPassword(t)
	s.write(t, "config/authelia/configuration.yml", autheliaSettings)
	s.write(t, "config/authelia/users.yml", autheliaUsers)
	s.setUpTraefik(t, true)
	s.setUpTunnel(t)

	s.compose(t, "--profile", "server", "up", "--detach", "--wait", "postgres")
	for _, database := range []string{"authelia", "proxy-admin"} {
		s.must(t, "docker", "exec", "rig-postgres", "createdb", "--username", "rig", database)
	}
	s.compose(t, "--profile", "server", "up", "--detach", "traefik", "authelia", "pgadmin", "traefik-proxy-admin", "silo")
	// A new Silo makes its whole database first.
	within(t, 10*time.Minute, "Silo to start", func() error {
		_, err := s.command("docker", "exec", "rig-silo", "curl", "--fail", "--silent", "http://localhost:8080/api/v1/health")
		return err
	})
	s.onlyProblem(t, "", "")
	results, _, _ := s.check(t)
	for id, say := range map[string]string{
		"rig-authelia/answers":                                  "Authelia answers. Croft doesn't test who it lets in.",
		"rig-authelia/reaches-database@rig-postgres":            "Authelia can reach PostgreSQL.",
		"rig-pgadmin/answers":                                   "pgAdmin answers. Croft doesn't test the databases in it.",
		"rig-traefik-proxy-admin/answers":                       "Traefik Proxy Admin answers. Croft doesn't test the routes in it.",
		"rig-traefik-proxy-admin/reaches-database@rig-postgres": "Traefik Proxy Admin can reach PostgreSQL.",
		"rig-silo/answers":                                      "Silo answers.",
	} {
		if results[id].Say != say {
			t.Errorf("%s says %q, want %q", id, results[id].Say, say)
		}
	}
	if t.Failed() {
		return
	}

	for container, app := range map[string]string{"rig-authelia": "Authelia", "rig-pgadmin": "pgAdmin", "rig-traefik-proxy-admin": "Traefik Proxy Admin", "rig-silo": "Silo"} {
		t.Run(app+" stops", func(t *testing.T) {
			s.must(t, "docker", "stop", container)
			s.onlyProblem(t, container+"/running", app+" stopped.", container+"/answers")
			s.must(t, "docker", "start", container)
			s.onlyProblem(t, "", "")
		})
	}
	t.Run("their database stops", func(t *testing.T) {
		s.must(t, "docker", "stop", "rig-postgres")
		s.onlyProblem(t, "rig-postgres/running", "PostgreSQL stopped.", "rig-authelia/answers", "rig-traefik-proxy-admin/answers")
		// An app can stop when it loses its database.
		s.must(t, "docker", "start", "rig-postgres", "rig-authelia", "rig-traefik-proxy-admin")
		s.onlyProblem(t, "", "")
	})

	// This tunnel can't get a connection. The way from it to Traefik works.
	s.compose(t, "--profile", "server", "up", "--detach", "cloudflared")
	s.onlyProblem(t, "rig-cloudflared/connected", "cloudflared has no connection to Cloudflare, so nobody can come in through it.")
	results, _, _ = s.check(t)
	if got := results["rig-cloudflared/reaches-reverse-proxy@rig-traefik"]; got.Say != "cloudflared can reach Traefik." {
		t.Errorf("%s says %q", got.ID, got.Say)
	}
}

// setUpTunnel writes the settings for a tunnel that nobody owns.
//
// Source, read 22 December 2026:
// https://github.com/cloudflare/cloudflared/blob/73fc76dfd2d2af8e9714d0b31fbb81b95e4f40df/connection/connection.go
func (s *stack) setUpTunnel(t *testing.T) {
	t.Helper()
	const id = "5f7f0c7e-0f4e-4f0b-9d63-0d6c1f0a7a10"
	secret := base64.StdEncoding.EncodeToString([]byte("rig-only-server-with-32-letters!"))
	s.write(t, "config/cloudflared/rig.json", fmt.Sprintf(`{"AccountTag":"rig","TunnelSecret":%q,"TunnelID":%q}`, secret, id))
	s.write(t, "config/cloudflared/config.yml", `tunnel: `+id+`
credentials-file: /etc/cloudflared/rig.json
ingress:
  - {hostname: films.example.test, service: "http://traefik:80"}
  - {service: "http_status:404"}
`)
}

// Source, read 22 December 2026:
// https://github.com/authelia/authelia/blob/8da42b2348b0351c6284a2940a9c5eec3d4cd3fd/config.template.yml
const autheliaSettings = `server: {address: 'tcp://:9092/'}
identity_validation: {reset_password: {jwt_secret: rig-only-server-with-enough-letters}}
authentication_backend: {file: {path: /config/users.yml}}
access_control: {default_policy: one_factor}
session:
  secret: rig-only-server-with-enough-letters
  cookies: [{domain: example.test, authelia_url: 'https://login.example.test'}]
storage:
  encryption_key: rig-only-server-with-enough-letters
  postgres: {address: 'tcp://postgres:5432', database: authelia, username: rig, password: rig-only-database}
notifier: {filesystem: {filename: /config/messages.txt}}
ntp: {disable_startup_check: true}
`

// This is the user of Authelia's own example. Nobody signs in here.
const autheliaUsers = `users:
  rig:
    displayname: Rig
    password: '$argon2id$v=19$m=65536,t=3,p=4$qOKNq+u5lZHOTnsJY1Sp3g$s6zT9EKncfkmIJmykzZProUigRRJ26hlTl1WC+mG2do'
    email: rig@example.com
`
