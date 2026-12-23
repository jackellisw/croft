package packs_test

import (
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const (
	watchstateImage = "ghcr.io/arabcoders/watchstate:v1.11.3"
	watchstateKey   = "ws-secret"
	jellyfinToken   = "jellyfin-secret"
)

// A copying is a WatchState with two servers, and what it says. PORT in it is the
// port of Jellyfin. A status in front of an answer replaces 200.
type copying map[string]string

// server is one entry in WatchState's list. Its dates are what WatchState would send.
func server(name, kind, url, imports, exports string) string {
	return fmt.Sprintf(`{"name":%q,"type":%q,"url":%q,"token":%q,"user":"u1","uuid":"x","import":%s,"export":%s,"urls":{"webhook":"/v1/api/webhook"}}`, name, kind, url, jellyfinToken, imports, exports)
}

func hoursAgo(n int) string {
	return time.Now().Add(-time.Duration(n) * time.Hour).Format(time.RFC3339)
}

func on(date string) string { return `{"enabled":true,"lastSync":` + date + `}` }

const (
	off       = `{"enabled":false,"lastSync":null}`
	home      = "http://jellyfin:PORT"
	elsewhere = "http://192.0.2.60:8096"
)

func job(name string, enabled bool, run string) string {
	return fmt.Sprintf(`{"name":%q,"enabled":%t,"timer":"0 * * * *","prev_run":null,"prev_run_event_id":%s}`, name, enabled, run)
}

func jobs(all ...string) string {
	return `{"tasks":[` + strings.Join(all, ",") + `,` + job("backup", true, `"b9"`) + `],"queued":[]}`
}

// watchstate copies from Jellyfin to an Emby on another machine.
func watchstate(over copying) copying {
	recent := `"` + hoursAgo(1) + `"`
	a := copying{
		"/v1/api/system/healthcheck":    `{"status":"ok","message":"System is healthy"}`,
		"/v1/api/system/auth/has_user":  `{"oidc_available":false}`,
		"/v1/api/backends":              "[" + server("jellyfin", "jellyfin", home, on(recent), off) + "," + server("emby", "emby", elsewhere, off, on(recent)) + "]",
		"/v1/api/backend/jellyfin/info": `{"type":"jellyfin","name":"Home","version":"12.4.0","identifier":"x","platform":"Linux"}`,
		"/v1/api/backend/emby/info":     `{"type":"emby","name":"Spare","version":"4.10.0.40","identifier":"y","platform":"Linux"}`,
		"/v1/api/tasks":                 jobs(job("import", true, `"i1"`), job("export", true, `"e1"`)),
		"/v1/api/system/events/i1":      `{"id":"i1","status":2,"logs":["fine"]}`,
		"/v1/api/system/events/e1":      `{"id":"e1","status":2,"logs":["fine"]}`,
	}
	for path, answer := range over {
		a[path] = answer
	}
	return a
}

// answer is WatchState. It fails the test for any call that isn't a plain look.
func (c copying) answer(t *testing.T, port int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		said, ok := c[r.URL.Path]
		if !ok || r.Method != http.MethodGet || r.URL.RawQuery != "" {
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		key := r.Header.Get("X-APIKEY")
		switch open := strings.HasPrefix(r.URL.Path, "/v1/api/system/auth/") || strings.HasSuffix(r.URL.Path, "/healthcheck"); {
		case open && key != "":
			t.Errorf("Croft sent a key to %s, which needs none", r.URL.Path)
		case !open && key == "":
			w.WriteHeader(http.StatusBadRequest)
			return
		case !open && key != watchstateKey:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if status, rest, ok := strings.Cut(said, " "); ok && len(status) == 3 {
			code := 0
			_, _ = fmt.Sscan(status, &code)
			w.WriteHeader(code)
			said = rest
		}
		_, _ = io.WriteString(w, strings.ReplaceAll(said, "PORT", fmt.Sprint(port)))
	}
}

func theJellyfin() []helped {
	return []helped{{"jellyfin", "ghcr.io/linuxserver/jellyfin:latest", "", answers("", map[string]string{
		"/System/Info/Public": `{"Id":"x","ServerName":"Home","ProductName":"Jellyfin Server","Version":"12.4.0","StartupWizardCompleted":true}`,
	})}}
}

func TestWatchState(t *testing.T) {
	recent, old := `"`+hoursAgo(1)+`"`, `"`+hoursAgo(72)+`"`
	servers := func(all ...string) copying { return copying{"/v1/api/backends": "[" + strings.Join(all, ",") + "]"} }
	refused := `500 {"error":{"code":500,"message":"Request returned HTTP 401. token=` + jellyfinToken + `"}}`
	type saying struct {
		status pack.Status
		say    string
	}
	fine := map[string]saying{
		"answers":                          {pack.OK, "WatchState answers."},
		"set-up":                           {pack.OK, "WatchState has a login."},
		"servers":                          {pack.OK, "WatchState has media servers."},
		"reaches-jellyfin-server@jellyfin": {pack.OK, "WatchState can reach Jellyfin."},
		"server-answers":                   {pack.OK, "WatchState's media servers answer it and accept its tokens."},
		"reads":                            {pack.OK, "WatchState read the watch history of its servers in the last two days."},
		"writes":                           {pack.OK, "WatchState has copied to its servers at least once. It doesn't say when it last did."},
		"jobs":                             {pack.OK, "WatchState has an import and an export job."},
		"last-run":                         {pack.OK, "WatchState's last import and export finished."},
	}
	for i, tt := range []struct {
		name   string
		key    string
		over   copying
		change func(map[string]m)
		want   map[string]saying
		notes  []string
	}{
		{"all is well", watchstateKey, nil, nil, fine, nil},
		{"WatchState stopped", watchstateKey, nil, stops("watchstate"), map[string]saying{
			"running": {pack.Broken, "WatchState stopped."}, "answers": {engine.Blocked, ""}, "reads": {engine.Blocked, ""}, "last-run": {engine.Blocked, ""},
		}, nil},
		{"Croft has no key", "", nil, nil, map[string]saying{
			"answers": {pack.OK, ""}, "set-up": {pack.OK, ""}, "servers": {pack.Unknown, "Croft needs a key for WatchState."},
			"reads": {pack.Unknown, ""}, "writes": {pack.Unknown, ""}, "last-run": {pack.Unknown, ""}, "jobs": {pack.Unknown, ""},
		}, nil},
		{"Croft has an old key", "old", nil, nil, map[string]saying{
			"servers": {pack.Unknown, "WatchState didn't accept Croft's key."}, "reads": {pack.Unknown, ""},
		}, nil},
		{"nobody has made the login", watchstateKey, copying{"/v1/api/system/auth/has_user": "204 "}, nil, map[string]saying{
			"answers": {pack.OK, ""}, "set-up": {pack.Broken, "Nobody has made the login for WatchState."}, "reads": {pack.OK, ""},
		}, nil},
		{"it lets the whole house in", watchstateKey, copying{"/v1/api/system/auth/has_user": `{"auto_login":true,"token":"` + jellyfinToken + `","oidc_available":true}`}, nil, fine, nil},
		{"it knows no server", watchstateKey, servers(), nil, map[string]saying{
			"servers": {pack.Broken, "WatchState has no media servers, so it copies nothing."}, "reads": {engine.Blocked, ""}, "writes": {engine.Blocked, ""},
		}, nil},
		{"Jellyfin stopped", watchstateKey, copying{"/v1/api/backend/jellyfin/info": refused}, stops("jellyfin"), map[string]saying{
			"server-answers": {engine.Blocked, ""}, "reads": {engine.Blocked, ""}, "writes": {engine.Blocked, ""},
		}, nil},
		{"Jellyfin refuses its token", watchstateKey, copying{"/v1/api/backend/jellyfin/info": refused}, nil, map[string]saying{
			"reaches-jellyfin-server@jellyfin": {pack.OK, ""},
			"server-answers":                   {pack.Broken, "WatchState can't use jellyfin. Its token or address may be wrong."},
			"reads":                            {engine.Blocked, ""}, "writes": {engine.Blocked, ""},
		}, nil},
		{"the second server refuses its token", watchstateKey, copying{"/v1/api/backend/emby/info": refused}, nil, map[string]saying{
			"server-answers": {pack.Broken, "WatchState can't use emby. Its token or address may be wrong."},
		}, nil},
		{"it doesn't say how a server is", watchstateKey, copying{"/v1/api/backend/emby/info": "404 {}"}, nil, map[string]saying{
			"server-answers": {pack.Unknown, "Croft didn't get an answer from WatchState."},
		}, nil},
		{"it never read from Jellyfin", watchstateKey, servers(server("jellyfin", "jellyfin", home, on("null"), off), server("emby", "emby", elsewhere, off, on("null"))), nil, map[string]saying{
			"reads":  {pack.Broken, "WatchState hasn't read the watch history of jellyfin in two days."},
			"writes": {pack.Broken, "WatchState has never copied history to emby."},
		}, nil},
		{"it stopped reading from Jellyfin", watchstateKey, servers(server("jellyfin", "jellyfin", home, on(old), off), server("emby", "emby", elsewhere, off, on(old))), nil, map[string]saying{
			"reads": {pack.Broken, "WatchState hasn't read the watch history of jellyfin in two days."},
			// Nobody may have watched anything, so an old date here is no fault.
			"writes": {pack.OK, ""},
		}, nil},
		{"it reads and writes nothing", watchstateKey, servers(server("jellyfin", "jellyfin", home, off, off), server("emby", "emby", elsewhere, off, off)), nil, map[string]saying{
			"reads":  {pack.Broken, "WatchState reads from none of its servers, so it copies nothing."},
			"writes": {pack.Broken, "WatchState writes to none of its servers, so it copies nothing."},
		}, nil},
		{"Croft has just connected Jellyfin", watchstateKey, servers(server("jellyfin", "jellyfin", home, on(recent), off)), nil, map[string]saying{
			"reads": {pack.OK, ""}, "writes": {pack.Broken, "WatchState writes to none of its servers, so it copies nothing."},
		}, nil},
		{"the jobs are off and never ran", watchstateKey, copying{"/v1/api/tasks": jobs(job("import", false, "null"), job("export", false, "null"))}, nil, map[string]saying{
			"jobs": {pack.OK, ""}, "last-run": {pack.Unknown, "WatchState's copy jobs haven't run yet."},
		}, []string{"The import job is off, so it doesn't run by itself.", "The export job is off, so it doesn't run by itself."}},
		{"the last export failed", watchstateKey, copying{"/v1/api/system/events/e1": `{"id":"e1","status":3,"logs":["token=` + jellyfinToken + `"]}`}, nil, map[string]saying{
			"last-run": {pack.Broken, "WatchState's last export failed."},
		}, nil},
		{"the last run is gone from its list", watchstateKey, copying{"/v1/api/system/events/e1": `404 {"error":{"code":404,"message":"Item does not exists"}}`}, nil, map[string]saying{
			"last-run": {pack.Unknown, "Croft didn't get an answer from WatchState."},
		}, nil},
		{"another app answers", watchstateKey, copying{"/v1/api/system/healthcheck": `{"up":true}`}, nil, map[string]saying{"answers": {pack.Unknown, ""}}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			found := helping(t, 100+i, "watchstate", watchstateImage, tt.key, theJellyfin(), func(ports map[string]int) http.HandlerFunc {
				return watchstate(tt.over).answer(t, ports["jellyfin"])
			}, tt.change)
			for id, want := range tt.want {
				expect(t, found["watchstate/"+id], want.status, want.say)
			}
			if got := found["watchstate/jobs"].Notes; !slices.Equal(got, tt.notes) {
				t.Errorf("its notes are %q, want %q", got, tt.notes)
			}
			noSecrets(t, found, watchstateKey, jellyfinToken)
		})
	}
}

// Croft makes a login for all but Plex, which has no key before a person signs in. So a
// new stack connects WatchState to the others first, and only reads from them.
func TestNewStackWithWatchState(t *testing.T) {
	s, _ := readerStack(t, "jellyfin, emby, plex, watchstate")
	known, err := packs.Known()
	if err != nil {
		t.Fatal(err)
	}
	work := func() setup.Work {
		t.Helper()
		work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
		if err != nil {
			t.Fatal(err)
		}
		return work
	}
	asked := func(w setup.Work) (all []engine.Entry) {
		for _, step := range w.Steps {
			if step.Claim != nil {
				break // What comes now waits for the sign-in.
			}
			if step.Entry != nil {
				all = append(all, *step.Entry)
			}
		}
		return all
	}
	says := func(w setup.Work, start string) {
		t.Helper()
		if !slices.ContainsFunc(w.Finish, func(line string) bool {
			return strings.HasPrefix(line, start) && strings.Contains(line, "replaces what that one has")
		}) {
			t.Errorf("Croft doesn't say %q: %q", start, w.Finish)
		}
	}
	untyped := work()
	if got := asked(untyped); len(got) != 0 {
		t.Errorf("Croft would add %+v", got)
	}
	says(untyped, "Open WatchState at http://localhost:8080 to make your login")

	if err := s.Take(map[string]string{"login.name": "sam", "login.password": "long enough"}, known); err != nil {
		t.Fatal(err)
	}
	typed := work()
	signIn := slices.IndexFunc(typed.Steps, func(step engine.Step) bool { return step.Claim != nil })
	if last := typed.Steps[signIn+1:]; signIn < 0 || !slices.ContainsFunc(last, func(step engine.Step) bool {
		return step.Entry.App == "WatchState" && step.Entry.KeyOf == "croft-plex" && slices.Equal(step.Entry.Needs, []string{"croft-plex"})
	}) || slices.ContainsFunc(last, func(step engine.Step) bool { return !slices.Contains(step.Entry.Needs, "croft-plex") }) {
		t.Errorf("after the sign-in at Plex come %+v", last)
	}
	var got, later []engine.Entry
	for _, e := range asked(typed) {
		switch {
		case e.App == "WatchState" && e.Look == nil:
			got = append(got, e)
		case e.App == "WatchState":
			later = append(later, e)
		}
	}
	if len(got) != 1 || got[0].Post != "/v1/api/system/auth/signup" || string(got[0].Body) != `{"password":"{typed login.password}","username":"sam"}` || !got[0].Blank {
		t.Errorf("Croft would add %+v", got)
	}
	says(typed, "WatchState copies nothing yet. Choose at http://localhost:8080 which server it may change")
	compose := composeOf(t, typed)
	if part := compose[strings.Index(compose, "\n  watchstate:"):]; !strings.Contains(part, `user: 1000:1000`) || !strings.Contains(part, `"127.0.0.1:8080:8080"`) || strings.Contains(part, ":/data") {
		t.Errorf("Croft writes %s", part)
	}

	var sent []string
	for _, e := range later {
		sent = append(sent, e.Look.Post+" "+string(e.Look.Body)+" "+string(e.Body))
		if e.Delete != "/v1/api/backend/{name}" {
			t.Errorf("Croft would add %+v", e)
		}
	}
	slices.Sort(sent)
	var want []string
	for _, p := range []struct {
		id   string
		port int
	}{{"emby", 8096}, {"jellyfin", 8096}} {
		want = append(want, fmt.Sprintf(`/v1/api/backends/users/%s {"token":"{peer.key}","url":"http://%[1]s:%d"} {"export":{"enabled":false},"import":{"enabled":true},"name":"%[1]s","token":"{peer.key}","type":"%[1]s","url":"http://%[1]s:%[2]d","user":"{found id}"}`, p.id, p.port))
	}
	if !slices.Equal(sent, want) {
		t.Errorf("Croft would send\n%s\nwant\n%s", strings.Join(sent, "\n"), strings.Join(want, "\n"))
	}
}

// WatchState numbers people in its own way, and an owner who is switched off is no use.
func TestWatchStateFindsTheOwner(t *testing.T) {
	s, _ := readerStack(t, "jellyfin, watchstate")
	if err := s.Take(map[string]string{"login.name": "sam", "login.password": "long enough"}, nil); err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(work.Steps, func(step engine.Step) bool { return step.Entry != nil && step.Entry.Look != nil })
	if at < 0 {
		t.Fatal("Croft wouldn't connect the two")
	}
	person := func(id string, admin, disabled bool) any {
		return map[string]any{"id": id, "name": id, "admin": admin, "hidden": false, "disabled": disabled}
	}
	got, err := work.Steps[at].Entry.Pick([]any{person("kid", false, false), person("old", true, true), person("sam", true, false)})
	if err != nil {
		t.Fatal(err)
	}
	if id := got.(map[string]any)["id"]; id != "sam" {
		t.Errorf("Croft picks %v", id)
	}
}
