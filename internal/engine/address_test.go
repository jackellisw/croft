package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

func TestHostIn(t *testing.T) {
	for text, want := range map[string]string{
		"db":                  "db 0",
		"db.example.test":     "db.example.test 0",
		"192.0.2.7":           "192.0.2.7 0",
		"db:5433":             "db 5433",
		"::1":                 "::1 0",
		"[::1]:5433":          "::1 5433",
		"tcp://db:5432":       "db 5432",
		"tcp://db":            "db 0",
		"sql://db/app":        "db 0",
		" sql://db:5433/app ": "db 5433",
		"sql://name:secret@db:5433/app?sslmode=disable": "db 5433",
		"sql://name:se%2Fcr%40et@db/app":                "db 0",
		"sql://name@db/app":                             "db 0",
		// What a person forgot to escape could be taken for a host, so Croft takes nothing.
		"sql://name:se/cret@db/app":      " 0",
		"sql://name:12/secret@db/app":    " 0",
		"sql://name:12#secret@db/app":    " 0",
		"sql://name:12?secret@db/app":    " 0",
		"sql://name:se@cret/x@db/app":    " 0",
		"sql://name:se@cret@db/app":      " 0",
		"sql://name:secret@/app?host=db": " 0",
		"sql://name:sec%ret@db/app":      " 0",
		"sql://a:secret@db:1,other:2/x":  " 0",
		"name:secret@db":                 " 0",
		"host=db password=secret":        " 0",
		"/run/secret.sock":               " 0",
		"unix:///run/secret.sock":        " 0",
		"${SECRET}":                      " 0",
		"":                               " 0",
	} {
		host, port := engine.HostIn(text)
		if got := fmt.Sprint(host, " ", port); got != want {
			t.Errorf("%q gives %q, want %q", text, got, want)
		}
	}
}

const gatePack = `
format: 1
id: gate
name: Gate
job: tunnel
recognise: {images: [test/gate]}
run: {ports: {control: 1}}
api: {port: control, port_in: [{flag: listen}, {env: GATE_AT}]}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: up, is: true}, ok: Gate answers., broken: Gate isn't answering.}
links:
  - {job: database, settings: {host: [{env: GATE_DATA}], usual_port: 5432}}
`

// An app can take its port from its command, and that command can hold a token.
func TestPortInTheCommand(t *testing.T) {
	const token = "do-not-show-this-token"
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"up":true}`)) }))
	t.Cleanup(app.Close)
	at, err := url.Parse(app.URL)
	if err != nil {
		t.Fatal(err)
	}
	const cantReach = "Croft can't reach Gate to ask."
	tests := []struct {
		name string
		args []string
		env  string
		want string
	}{
		{"a flag with a space", []string{"run", "--token", token, "--listen", "0.0.0.0:" + at.Port()}, "", "Gate answers."},
		{"a flag with an equals sign", []string{"run", "--listen=:" + at.Port(), "--token=" + token}, "", "Gate answers."},
		{"the flag wins over the variable", []string{"--listen", ":" + at.Port()}, "GATE_AT=:2", "Gate answers."},
		{"a variable with a whole address", nil, "GATE_AT=tcp://:" + at.Port() + "/path", "Gate answers."},
		{"a whole address without a path", nil, "GATE_AT=tcp://0.0.0.0:" + at.Port(), "Gate answers."},
		{"an address that isn't finished", []string{"--listen", "tcp://"}, "GATE_AT=:" + at.Port(), "Gate answers."},
		{"only its own container can ask", []string{"--listen", "127.0.0.1:" + at.Port(), "--token", token}, "", cantReach},
		{"a whole address that only its own container can ask", nil, "GATE_AT=tcp://localhost:" + at.Port() + "/", cantReach},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gate := onNetwork("gate", "media")
			gate["Args"] = tt.args
			gate["Config"].(map[string]any)["Env"] = []string{tt.env, "GATE_DATA=sql://name:" + token + "@elsewhere.example.test:5432/gate"}
			d := &stack{containers: []map[string]any{gate}}
			report, err := engine.Check(t.Context(), engine.Config{
				Packs: []pack.Pack{parse(t, gatePack)}, Docker: docker.New(d.serveDocker(t)),
				HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			all, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(all), tt.want) {
				t.Errorf("Croft doesn't say %q: %s", tt.want, all)
			}
			if strings.Contains(string(all), token) {
				t.Errorf("the token is in the report: %s", all)
			}
		})
	}
}

const wayInPack = `
format: 1
id: gate
name: Gate
job: tunnel
recognise: {images: [test/gate]}
run: {ports: {control: GATE}}
api: {port: control}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: up, is: true}, ok: Gate answers., broken: Gate isn't answering.}
links:
  - {job: reverse-proxy, call: info, each: rules, only: [{at: hostname, exists: true}], name: hostname, url: service, elsewhere: true}
