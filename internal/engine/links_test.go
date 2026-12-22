package engine_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const askerPack = `
format: 1
id: asker
name: Asker
job: film-manager
recognise: {images: [test/asker]}
run:
  image: example.org/test/asker
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
api: {port: web, header: X-Key, value: "{key}", ask: Paste a key.}
calls:
  info: {get: /info, effect: none}
  clients: {get: /clients, effect: none}
  save-client: {put: "/clients/{id}", effect: change, why: Changes a client.}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: Asker answers., broken: Asker isn't answering.}
  - {id: complains, after: [reaches-download-client], call: info, must: {at: happy, is: true}, ok: Asker is happy., broken: Asker complains.}
links:
  - {job: download-client, call: clients, each: ., only: [{at: on, is: true}], name: name, HOW, key: key, save: {call: save-client, without: [id]}}
`

const fetcherPack = `
format: 1
id: fetcher
name: Fetcher
job: download-client
source: usenet-downloaded
recognise: {images: [test/fetcher]}
run:
  image: example.org/test/fetcher
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
api: {port: web, header: X-Key, value: "{key}", key: [{env: FETCHER_KEY}]}
calls: {info: {get: /info, effect: none}}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: Fetcher answers., broken: Fetcher isn't answering.}
`

func fetcherPackAt(port string) string { return strings.ReplaceAll(fetcherPack, "PORT", port) }

func noMounts() ([]mounts.Entry, error) { return nil, nil }

// A pair is an app that asks and an app that fetches, on one Docker network.
type pair struct {
	// client is the entry in the asker's settings. PORT is the fetcher's port.
	client  string
	byURL   bool
	happy   bool
	asker   map[string]any
	fetcher map[string]any
	extra   []map[string]any
	silent  bool // the fetcher doesn't answer
	deaf    bool // no port accepts a connection
	// forApps means that the fetcher has another key for the apps that use it.
	forApps bool
}

func onNetwork(name, network string) map[string]any {
	c := container(name, "test/"+name, nil, "")
	c["HostConfig"] = map[string]any{"NetworkMode": network}
	c["NetworkSettings"] = map[string]any{"Networks": map[string]any{network: map[string]any{"IPAddress": "127.0.0.1", "Aliases": []string{name + "-alias"}}}}
	c["Config"].(map[string]any)["Env"] = []string{"FETCHER_KEY=right"}
	return c
}

func (p *pair) check(t *testing.T) map[string]engine.Result {
	t.Helper()
	report, err := engine.Check(t.Context(), p.config(t))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]engine.Result{}
	for _, r := range report.Results {
		found[r.ID] = r
	}
	return found
}

func (p *pair) config(t *testing.T) engine.Config {
	t.Helper()
	happy := &stack{answers: map[string]string{}, key: "right"}
	fetcher := &stack{answers: map[string]string{"/info": `{"name":"fetcher"}`}, noApp: p.silent}
	fetcherPort := fetcher.serveApp(t)
	happy.answers["/info"] = fmt.Sprintf(`{"name":"asker","happy":%v}`, p.happy)
	happy.answers["/clients"] = `[{"name":"Off","on":false,"host":"nowhere","port":1},` + strings.ReplaceAll(p.client, "PORT", fetcherPort) + `]`
	asks := strings.ReplaceAll(askerPack, "PORT", happy.serveApp(t))
	if ports, ok := p.fetcher["NetworkSettings"].(map[string]any); ok && ports["Ports"] != nil {
		ports["Ports"] = map[string]any{fetcherPort + "/tcp": ports["Ports"]}
	}
	how := "host: host, port: port"
	if p.byURL {
		how = "url: url"
	}
	fetches := fetcherPackAt(fetcherPort)
	if p.forApps {
		fetches = strings.Replace(fetches, "{env: FETCHER_KEY}]", "{env: FETCHER_KEY}], key_for_apps: [{env: APPS_KEY}]", 1) + "offers: [fetching]\n"
		p.fetcher["Config"].(map[string]any)["Env"] = []string{"FETCHER_KEY=right", "APPS_KEY=other"}
	}
	d := &stack{containers: append([]map[string]any{p.asker, p.fetcher}, p.extra...)}
	return engine.Config{
		Space:      lotsOfRoom,
		Packs:      []pack.Pack{parse(t, strings.ReplaceAll(asks, "HOW", how)), parse(t, fetches)},
		Docker:     docker.New(d.serveDocker(t)),
		Keys:       map[string]string{"asker": "right"},
		HostMounts: noMounts,
		Addresses:  []net.IP{net.ParseIP("192.0.2.7")},
		Dial: func(ctx context.Context, address string) error {
			if address == "127.0.0.1:9" || p.deaf {
				return errors.New("refused")
			}
			connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
			if err != nil {
				return err
			}
			return connection.Close()
		},
		ReadKey: func(context.Context, string, string, pack.KeySource) (string, appkey.State) {
			return "", appkey.Missing
		},
	}
}

// Some apps have one key for their own API and another for the apps that use them.
func TestKeyForApps(t *testing.T) {
	for name, tt := range map[string]struct {
		forApps bool
		want    string
	}{"one key": {false, "right"}, "a key for apps": {true, "other"}} {
		t.Run(name, func(t *testing.T) {
			p := &pair{client: `{"id":3,"name":"Fetcher","on":true,"host":"fetcher","port":PORT,"key":"other"}`, happy: true,
				asker: onNetwork("asker", "media"), fetcher: onNetwork("fetcher", "media"), forApps: tt.forApps}
			door, err := engine.Open(t.Context(), p.config(t), "fetcher")
			if err != nil || door.Key != tt.want || door.Value != "right" {
				t.Errorf("Croft logs in with %q and gives apps %q, %v, want %q", door.Value, door.Key, err, tt.want)
			}
			// Without this, Croft would replace the right key with the wrong one.
			if got := p.check(t)["asker/reaches-download-client@fetcher"]; (got.Status == pack.OK) != tt.forApps {
				t.Errorf("the link is %s: %s", got.Status, got.Say)
			}
		})
	}
}

