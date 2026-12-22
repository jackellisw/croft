package packs_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	tautulliImage = "ghcr.io/tautulli/tautulli:latest"
	traefikImage  = "traefik:v3.8"
)

// tautulli answers like the real one. Only its API wants a key.
func tautulli(t *testing.T, connected, server string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/status":
			_, _ = w.Write([]byte(`{"result":"success","message":"Ok"}`))
		case r.URL.Path == "/server_status":
			_, _ = fmt.Fprintf(w, `{"result":"success","connected":%s}`, connected)
		case r.URL.RequestURI() != "/api/v2?cmd=get_server_info":
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
		case r.Header.Get("X-Api-Key") != "t":
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"response":{"result":"error","message":"Invalid apikey","data":{}}}`))
		default:
			_, _ = fmt.Fprintf(w, `{"response":{"result":"success","message":null,"data":%s}}`, server)
		}
	}
}

func TestTautulli(t *testing.T) {
	const reach, connected = "tautulli/reaches-media-server@plex", "tautulli/connected"
	tests := []struct {
		name, connected, host, id string
		ssl                       int
		change                    func(tautulli, plex m)
		// want says how the link to Plex and the connection are. A link that Croft says nothing about is empty.
		reach, status pack.Status
		by, problem   string
	}{
		{name: "it works", connected: "true", host: "plex", id: "x", reach: pack.OK, status: pack.OK},
		{name: "Plex refuses it", connected: "false", host: "plex", id: "x", reach: pack.OK, status: pack.Broken, problem: "tautulli/connected: Tautulli isn't connected to Plex, so it records nothing."},
		{name: "nobody has set it up", connected: "null", host: "127.0.0.1", status: pack.Broken, problem: "tautulli/connected: Tautulli isn't connected to Plex, so it records nothing."},
		{
			name: "Plex stopped", connected: "false", host: "plex", id: "x", reach: engine.Blocked, status: engine.Blocked, by: "plex/running", problem: "plex/running: Plex stopped.",
			change: func(_, plex m) { plex["State"] = m{"Running": false} },
		},
		{
			// Docker forgets the address of a stopped container, unless its owner chose it.
			name: "Plex stopped, and Tautulli has its fixed address", connected: "false", host: "192.0.2.3", id: "x", reach: engine.Blocked, status: engine.Blocked, by: "plex/running", problem: "plex/running: Plex stopped.",
			change: func(_, plex m) {
				plex["State"] = m{"Running": false}
				plex["NetworkSettings"].(m)["Networks"].(m)["media"] = m{"IPAddress": "", "IPAMConfig": m{"IPv4Address": "192.0.2.3"}, "DNSNames": []string{"plex"}}
			},
		},
		{name: "Plex is on another machine", connected: "true", host: "192.0.2.7", id: "x", status: pack.OK},
		{name: "it uses HTTPS, maybe at another address", connected: "true", host: "127.0.0.1", id: "x", ssl: 1, status: pack.OK},
		{
			name: "it can't see Plex's network", connected: "false", host: "plex", id: "x", reach: pack.Broken, status: engine.Blocked, by: reach, problem: reach + ": Tautulli can't reach Plex.",
			change: func(tautulli, _ m) {
				networks := tautulli["NetworkSettings"].(m)["Networks"].(m)
				networks["other"] = networks["media"]
				delete(networks, "media")
			},
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.10.%d.%d", i+1, app) }
			pp := fake(t, at(1), 0, false, plex(t, nil))
			tp := fake(t, at(2), 0, false, tautulli(t, tt.connected, fmt.Sprintf(`{"pms_name":"Home","pms_ip":%q,"pms_port":%d,"pms_ssl":%d,"pms_identifier":%q}`, tt.host, pp, tt.ssl, tt.id)))
			watcher, server := box("tautulli", tautulliImage, "media", at(2), "TAUTULLI_API_KEY=t"), box("plex", plexImage, "media", at(1))
			if tt.change != nil {
				tt.change(watcher, server)
			}
			found := world{ports: map[string]int{"plex": pp, "tautulli": tp}, boxes: []m{watcher, server}}.look(t)
			expect(t, found["tautulli/answers"], pack.OK, "Tautulli answers.")
			if got := found[reach].Status; got != tt.reach {
				t.Errorf("%s is %q, want %q", reach, got, tt.reach)
			}
			if got := found[connected]; got.Status != tt.status || got.BlockedBy != tt.by {
				t.Errorf("%s is %s by %q, want %s by %q", connected, got.Status, got.BlockedBy, tt.status, tt.by)
			}
			for _, id := range []string{"tautulli/answers", "tautulli/reaches-media-server", reach, connected} {
				if r := found[id]; r.Status == pack.Broken && id+": "+r.Say != tt.problem {
					t.Errorf("%s: %s, want only %q", id, r.Say, tt.problem)
				}
			}
			if got := problems(map[string]engine.Result{"plex/running": found["plex/running"]}); got != "" && got != tt.problem {
				t.Errorf("got %q, want %q", got, tt.problem)
			}
		})
	}
}

func TestTraefik(t *testing.T) {
	const (
		// These are what Traefik v3.8.3 gives for a name that leads nowhere.
		noService  = `[{"entryPoints":["web"],"service":"gone","rule":"PathPrefix(` + "`/`" + `)","status":"disabled","using":["web"],"error":["the service \"gone@file\" does not exist"],"name":"films@file","provider":"file"}]`
		badService = `[{"status":"disabled","error":["first reason","second reason"],"name":"films@docker","provider":"docker"}]`
		version    = `{"Version":"3.8.3","Codename":"rig","startDate":"2026-12-22T00:00:00Z"}`
		unclear    = "Croft can't tell whether Traefik works, because its API doesn't answer."
	)
	serve := func(services, routers string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			body, ok := map[string]string{"/api/version": version, "/api/http/services?status=disabled": services, "/api/http/routers?status=disabled": routers}[r.URL.RequestURI()]
			if !ok {
				t.Errorf("Croft sent %s %s", r.Method, r.URL)
			}
			_, _ = w.Write([]byte(body))
		}
	}
	refuse := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	type want struct {
		status pack.Status
		say    string
	}
	tests := []struct {
		name                       string
		serve                      http.HandlerFunc // nil when nothing listens
		answers, services, routers want
	}{
		{"it works", serve("[]", "[]"), want{pack.OK, "Traefik answers."}, want{pack.OK, "Traefik reports no errors in its HTTP services."}, want{pack.OK, "Traefik reports no errors in its HTTP routers."}},
		{
			"a router leads nowhere", serve("[]", noService), want{pack.OK, ""}, want{pack.OK, ""},
			want{pack.Broken, `Traefik can't use its router films@file: the service "gone@file" does not exist.`},
		},
		{
			"a service is wrong, and its router with it", serve(badService, noService), want{pack.OK, ""},
			want{pack.Broken, "Traefik can't use its service films@docker: first reason, second reason."}, want{engine.Blocked, ""},
		},
		{"its API is off", nil, want{pack.Unknown, unclear}, want{pack.Unknown, ""}, want{pack.Unknown, ""}},
		{"only its ping is on", refuse(http.StatusNotFound), want{pack.Unknown, unclear}, want{pack.Unknown, ""}, want{pack.Unknown, ""}},
		{"its API wants a login", refuse(http.StatusUnauthorized), want{pack.Unknown, "Traefik refused to answer Croft."}, want{pack.Unknown, ""}, want{pack.Unknown, ""}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ip, port := fmt.Sprintf("127.11.%d.1", i+1), 3
			if tt.serve != nil {
				port = fake(t, ip, 0, false, tt.serve)
			}
			found := world{ports: map[string]int{"traefik": port}, boxes: []m{box("proxy", traefikImage, "media", ip)}}.look(t)
			expect(t, found["proxy/answers"], tt.answers.status, tt.answers.say)
			expect(t, found["proxy/services"], tt.services.status, tt.services.say)
			expect(t, found["proxy/routers"], tt.routers.status, tt.routers.say)
			if found["proxy/answers"].Status == pack.Unknown && tt.serve == nil && found["proxy/answers"].Fix == nil {
				t.Error("Croft doesn't say how to switch the API on")
			}
		})
	}
}
