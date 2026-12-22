package engine_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const lockedPack = `
format: 1
id: locked
name: Locked
job: media-server
recognise: {images: [test/locked]}
run: {ports: {web: PORT}, folders: {config: /config}}
api:
  port: web
  header: X-Key
  value: "{key}"
  key: [{file: /config/settings.json, format: json, at: key}]
  ask: Open the settings and copy the key.
calls:
  hello: {get: /hello, effect: none, open: true}
  films: {get: /films, effect: none}
checks:
  - {id: answers, call: hello, must: {at: id, exists: true}, ok: It answers., broken: It doesn't.}
  - {id: films, after: [answers], call: films, each: ., must: {at: id, exists: true}, empty: {status: ok, say: None yet.}, ok: Good., broken: Bad.}
`

// lockedStack is one app that wants the key "the right one".
func lockedStack(t *testing.T, own, saved string, answer http.HandlerFunc) engine.Config {
	t.Helper()
	if answer == nil {
		answer = func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/films" {
				t.Errorf("Croft asked for %s", r.URL.Path)
			}
			if r.Header.Get("X-Key") != "the right one" {
				w.WriteHeader(http.StatusUnauthorized)
			}
			_, _ = w.Write([]byte("[]"))
		}
	}
	server := httptest.NewServer(answer)
	t.Cleanup(server.Close)
	port := strconv.Itoa(server.Listener.Addr().(*net.TCPAddr).Port)
	locked := service("films", "test/locked", object{
		"Mounts": settings("/srv/films"), "NetworkSettings": object{"Networks": object{"media": object{"IPAddress": "127.0.0.1"}}},
	})
	s := stack{containers: []object{locked, service("other", "test/other", nil)}}
	keys := map[string]string{"other": "for another app"}
	if saved != "" {
		keys["films"] = saved
	}
	return engine.Config{
		Packs: []pack.Pack{parse(t, strings.ReplaceAll(lockedPack, "PORT", port))}, Docker: docker.New(s.serveDocker(t)), HostMounts: noMounts, Keys: keys,
		ReadKey: func(context.Context, string, string, pack.KeySource) (string, appkey.State) {
			if own == "" {
				return "", appkey.Missing
			}
			return own, appkey.Found
		},
	}
}

func TestKeys(t *testing.T) {
	open := func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("[]")) }
	fails := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	tests := []struct {
		name, own, saved string
		answer           http.HandlerFunc
		want             engine.KeyState // It is empty if the app isn't in the list.
	}{
		{name: "in its settings", own: "the right one", want: engine.KeyFound},
		{name: "from a person", saved: "the right one", want: engine.KeySaved},
		{name: "none", want: engine.KeyMissing},
		{name: "an old one in its settings", own: "an old one", want: engine.KeyRefused},
		{name: "an old one from a person", own: "the right one", saved: "an old one", want: engine.KeyRefused},
		{name: "the app needs none", answer: open},
		{name: "the app has a fault", saved: "the right one", answer: fails, want: engine.KeySaved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := engine.Keys(t.Context(), lockedStack(t, tt.own, tt.saved, tt.answer))
			if err != nil {
				t.Fatal(err)
			}
			if tt.want == "" {
				if len(got) > 0 {
					t.Errorf("got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].State != tt.want || got[0].Container != "films" || got[0].Where != "Open the settings and copy the key." {
				t.Errorf("got %+v, want %s", got, tt.want)
			}
			if text := fmt.Sprintf("%+v", got); strings.Contains(text, " one") {
				t.Errorf("the answer holds the key: %s", text)
			}
		})
	}
}

func TestTryKey(t *testing.T) {
	fails := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }
	tests := []struct {
		name, own, saved, container, key string
		answer                           http.HandlerFunc
		say                              string // It is empty if the app takes the key.
	}{
		{name: "the right one", key: "the right one"},
		{name: "in place of an old one", saved: "an old one", own: "the right one", key: "the right one"},
		{name: "in place of an old one in its settings", own: "an old one", key: "the right one"},
		{name: "a wrong one", key: "a wrong one", say: "doesn't accept that key"},
		{name: "one that it doesn't need", own: "the right one", key: "the right one", say: "needs none from you"},
		{name: "an app with a fault", key: "the right one", answer: fails, say: "can't ask Locked"},
		{name: "a container that Croft doesn't know", container: "other", key: "the right one", say: "doesn't know"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := lockedStack(t, tt.own, tt.saved, tt.answer)
			if tt.container == "" {
				tt.container = "films"
			}
			err := engine.TryKey(t.Context(), cfg, tt.container, tt.key)
			if tt.say == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			var no engine.Refusal
			if !errors.As(err, &no) || !strings.Contains(string(no), tt.say) || strings.Contains(string(no), tt.key) {
				t.Errorf("got %v, want a refusal that says %q", err, tt.say)
			}
			if cfg.Keys["films"] != tt.saved {
				t.Error("a try changed the keys that Croft has")
			}
		})
	}
}
