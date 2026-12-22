package packs_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	sonarrImage   = "lscr.io/linuxserver/sonarr:latest"
	postgresImage = "postgres:18-alpine"
)

// quiet accepts connections on ip and port and says nothing, as PostgreSQL does
// to somebody who sends nothing. It fails the test if somebody sends something.
func quiet(t *testing.T, ip string, port int) int {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			if n, _ := c.Read(make([]byte, 1)); n > 0 {
				t.Error("Croft sent something to the database")
			}
			_ = c.Close()
		}
	}()
	return l.Addr().(*net.TCPAddr).Port
}

// problems says what a report calls broken, in one line.
func problems(found map[string]engine.Result) string {
	var ids []string
	for id, r := range found {
		if r.Status == pack.Broken {
			ids = append(ids, id+": "+r.Say)
		}
	}
	slices.Sort(ids)
	return strings.Join(ids, ", ")
}

// An app without its database fails in many ways. Croft must name the database once.
func TestDatabase(t *testing.T) {
	const reach = "sonarr/reaches-database@db"
	health := func(status string) func(sonarr, db m) {
		return func(_, db m) { db["State"] = m{"Running": true, "Health": m{"Status": status}} }
	}
	stop := func(c m) { c["State"] = m{"Running": false, "FinishedAt": time.Now().Add(-time.Hour)} }
	tests := []struct {
		name string
		// deaf means that nothing listens where the database should be.
		deaf   bool
		change func(sonarr, db m)
		// problem is the only one. unknown is one result that Croft can't tell.
		problem, unknown string
		// answers is how Croft finds Sonarr itself, and by is what blocks it.
		answers pack.Status
		by      string
	}{
		{name: "it works", answers: pack.OK},
		{name: "it works, and its health test agrees", change: health("healthy"), answers: pack.OK},
		{name: "it stopped", change: func(_, db m) { stop(db) }, problem: "db/running: PostgreSQL stopped.", answers: engine.Blocked, by: "db/running"},
		{name: "it refuses connections", deaf: true, problem: "db/answers: PostgreSQL isn't working.", answers: engine.Blocked, by: "db/answers"},
		{name: "only its health test fails", change: health("unhealthy"), problem: "db/answers: PostgreSQL isn't working.", answers: engine.Blocked, by: "db/answers"},
		{name: "its health test hasn't passed yet", change: health("starting"), unknown: "db/answers", answers: pack.OK},
		{name: "it listens somewhere else", deaf: true, change: health("healthy"), unknown: "db/answers", answers: pack.OK},
		{
			name: "it just started", deaf: true, unknown: "db/answers", answers: pack.OK,
			change: func(_, db m) { db["State"] = m{"Running": true, "StartedAt": time.Now()} },
		},
		{
			name: "it stopped, so the app keeps restarting", problem: "db/running: PostgreSQL stopped.", answers: engine.Blocked, by: "db/running",
			change: func(sonarr, db m) {
				stop(db)
				sonarr["State"] = m{"Running": true, "Restarting": true, "ExitCode": 1}
			},
		},
		{
			name: "somebody stopped both", answers: engine.Blocked, by: "sonarr/running",
			change:  func(sonarr, db m) { stop(sonarr); stop(db) },
			problem: "db/running: PostgreSQL stopped., sonarr/running: Sonarr stopped.",
		},
		{
			name: "the app doesn't use it", answers: pack.OK, problem: "db/running: PostgreSQL stopped.",
			change: func(sonarr, db m) {
				stop(db)
				sonarr["Config"].(m)["Env"] = []string{"SONARR__AUTH__APIKEY=s", "SONARR__POSTGRES__HOST="}
			},
		},
		{
			name: "the app uses one on another machine", answers: pack.OK, problem: "db/running: PostgreSQL stopped.",
			change: func(sonarr, db m) {
				stop(db)
				sonarr["Config"].(m)["Env"] = []string{"SONARR__AUTH__APIKEY=s", "SONARR__POSTGRES__HOST=db.example.test"}
			},
		},
		{
			name: "they share no network", answers: engine.Blocked, by: reach, problem: reach + ": Sonarr can't reach PostgreSQL.",
			change: func(_, db m) {
				networks := db["NetworkSettings"].(m)["Networks"].(m)
				networks["other"] = networks["media"]
				delete(networks, "media")
			},
		},
		{
			name: "the app looks on the wrong port", answers: engine.Blocked, by: reach, problem: reach + ": Sonarr looks for PostgreSQL on the wrong port.",
			change: func(sonarr, _ m) {
				sonarr["Config"].(m)["Env"] = []string{"SONARR__AUTH__APIKEY=s", "SONARR__POSTGRES__HOST=db", "SONARR__POSTGRES__PORT=2"}
			},
		},
		{
			// Each needs the other here, and Croft must not wait forever.
			name: "it lives in the app's network", answers: engine.Blocked, by: "sonarr/running", problem: "sonarr/running: Sonarr stopped.",
			change: func(sonarr, db m) {
				stop(sonarr)
				db["HostConfig"], db["NetworkSettings"] = m{"NetworkMode": "container:id-sonarr"}, m{"Networks": m{}}
				sonarr["Config"].(m)["Env"] = append(sonarr["Config"].(m)["Env"].([]string), "SONARR__POSTGRES__HOST=localhost")
			},
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.8.%d.%d", i+1, app) }
			healthyApp := answers("s", arr("Sonarr", nil))
			sp := fake(t, at(1), 0, false, func(w http.ResponseWriter, r *http.Request) {
				if tt.answers == engine.Blocked && !strings.HasPrefix(tt.by, "sonarr/reaches") {
					w.WriteHeader(http.StatusInternalServerError) // It can't open its database.
					return
				}
				healthyApp(w, r)
			})
			dp := 3
			if !tt.deaf {
				dp = quiet(t, at(2), 0)
			}
			sonarr := box("sonarr", sonarrImage, "media", at(1), "SONARR__AUTH__APIKEY=s", "SONARR__POSTGRES__HOST=db", "SONARR__POSTGRES__PORT="+strconv.Itoa(dp))
			db := box("db", postgresImage, "media", at(2))
			if tt.change != nil {
				tt.change(sonarr, db)
			}
			found := world{ports: map[string]int{"sonarr": sp, "postgresql": dp}, boxes: []m{sonarr, db}}.look(t)
			if got := problems(found); got != tt.problem {
				t.Errorf("Croft reports %q, want %q", got, tt.problem)
			}
			if got := found["sonarr/answers"]; got.Status != tt.answers || got.BlockedBy != tt.by {
				t.Errorf("sonarr/answers is %s by %q, want %s by %q", got.Status, got.BlockedBy, tt.answers, tt.by)
			}
			for id, r := range found {
				if (r.Status == pack.Unknown) != (id == tt.unknown) {
					t.Errorf("%s is %s (%s)", id, r.Status, r.Say)
				}
			}
			if tt.answers == pack.OK && tt.problem == "" {
				expect(t, found[reach], pack.OK, "Sonarr can reach PostgreSQL.")
			}
		})
	}
}

