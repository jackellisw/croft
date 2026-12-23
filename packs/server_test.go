package packs_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	cloudflaredImage = "cloudflare/cloudflared:2026.12.2"
	autheliaImage    = "ghcr.io/authelia/authelia:4.39"
	pgadminImage     = "dpage/pgadmin4:9"
	proxyAdminImage  = "iampuid0/traefik-proxy-admin:1.24.1"
	siloImage        = "ghcr.io/silo-server/silo-server:latest"

	// rigSecret stands for each token and password. It may never be in a report.
	rigSecret = "rig-only-never-show-this" //nolint:gosec // It is made up.
)

// fixed gives one answer to one call, with its status. Any other call fails the test.
type fixed map[string]struct {
	status int
	body   string
}

func (f fixed) serve(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		answer, ok := f[r.URL.RequestURI()]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
		}
		w.WriteHeader(answer.status)
		_, _ = w.Write([]byte(answer.body))
	}
}

// lookQuietly checks a stack, and fails the test if a secret is in what Croft says.
// It also returns what the Home screen says first.
func (w world) lookQuietly(t *testing.T) (map[string]engine.Result, string) {
	t.Helper()
	return checkQuietly(t, w.config(t))
}

func checkQuietly(t *testing.T, cfg engine.Config) (map[string]engine.Result, string) {
	t.Helper()
	report, err := engine.Check(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	picture := overview.Build(report, time.Now())
	for _, shown := range []any{report, picture} {
		text, err := json.Marshal(shown)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(text), rigSecret) {
			t.Errorf("a secret is in the report: %s", text)
		}
	}
	found := map[string]engine.Result{}
	for _, r := range report.Results {
		found[r.ID] = r
	}
	return found, strings.Join(picture.Headline, " ")
}

func TestCloudflared(t *testing.T) {
	const (
		id       = `"connectorId":"5f7f0c7e-0f4e-4f0b-9d63-0d6c1f0a7a10"`
		up       = `{"status":200,"readyConnections":4,` + id + `}`
		down     = `{"status":503,"readyConnections":0,` + id + `}`
		cut      = "tunnel/connected: cloudflared has no connection to Cloudflare, so nobody can come in through it."
		reach    = "tunnel/reaches-reverse-proxy@proxy"
		stray    = "tunnel/reaches-reverse-proxy"
		cantTell = "Croft can't tell whether cloudflared works, because its API doesn't answer."
	)
	// The last rule catches everything else, and has no hostname.
	rules := func(service string) string {
		return fmt.Sprintf(`{"version":3,"config":{"ingress":[
			{"hostname":"films.example.test","path":null,"service":%q,"originRequest":{"httpHostHeader":%q}},
			{"hostname":"","path":null,"service":"http_status:404","originRequest":{}}],"warp-routing":{}}}`, service, rigSecret)
	}
	tests := []struct {
		name   string
		status int
		ready  string // Nothing listens if it is empty.
		// service is where the tunnel leads. In it, 81 is a port where nothing listens.
		service            string
		apart              bool // Traefik is on another network.
		answers, connected pack.Status
		reach              pack.Status
		problem            string
	}{
		{name: "it works", status: 200, ready: up, service: "http://proxy:PORT", answers: pack.OK, connected: pack.OK, reach: pack.OK},
		{name: "it has no connection", status: 503, ready: down, service: "http://proxy:PORT", answers: pack.OK, connected: pack.Broken, reach: pack.OK, problem: cut},
		{name: "it can't see Traefik's network", status: 200, ready: up, service: "http://proxy:PORT", apart: true, answers: pack.OK, connected: pack.OK, reach: pack.Broken, problem: reach + ": cloudflared can't reach Traefik."},
		{name: "it uses the wrong port", status: 200, ready: up, service: "http://proxy:81", answers: pack.OK, connected: pack.OK, reach: pack.Broken, problem: reach + ": cloudflared looks for Traefik on the wrong port."},
		{name: "it leads to itself", status: 200, ready: up, service: "http://localhost:81", answers: pack.OK, connected: pack.OK, problem: stray + ": cloudflared looks for films.example.test inside its own container."},
		{name: "it leads to another machine", status: 200, ready: up, service: "https://nas.example.test", answers: pack.OK, connected: pack.OK},
		{name: "it leads to a socket", status: 200, ready: up, service: "unix:/run/app.sock", answers: pack.OK, connected: pack.OK},
		{name: "Croft can't ask", answers: pack.Unknown, connected: pack.Unknown},
		{name: "something else answers", status: 200, ready: `{"up":true}`, service: "http://proxy:PORT", answers: pack.Broken, connected: engine.Blocked, reach: engine.Blocked, problem: "tunnel/answers: cloudflared isn't answering."},
		{name: "it doesn't say how many connections", status: 200, ready: `{` + id + `}`, service: "http://proxy:PORT", answers: pack.OK, connected: pack.Unknown, reach: pack.OK},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.40.%d.%d", i+1, app) }
			pp := fake(t, at(2), 0, false, fixed{
				"/api/version":                       {200, `{"Version":"3.8.3"}`},
				"/api/http/services?status=disabled": {200, "[]"},
				"/api/http/routers?status=disabled":  {200, "[]"},
			}.serve(t))
			tp := 3
			if tt.ready != "" {
				tp = fake(t, at(1), 0, false, fixed{
					"/ready":  {tt.status, tt.ready},
					"/config": {200, rules(strings.ReplaceAll(tt.service, "PORT", strconv.Itoa(pp)))},
				}.serve(t))
			}
			network := "media"
			if tt.apart {
				network = "apart"
			}
			tunnel := box("tunnel", cloudflaredImage, "media", at(1), "TUNNEL_TOKEN="+rigSecret)
			tunnel["Args"] = []string{"--no-autoupdate", "tunnel", "run", "--token", rigSecret}
			found, headline := world{ports: map[string]int{"cloudflared": tp, "traefik": pp}, boxes: []m{tunnel, box("proxy", traefikImage, network, at(2))}}.lookQuietly(t)

			if got := problems(found); got != tt.problem {
				t.Errorf("Croft reports %q, want %q", got, tt.problem)
			}
			for id, want := range map[string]pack.Status{"tunnel/answers": tt.answers, "tunnel/connected": tt.connected, reach: tt.reach} {
				if got := found[id]; got.Status != want {
					t.Errorf("%s is %q (%s), want %q", id, got.Status, got.Say, want)
				}
			}
			if tt.answers == pack.Unknown {
				expect(t, found["tunnel/answers"], pack.Unknown, cantTell)
			}
			// A tunnel is how people come in from outside. Films at home play without it.
			if strings.Contains(headline, "play") {
				t.Errorf("Croft says %q", headline)
			}
		})
	}
}