func TestLinks(t *testing.T) {
	const byName = `{"name":"Fetcher","on":true,"host":"fetcher","port":PORT,"key":"right"}`
	tests := []struct {
		name   string
		client string
		change func(*pair)
		// want is the result about the fetcher, and stray the one about addresses that lead nowhere Croft knows.
		want, stray string
	}{
		{name: "by name", client: byName, want: "ok Asker can reach Fetcher."},
		{name: "by alias, in capitals", client: strings.Replace(byName, `"fetcher"`, `"Fetcher-Alias"`, 1), want: "ok Asker can reach Fetcher."},
		{name: "localhost, which is the asker itself", client: `{"name":"Fetcher","on":true,"host":"localhost","port":9}`, stray: "broken Asker looks for Fetcher inside its own container."},
		{
			name: "through this machine", client: `{"name":"Fetcher","on":true,"host":"192.0.2.7","port":8080,"key":"right"}`,
			change: func(p *pair) {
				p.fetcher["NetworkSettings"].(map[string]any)["Ports"] = []map[string]any{{"HostPort": "8080"}}
			},
			want: "ok Asker can reach Fetcher.",
		},
		{name: "by URL", client: `{"name":"Fetcher","on":true,"url":"http://fetcher:PORT/base"}`, change: func(p *pair) { p.byURL = true }, want: "ok Asker can reach Fetcher."},
		{name: "a wrong key", client: strings.Replace(byName, "right", "old", 1), want: "broken Asker's key for Fetcher is wrong."},
		{name: "a hidden key", client: strings.Replace(byName, "right", "********", 1), want: "ok Asker can reach Fetcher."},
		{name: "a key Croft can't compare", client: strings.Replace(byName, "right", "other", 1), change: func(p *pair) { p.fetcher["Config"].(map[string]any)["Env"] = nil }, want: "ok Asker can reach Fetcher."},
		{name: "a wrong port", client: strings.Replace(byName, "PORT", "9", 1), want: "broken Asker looks for Fetcher on the wrong port."},
		{name: "no shared network", client: byName, change: func(p *pair) { p.fetcher = onNetwork("fetcher", "other") }, want: "broken Asker can't reach Fetcher."},
		{name: "the fetcher stopped", client: byName, change: func(p *pair) { p.fetcher["State"] = map[string]any{} }, want: "blocked fetcher/running"},
		{name: "the fetcher doesn't answer", client: byName, change: func(p *pair) { p.silent = true }, want: "blocked fetcher/answers"},
		{name: "another machine", client: `{"name":"NAS","on":true,"host":"nas.example","port":80}`, stray: "unknown Croft can't tell whether Asker can reach NAS."},
		{
			name: "an app Croft doesn't know", client: `{"name":"Other","on":true,"host":"stranger","port":80}`,
			change: func(p *pair) { p.extra = []map[string]any{onNetwork("stranger", "media")} },
			stray:  "unknown Croft can't tell whether Asker can reach Other.",
		},
		{
			name: "an app Croft doesn't know, on another network", client: `{"name":"Other","on":true,"host":"stranger","port":80}`,
			change: func(p *pair) { p.extra = []map[string]any{onNetwork("stranger", "other")} },
			stray:  "broken Asker can't reach Other.",
		},
		{
			name: "through another container's network", client: strings.Replace(byName, `"fetcher"`, `"vpn"`, 1),
			change: func(p *pair) {
				p.fetcher["HostConfig"] = map[string]any{"NetworkMode": "container:vpn"}
				p.fetcher["NetworkSettings"] = nil
				p.extra = []map[string]any{onNetwork("vpn", "media")}
			},
			want: "ok Asker can reach Fetcher.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &pair{client: tt.client, happy: true, asker: onNetwork("asker", "media"), fetcher: onNetwork("fetcher", "media")}
			if tt.change != nil {
				tt.change(p)
			}
			found := p.check(t)
			if got := brief(found["asker/reaches-download-client@fetcher"]); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if got := brief(found["asker/reaches-download-client"]); got != tt.stray {
				t.Errorf("strays: got %q, want %q", got, tt.stray)
			}
			for id, r := range found {
				if strings.Contains(fmt.Sprintf("%+v", r), "right") {
					t.Errorf("%s shows a key: %+v", id, r)
				}
			}
		})
	}
}

func brief(r engine.Result) string {
	return strings.TrimSpace(string(r.Status) + " " + map[bool]string{true: r.BlockedBy, false: r.Say}[r.Status == engine.Blocked])
}

// When the fetcher is down, the asker's own complaint about it is a symptom.
func TestComplaintsFollowTheirCause(t *testing.T) {
	p := &pair{client: `{"name":"Fetcher","on":true,"host":"fetcher","port":PORT}`, asker: onNetwork("asker", "media"), fetcher: onNetwork("fetcher", "media")}
	if got := brief(p.check(t)["asker/complains"]); got != "broken Asker complains." {
		t.Errorf("the fetcher works: got %q", got)
	}
	p.fetcher["State"] = map[string]any{}
	if got := brief(p.check(t)["asker/complains"]); got != "blocked fetcher/running" {
		t.Errorf("the fetcher stopped: got %q", got)
	}
	if !slices.Contains([]string{"ok"}, string(p.check(t)["asker/answers"].Status)) {
		t.Error("the asker itself still answers")
	}
}