// Only what the database is for can stop. Croft must not say more than that.
func TestDatabaseOnTheHomeScreen(t *testing.T) {
	for i, tt := range []struct {
		name, sonarr, radarr, want string
	}{
		{"Sonarr uses it", "db", "", "New episodes won't be found. PostgreSQL stopped."},
		{"Radarr uses it", "", "db", "New films won't be found. PostgreSQL stopped."},
		{"both use it", "db", "db", "New films and episodes won't be found. PostgreSQL stopped."},
		{"neither uses it", "", "", "PostgreSQL stopped."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.9.%d.%d", i+1, app) }
			sp := fake(t, at(1), 0, false, answers("s", arr("Sonarr", nil)))
			rp := fake(t, at(2), 0, false, answers("r", arr("Radarr", nil)))
			db := box("db", postgresImage, "media", at(3))
			db["State"] = m{"Running": false}
			w := world{ports: map[string]int{"sonarr": sp, "radarr": rp, "postgresql": 5432}, boxes: []m{
				box("sonarr", sonarrImage, "media", at(1), "SONARR__AUTH__APIKEY=s", "SONARR__POSTGRES__HOST="+tt.sonarr),
				box("radarr", radarrImage, "media", at(2), "RADARR__AUTH__APIKEY=r", "RADARR__POSTGRES__HOST="+tt.radarr),
				db,
			}}
			report, err := engine.Check(t.Context(), w.config(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(overview.Build(report, time.Now()).Headline, " "); got != tt.want {
				t.Errorf("Croft says %q, want %q", got, tt.want)
			}
		})
	}
}

// Croft can't copy a database, so it can't undo an update of an app that uses one.
func TestNoUpdateOfAnAppInADatabase(t *testing.T) {
	const login = "Host=db;Username=rig;Password=rig-only-database"
	tests := []struct {
		name, app, env string
		// file is what config.xml holds, by the place in it.
		file    map[string]string
		refuses bool
	}{
		{name: "Sonarr has a host", app: "sonarr", env: "SONARR__POSTGRES__HOST=db", refuses: true},
		{name: "Sonarr's file has a host", app: "sonarr", file: map[string]string{"Config/PostgresHost": "db"}, refuses: true},
		{name: "Radarr has a host", app: "radarr", env: "RADARR__POSTGRES__HOST=db", refuses: true},
		{name: "Radarr has a whole connection string", app: "radarr", env: "RADARR__POSTGRES__MAINDBCONNECTIONSTRING=" + login, refuses: true},
		{name: "Radarr's file has one", app: "radarr", file: map[string]string{"Config/PostgresMainDbConnectionString": login}, refuses: true},
		{name: "Radarr has only an empty one", app: "radarr", env: "RADARR__POSTGRES__MAINDBCONNECTIONSTRING= "},
		// This one says nothing about the films, and Radarr doesn't start with it alone.
		{name: "Radarr has one for its log", app: "radarr", env: "RADARR__POSTGRES__LOGDBCONNECTIONSTRING=" + login},
		{name: "Radarr has none", app: "radarr"},
		{name: "StremThru has the address of one", app: "stremthru", env: "STREMTHRU_DATABASE_URI=postgresql://rig:rig-only-database@db:5432/stremthru", refuses: true}, //nolint:gosec // It is made up.
		{name: "StremThru has none", app: "stremthru"},
		{name: "Comet has the address of one", app: "comet", env: "DATABASE_URL=rig:rig-only-database@db:5432/comet", refuses: true},
		{name: "Comet has none", app: "comet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := box("app", map[string]string{"sonarr": sonarrImage, "radarr": radarrImage, "stremthru": stremthruImage, "comet": cometImage}[tt.app], "media", "127.12.0.1", tt.env)
			b["Config"].(m)["Labels"] = m{"com.docker.compose.project": "media", "com.docker.compose.service": "app", "com.docker.compose.config-hash": "same", "com.docker.compose.project.config_files": "/srv/compose.yaml", "com.docker.compose.project.working_dir": "/srv"}
			cfg := world{boxes: []m{b}}.config(t)
			cfg.ReadKey = func(_ context.Context, _, _ string, source pack.KeySource) (string, appkey.State) {
				if text := tt.file[source.At]; text != "" {
					return text, appkey.Found
				}
				return "", appkey.Missing
			}
			const goesOn = "nothing refused it so far"
			hash := func(context.Context, docker.Compose) (string, error) { return "", errors.New(goesOn) }
			_, err := engine.PlanUpdate(t.Context(), cfg, hash, nil, "app", "/state/copies/app/1", nil)
			var no engine.Refusal
			if refused := errors.As(err, &no) && strings.Contains(err.Error(), "keeps its data in a database"); refused != tt.refuses || !refused && !strings.Contains(err.Error(), goesOn) {
				t.Errorf("got %v, want a refusal: %v", err, tt.refuses)
			}
			if strings.Contains(err.Error(), "rig-only") {
				t.Error("Croft shows the password")
			}
		})
	}
}