// Only a tunnel is a way in. The same image can also do other jobs.
func TestCloudflaredWithAnotherJob(t *testing.T) {
	other := box("other", cloudflaredImage, "media", "127.41.0.1")
	other["Args"] = []string{"--no-autoupdate", "access", "tcp"}
	if found, _ := (world{boxes: []m{other}}).lookQuietly(t); len(found) != 0 {
		t.Errorf("Croft takes it for a tunnel: %v", found)
	}
}

// In a container, cloudflared tries five ports and then takes any. A person can fix one.
func TestCloudflaredPort(t *testing.T) {
	const ip = "127.41.0.2"
	port := strconv.Itoa(fake(t, ip, 0, false, fixed{
		"/ready":  {200, `{"status":200,"readyConnections":1,"connectorId":"x"}`},
		"/config": {200, `{"version":-1,"config":{"ingress":[{"hostname":"","service":"http://localhost:8080"}]}}`},
	}.serve(t)))
	for name, tt := range map[string]struct {
		args []string
		env  string
	}{
		"in the command":  {args: []string{"tunnel", "--metrics", "0.0.0.0:" + port, "run", "--token=" + rigSecret}},
		"in one argument": {args: []string{"tunnel", "--metrics=0.0.0.0:" + port, "run"}, env: "TUNNEL_METRICS=0.0.0.0:2"},
		"in a variable":   {args: []string{"tunnel", "run"}, env: "TUNNEL_METRICS=0.0.0.0:" + port},
	} {
		t.Run(name, func(t *testing.T) {
			tunnel := box("tunnel", cloudflaredImage, "media", ip, tt.env, "TUNNEL_TOKEN="+rigSecret)
			tunnel["Args"] = tt.args
			found, _ := world{ports: map[string]int{"cloudflared": 3}, boxes: []m{tunnel}}.lookQuietly(t)
			expect(t, found["tunnel/connected"], pack.OK, "")
		})
	}
}

