package packs_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	byparrImage   = "ghcr.io/thephaseless/byparr:latest"
	prowlarrImage = "lscr.io/linuxserver/prowlarr:latest"
)

// byparr answers the only call that Croft may send. Byparr's own /health opens a
// website in a browser, so Croft must never ask for it.
func byparr(t *testing.T) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/openapi.json" {
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
		}
		_, _ = w.Write([]byte(`{"openapi":"3.1.0","info":{"title":"FastAPI","version":"0.1.0"},"paths":{"/health":{"get":{}},"/v1":{"post":{}}}}`))
	}
}

func TestSolverBehindProwlarr(t *testing.T) {
	const (
		link    = "prowlarr/reaches-challenge-solver"
		reach   = link + "@byparr"
		proxies = "prowlarr/proxies"
		stale   = "All indexer proxies are unavailable due to failures. This can be up to six hours old."
		failed  = `{"source":"IndexerProxyStatusCheck","type":"error","message":"All indexer proxies are unavailable due to failures"}`
	)
	tests := []struct {
		name, host, tags, health string
		change                   func(prowlarr, byparr m)
		// reach is what Croft says about the link. It is empty if Croft says nothing.
		reach, proxies pack.Status
		// problem is the only one, by ID.
		problem string
		// note is what Prowlarr says about its proxies.
		note string
	}{
		{name: "it works", host: "http://byparr:PORT/", tags: "[1]", reach: pack.OK, proxies: pack.OK},
		{name: "Prowlarr's own test failed", host: "http://byparr:PORT/", tags: "[1]", health: failed, reach: pack.OK, proxies: pack.OK, note: stale},
		{name: "no indexer can use it", host: "http://localhost:1/", tags: "[]", proxies: pack.OK},
		{name: "it is on another machine", host: "http://192.0.2.9:1", tags: "[1]", proxies: pack.OK},
		{
			// Prowlarr suggests localhost. The port is one that no real app uses, because
			// Croft connects to it.
			name: "Prowlarr looks in its own container", host: "http://localhost:1/", tags: "[1]", health: failed,
			proxies: engine.Blocked, problem: link + ": Prowlarr looks for Solver inside its own container.",
		},
		{
			name: "the port is wrong", host: "http://byparr:1/", tags: "[1]", health: failed,
			reach: pack.Broken, proxies: engine.Blocked, problem: reach + ": Prowlarr looks for Byparr on the wrong port.",
		},
		{
			name: "they share no network", host: "http://byparr:PORT/", tags: "[1]", health: failed,
			change: func(_, byparr m) {
				networks := byparr["NetworkSettings"].(m)["Networks"].(m)
				networks["other"] = networks["media"]
				delete(networks, "media")
			},
			reach: pack.Broken, proxies: engine.Blocked, problem: reach + ": Prowlarr can't reach Byparr.",
		},
		{
			name: "Byparr stopped", host: "http://byparr:PORT/", tags: "[1]", health: failed,
			change: func(_, byparr m) { byparr["State"] = m{"Running": false} },
			reach:  engine.Blocked, proxies: engine.Blocked, problem: "byparr/running: Byparr stopped.",
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.12.%d.%d", i+1, app) }
			bp := fake(t, at(1), 0, false, byparr(t))
			host := strings.ReplaceAll(tt.host, "PORT", fmt.Sprint(bp))
			pp := fake(t, at(2), 0, false, answers("", map[string]string{
				"/api/v1/system/status": `{"appName":"Prowlarr"}`, "/api/v1/indexer": `[{"enable":true}]`,
				"/api/v1/applications": "[]", "/api/v1/health": "[" + tt.health + "]",
				"/api/v1/indexerproxy": fmt.Sprintf(`[{"name":"Other","implementation":"Http","tags":[2],"fields":[{"name":"host","value":"proxy.example"}]},
					{"name":"Solver","implementation":"FlareSolverr","tags":%s,"fields":[{"name":"host","value":%q},{"name":"requestTimeout","value":60}]}]`, tt.tags, host),
			}))
			prowlarr, solver := box("prowlarr", prowlarrImage, "media", at(2)), box("byparr", byparrImage, "media", at(1), fmt.Sprintf("PORT=%d", bp))
			if tt.change != nil {
				tt.change(prowlarr, solver)
			}
			found := world{ports: map[string]int{"prowlarr": pp}, boxes: []m{prowlarr, solver}}.look(t)
			if got := found[reach].Status; got != tt.reach {
				t.Errorf("%s is %q, want %q", reach, got, tt.reach)
			}
			if got := found[proxies]; got.Status != tt.proxies || strings.Join(got.Notes, " ") != tt.note {
				t.Errorf("%s is %s with the note %q, want %s with %q", proxies, got.Status, got.Notes, tt.proxies, tt.note)
			}
			problem := ""
			for id, r := range found {
				if r.Status == pack.Broken {
					problem += id + ": " + r.Say
				}
			}
			if problem != tt.problem {
				t.Errorf("got the problems %q, want %q", problem, tt.problem)
			}
		})
	}
}

func TestSolverDoesNotAnswer(t *testing.T) {
	found := world{ports: map[string]int{"byparr": 1}, boxes: []m{box("byparr", byparrImage, "media", "127.12.99.1")}}.look(t)
	expect(t, found["byparr/answers"], pack.Broken, "Byparr isn't answering.")
}