`

const porterPack = `
format: 1
id: porter
name: Porter
job: reverse-proxy
recognise: {images: [test/porter]}
run: {ports: {api: CONTROL}}
api: {port: api}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: up, is: true}, ok: Porter answers., broken: Porter isn't answering.}
`

// A way in from outside leads to a reverse proxy, or straight to any other app.
func TestWaysIn(t *testing.T) {
	const film = "films.example.test"
	tests := []struct {
		name, service string
		apart         bool // Porter is on another network.
		deaf          bool // Nothing listens on the port that Gate uses.
		porter, stray string
	}{
		{name: "it works", service: "http://porter:80", porter: "ok Gate can reach Porter."},
		{name: "nothing listens there", service: "http://porter:81", deaf: true, porter: "broken Gate looks for Porter on the wrong port."},
		{name: "they share no network", service: "http://porter:80", apart: true, porter: "broken Gate can't reach Porter."},
		{name: "it leads back to Gate", service: "http://localhost:80", deaf: true, stray: "broken Gate looks for " + film + " inside its own container."},
		{name: "another app on the same network", service: "http://other:80"},
		{name: "another app on another network", service: "http://other:80", apart: true, stray: "broken Gate can't reach " + film + "."},
		{name: "another machine", service: "https://nas.example.test"},
		{name: "a fixed answer", service: "http_status:404"},
		{name: "a socket", service: "unix:/run/app.sock"},
		{name: "a word", service: "hello_world"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listen := func() string {
				app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					_, _ = fmt.Fprintf(w, `{"up":true,"rules":[{"hostname":%q,"service":%q},{"hostname":"","service":"http_status:404"}]}`, film, tt.service)
				}))
				t.Cleanup(app.Close)
				at, err := url.Parse(app.URL)
				if err != nil {
					t.Fatal(err)
				}
				return at.Port()
			}
			gate, porter := listen(), listen()
			network := "media"
			if tt.apart {
				network = "apart"
			}
			d := &stack{containers: []map[string]any{onNetwork("gate", "media"), onNetwork("porter", network), onNetwork("other", network)}}
			report, err := engine.Check(t.Context(), engine.Config{
				Packs:  []pack.Pack{parse(t, strings.ReplaceAll(wayInPack, "GATE", gate)), parse(t, strings.ReplaceAll(porterPack, "CONTROL", porter))},
				Docker: docker.New(d.serveDocker(t)), HostMounts: noMounts,
				Dial: func(_ context.Context, _ string) error {
					if tt.deaf {
						return errors.New("refused")
					}
					return nil
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, r := range report.Results {
				got[r.ID] = brief(r)
				// Porter's own port is for whoever runs it, so nobody may lead visitors there.
				if out, _ := json.Marshal(r); strings.HasPrefix(r.ID, "gate/reaches") && (r.Fix != nil && strings.Contains(r.Fix.Say, porter) || strings.Contains(string(out), "normally uses")) {
					t.Errorf("Croft sends visitors to Porter's API: %s", out)
				}
			}
			if got["gate/reaches-reverse-proxy@porter"] != tt.porter || got["gate/reaches-reverse-proxy"] != tt.stray {
				t.Errorf("got %q and %q, want %q and %q", got["gate/reaches-reverse-proxy@porter"], got["gate/reaches-reverse-proxy"], tt.porter, tt.stray)
			}
		})
	}
}