// A serverApp is an app beside the films that answers one open call, and can keep
// its data in a database.
type serverApp struct {
	id, name, image string
	path, good, bad string // The call, the answer that it gives, and one from something else.
	ok              string
	database        string // The variable with the address of the database. PLACE is its host and port.
	optional        bool   // The app can work while Croft gets no answer.
}

var serverApps = []serverApp{
	{
		id: "authelia", name: "Authelia", image: autheliaImage, path: "/api/health", good: `{"status":"OK"}`, bad: `{"status":"KO"}`,
		ok: "Authelia answers. Croft doesn't test who it lets in.", database: "AUTHELIA_STORAGE_POSTGRES_ADDRESS=tcp://PLACE",
	},
	{
		id: "pgadmin", name: "pgAdmin", image: pgadminImage, path: "/misc/ping", good: "PING", bad: "<html>Welcome</html>",
		ok: "pgAdmin answers. Croft doesn't test the databases in it.", optional: true,
	},
	{
		id: "traefik-proxy-admin", name: "Traefik Proxy Admin", image: proxyAdminImage, path: "/api/health",
		good: `{"status":"ok","timestamp":"2026-12-22T10:00:00.000Z","environment":"production","uptime":12.5}`, bad: `{"status":"error"}`,
		ok: "Traefik Proxy Admin answers. Croft doesn't test the routes in it.", database: "DATABASE_URL=postgresql://tpa:" + rigSecret + "@PLACE/tpa",
	},
}

func TestServerApps(t *testing.T) {
	const reach = "app/reaches-database@db"
	for i, app := range serverApps {
		for j, tt := range []struct {
			name   string
			status int
			body   string // The usual answer if it is empty.
			want   pack.Status
			// problem is all that is broken, and says is a part of the unclear answer.
			problem, says string
		}{
			{name: "it works", status: 200, want: pack.OK},
			{name: "something else answers", status: 200, body: app.bad, want: pack.Broken, problem: "app/answers: " + app.name + " isn't answering."},
			{name: "it has a fault", status: 500, want: pack.Broken, problem: "app/answers: " + app.name + " isn't answering."},
			{name: "it wants a login", status: 401, want: pack.Unknown, says: "refused"},
		} {
			t.Run(app.name+" when "+tt.name, func(t *testing.T) {
				ip, body := fmt.Sprintf("127.42.%d.%d", i+1, j+1), app.good
				if tt.body != "" {
					body = tt.body
				}
				if app.optional && tt.status == 500 {
					tt.want, tt.problem = pack.Unknown, ""
				}
				port := fake(t, ip, 0, false, fixed{app.path: {tt.status, body}}.serve(t))
				found, headline := world{ports: map[string]int{app.id: port}, boxes: []m{box("app", app.image, "media", ip)}}.lookQuietly(t)
				if got := problems(found); got != tt.problem {
					t.Errorf("Croft reports %q, want %q", got, tt.problem)
				}
				if got := found["app/answers"]; got.Status != tt.want || !strings.Contains(got.Say, tt.says) || tt.want == pack.OK && got.Say != app.ok {
					t.Errorf("app/answers is %s (%s), want %s", got.Status, got.Say, tt.want)
				}
				if strings.Contains(headline, "won't") {
					t.Errorf("Croft says %q", headline)
				}
			})
		}
		if app.database == "" {
			continue
		}
		for j, tt := range []struct {
			name, place string // GOOD in it is the port where the database listens.
			change      func(app, db m)
			reach       pack.Status
			by, problem string
		}{
			{name: "it works", place: "db:GOOD", reach: pack.OK},
			{name: "it is on another machine", place: "db.example.test:5432"},
			{name: "it stopped", place: "db:GOOD", change: func(_, db m) { db["State"] = m{"Running": false} }, reach: engine.Blocked, by: "db/running", problem: "db/running: PostgreSQL stopped."},
			{name: "the port is wrong", place: "db:2", reach: pack.Broken, by: reach, problem: reach + ": " + app.name + " looks for PostgreSQL on the wrong port."},
			{
				name: "they share no network", place: "db:GOOD", reach: pack.Broken, by: reach, problem: reach + ": " + app.name + " can't reach PostgreSQL.",
				change: func(app, _ m) {
					networks := app["NetworkSettings"].(m)["Networks"].(m)
					networks["other"] = networks["media"]
					delete(networks, "media")
				},
			},
		} {
			t.Run("the database of "+app.name+": "+tt.name, func(t *testing.T) {
				at := func(n int) string { return fmt.Sprintf("127.43.%d.%d", 10*i+j+1, n) }
				port := fake(t, at(1), 0, false, fixed{app.path: {200, app.good}}.serve(t))
				dp := quiet(t, at(2), 0)
				place := strings.ReplaceAll(tt.place, "GOOD", strconv.Itoa(dp))
				one, db := box("app", app.image, "media", at(1), strings.ReplaceAll(app.database, "PLACE", place)), box("db", postgresImage, "media", at(2))
				if tt.change != nil {
					tt.change(one, db)
				}
				found, headline := world{ports: map[string]int{app.id: port, "postgresql": dp}, boxes: []m{one, db}}.lookQuietly(t)
				if got := problems(found); got != tt.problem {
					t.Errorf("Croft reports %q, want %q", got, tt.problem)
				}
				if got := found[reach].Status; got != tt.reach {
					t.Errorf("%s is %q, want %q", reach, got, tt.reach)
				}
				if got := found["app/answers"]; got.BlockedBy != tt.by {
					t.Errorf("app/answers waits for %q, want %q", got.BlockedBy, tt.by)
				}
				if strings.Contains(headline, "won't") {
					t.Errorf("Croft says %q", headline)
				}
			})
		}
	}
}

