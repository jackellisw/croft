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
	aiostreamsImage = "ghcr.io/viren070/aiostreams:latest"
	aiostreamsWell  = `{"success":true,"detail":"OK","data":null,"error":null}`
)

func TestAIOStreams(t *testing.T) {
	well := map[string]string{"/api/v1/health": aiostreamsWell}
	fails := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	for i, tt := range []struct {
		name              string
		app               http.HandlerFunc
		answers, database pack.Status
		say               string
	}{
		{"it works", onlyThese(t, well), pack.OK, pack.OK, "AIOStreams can use its database."},
		{"it has no database", fails(500, `{"success":false,"detail":null,"data":null,"error":{"code":"INTERNAL_SERVER_ERROR","message":"no"}}`), pack.OK, pack.Broken, "AIOStreams can't use its database."},
		{"it is down behind a proxy", fails(502, ""), pack.Broken, engine.Blocked, ""},
		{"another app is there", fails(404, ""), pack.Unknown, pack.Unknown, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.35.1.%d", i+1)
			port := fake(t, ip, 0, false, tt.app)
			found := world{boxes: []m{box("aiostreams", aiostreamsImage, "media", ip, fmt.Sprintf("PORT=%d", port))}}.look(t)
			expect(t, found["aiostreams/answers"], tt.answers, "")
			expect(t, found["aiostreams/database"], tt.database, tt.say)
		})
	}
}

// Prowlarr holds the login for one person's configuration as the API key.
func TestAIOStreamsBehindProwlarr(t *testing.T) {
	const reach = "prowlarr/reaches-scraper@aiostreams"
	for i, tt := range []struct {
		name, url, health string
		change            func(app m)
		reach             pack.Status
		problem           string
	}{
		{name: "it works", url: "http://aiostreams:PORT/api/v1/torznab", reach: pack.OK},
		{name: "on the wrong port", url: "http://aiostreams:9/api/v1/torznab", health: indexerFailed, reach: pack.Broken, problem: reach + ": Prowlarr looks for AIOStreams on the wrong port."},
		{
			name: "it stopped", url: "http://aiostreams:PORT/api/v1/torznab", health: indexerFailed, change: func(app m) { app["State"] = m{"Running": false} },
			reach: engine.Blocked, problem: "aiostreams/running: AIOStreams stopped.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.35.%d.%d", i+10, app) }
			port := fake(t, at(1), 0, false, onlyThese(t, map[string]string{"/api/v1/health": aiostreamsWell}))
			indexer := torznab("AIOStreams", strings.ReplaceAll(tt.url, "PORT", fmt.Sprint(port)), "/api", true)
			pp := fake(t, at(2), 0, false, answers("", searching(indexer, tt.health)))
			app := box("aiostreams", aiostreamsImage, "media", at(1))
			if tt.change != nil {
				tt.change(app)
			}
			found := world{ports: map[string]int{"aiostreams": port, "prowlarr": pp}, boxes: []m{app, box("prowlarr", prowlarrImage, "media", at(2))}}.look(t)
			if got := found[reach].Status; got != tt.reach {
				t.Errorf("%s is %q, want %q", reach, got, tt.reach)
			}
			if got := problemsIn(found); got != tt.problem {
				t.Errorf("got the problems %q, want %q", got, tt.problem)
			}
		})
	}
}