// Authelia can have its port and its database in its file, next to its secrets.
func TestAutheliaSettingsFile(t *testing.T) {
	const ip, dbIP = "127.41.0.3", "127.41.0.4"
	port := fake(t, ip, 0, false, fixed{"/api/health": {200, `{"status":"OK"}`}}.serve(t))
	dp := quiet(t, dbIP, 0)
	cfg := world{ports: map[string]int{"authelia": 3, "postgresql": dp}, boxes: []m{box("app", autheliaImage, "media", ip), box("db", postgresImage, "media", dbIP)}}.config(t)
	cfg.ReadKey = func(_ context.Context, _, _ string, source pack.KeySource) (string, appkey.State) {
		if source.File != "/config/configuration.yml" {
			return "", appkey.Missing
		}
		switch source.At {
		case "server.address":
			return fmt.Sprintf("tcp://:%d/authelia", port), appkey.Found
		case "storage.postgres.address":
			return fmt.Sprintf("tcp://db:%d", dp), appkey.Found
		}
		t.Errorf("Croft read %s", source.At)
		return "", appkey.Missing
	}
	found, _ := checkQuietly(t, cfg)
	expect(t, found["app/answers"], pack.OK, "")
	expect(t, found["app/reaches-database@db"], pack.OK, "Authelia can reach PostgreSQL.")
}

// With its own certificate it speaks only HTTPS. Croft can't ask then, and that is no fault.
func TestAutheliaWithItsOwnCertificate(t *testing.T) {
	const ip = "127.41.0.5"
	port := fake(t, ip, 0, true, fixed{}.serve(t))
	found, _ := world{ports: map[string]int{"authelia": port}, boxes: []m{box("app", autheliaImage, "media", ip)}}.lookQuietly(t)
	if got := found["app/answers"]; got.Status != pack.Unknown {
		t.Errorf("app/answers is %s (%s)", got.Status, got.Say)
	}
}

// Docker can keep pgAdmin away from its usual port, and then it takes another one.
// So a pgAdmin that Croft can't find is no fault.
func TestPgAdminOnAnotherPort(t *testing.T) {
	const ip = "127.41.0.6"
	port := strconv.Itoa(fake(t, ip, 0, false, fixed{"/misc/ping": {200, "PING"}}.serve(t)))
	look := func(env string) engine.Result {
		pgadmin := box("app", pgadminImage, "media", ip, "PGADMIN_DEFAULT_PASSWORD="+rigSecret, env)
		found, _ := world{ports: map[string]int{"pgadmin": 3}, boxes: []m{pgadmin}}.lookQuietly(t)
		return found["app/answers"]
	}
	expect(t, look("PGADMIN_LISTEN_PORT="+port), pack.OK, "")
	expect(t, look(""), pack.Unknown, "Croft can't tell whether pgAdmin works, because its API doesn't answer.")
}

// The first Traefik Proxy Admin and its fork have the same name, port and settings.
func TestBothProxyAdmins(t *testing.T) {
	for i, image := range []string{proxyAdminImage, "ghcr.io/janhouse/traefik-proxy-admin:latest"} {
		ip := fmt.Sprintf("127.41.1.%d", i+1)
		port := strconv.Itoa(fake(t, ip, 0, false, fixed{"/api/health": {200, `{"status":"ok"}`}}.serve(t)))
		// Nobody escaped the password, so Croft can't tell where the host starts.
		app := box("app", image, "media", ip, "PORT="+port, "DATABASE_URL=postgresql://tpa:"+rigSecret+"/x@db:5432/tpa")
		found, _ := world{ports: map[string]int{"traefik-proxy-admin": 3}, boxes: []m{app, box("db", postgresImage, "media", "127.41.1.9")}}.lookQuietly(t)
		expect(t, found["app/answers"], pack.OK, "")
		if r, ok := found["app/reaches-database@db"]; ok {
			t.Errorf("Croft guesses the database: %+v", r)
		}
	}
}

func TestSilo(t *testing.T) {
	const (
		reach  = "silo/reaches-database@db"
		url    = "DATABASE_URL=postgres://silo:" + rigSecret + "@db:PORT/silo?sslmode=disable"
		good   = `{"status":"ok","server_name":"Home","server_id":"0f8fad5b-d9cb-469f-a165-70867728950e"}`
		says   = "Silo isn't answering. After an update, it can work on its database for many minutes first."
		silent = "silo/answers: " + says
	)
	stop := func(c m) { c["State"] = m{"Running": false} }
	for i, tt := range []struct {
		name, body, env string
		status          int
		change          func(silo, db m)
		answers         pack.Status
		by, problem     string
		headline        string
	}{
		{name: "it works, with its own database", status: 200, body: good, answers: pack.OK, headline: "No problems found, but playback isn't tested."},
		{name: "it works, with another database", status: 200, body: good, env: url, answers: pack.OK, headline: "No problems found, but playback isn't tested."},
		{name: "it isn't ready", status: 503, answers: pack.Broken, problem: silent, headline: "Films on disk won't play. " + says},
		{name: "something else answers", status: 200, body: `{"status":"error","server_id":"x"}`, answers: pack.Broken, problem: silent, headline: "Films on disk won't play. " + says},
		{name: "it only converts films for another Silo", status: 200, body: `{"status":"ok","active_jobs":0}`, answers: pack.Unknown, headline: "No problems found, but playback isn't tested."},
		{name: "it stopped", status: 200, body: good, change: func(silo, _ m) { stop(silo) }, answers: engine.Blocked, by: "silo/running", problem: "silo/running: Silo stopped.", headline: "Films on disk won't play. Silo stopped."},
		{name: "its database stopped", status: 503, env: url, change: func(_, db m) { stop(db) }, answers: engine.Blocked, by: "db/running", problem: "db/running: PostgreSQL stopped.", headline: "Films on disk won't play. PostgreSQL stopped."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(n int) string { return fmt.Sprintf("127.44.%d.%d", i+1, n) }
			// Croft may make no other call. Silo's readiness call writes a file.
			port := fake(t, at(1), 0, false, fixed{"/api/v1/health": {tt.status, tt.body}}.serve(t))
			dp := quiet(t, at(2), 0)
			silo, db := box("silo", siloImage, "media", at(1), "SECRET_KEY="+rigSecret, strings.ReplaceAll(tt.env, "PORT", strconv.Itoa(dp))), box("db", postgresImage, "media", at(2))
			if tt.change != nil {
				tt.change(silo, db)
			}
			found, headline := world{ports: map[string]int{"silo": port, "postgresql": dp}, boxes: []m{silo, db}}.lookQuietly(t)
			if got := problems(found); got != tt.problem {
				t.Errorf("Croft reports %q, want %q", got, tt.problem)
			}
			if got := found["silo/answers"]; got.Status != tt.answers || got.BlockedBy != tt.by {
				t.Errorf("silo/answers is %s by %q (%s), want %s by %q", got.Status, got.BlockedBy, got.Say, tt.answers, tt.by)
			}
			if headline != tt.headline {
				t.Errorf("Croft says %q, want %q", headline, tt.headline)
			}
			if tt.env != "" && tt.problem == "" {
				expect(t, found[reach], pack.OK, "Silo can reach PostgreSQL.")
			}
		})
	}
}
