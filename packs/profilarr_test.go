package packs_test

import (
	"fmt"
	"maps"
	"net/http"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const profilarrImage = "ghcr.io/dictionarry-hub/profilarr:latest"

func profilarrSynced(profiles, delays, media string) string {
	return fmt.Sprintf(`{"version":"2.3.1","databases":[],"arrs":[{"id":1,"name":"Films","type":"radarr","enabled":true,"sync":{
		"qualityProfiles":{"count":1,"status":%q},"delayProfiles":{"configured":true,"status":%q},"mediaManagement":{"configured":true,"status":%q}}}]}`, profiles, delays, media)
}

func profilarr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/v1/health": `{"status":"healthy","timestamp":"2026-12-22T12:00:00.000Z"}`,
		"/api/v1/status": profilarrSynced("idle", "idle", "idle"),
		"/api/v1/arr":    "[]",
	}
	maps.Copy(a, over)
	return a
}

func TestProfilarrFaults(t *testing.T) {
	const wait = "One of Profilarr's databases is switched off or isn't ready."
	health := func(status string) map[string]string {
		return map[string]string{"/api/v1/health": fmt.Sprintf(`{"status":%q}`, status)}
	}
	faults(t, "profilarr", profilarr, []fault{
		{"it answers", nil, "answers", pack.OK, "Profilarr answers.", nil},
		{"all is well", nil, "databases", pack.OK, "Profilarr can use its databases of settings.", nil},
		{"another app answers", map[string]string{"/api/v1/health": `{"ok":true}`}, "answers", pack.Unknown, "", nil},
		{"no database works", health("unhealthy"), "databases", pack.Broken, "Profilarr has no database of settings that works.", nil},
		{"one database is still loading", health("degraded"), "databases", pack.OK, "Profilarr can use its databases of settings.", []string{wait}},
		{"a word that Croft doesn't know", health("sleepy"), "databases", pack.Unknown, "Croft doesn't know how Profilarr's databases are.", nil},
		{"it saved everything", nil, "quality-profiles", pack.OK, "Profilarr reports no trouble with its quality profiles.", nil},
		{"it couldn't save the profiles", map[string]string{"/api/v1/status": profilarrSynced("failed", "idle", "idle")}, "quality-profiles", pack.Broken, "Profilarr couldn't save its quality profiles in Films.", nil},
		{"it couldn't save the delays", map[string]string{"/api/v1/status": profilarrSynced("idle", "failed", "idle")}, "delay-profiles", pack.Broken, "Profilarr couldn't save its delay profiles in Films.", nil},
		{"it couldn't save the names", map[string]string{"/api/v1/status": profilarrSynced("idle", "idle", "failed")}, "media-settings", pack.Broken, "Profilarr couldn't save its media settings in Films.", nil},
		{"it has no apps", map[string]string{"/api/v1/status": `{"arrs":[]}`}, "quality-profiles", pack.Skipped, "Profilarr has no Radarr or Sonarr yet.", nil},
		{"an answer without the apps", map[string]string{"/api/v1/status": `{}`}, "quality-profiles", pack.Unknown, "", nil},
	})
}

func TestProfilarrLinks(t *testing.T) {
	const entry = `[{"id":1,"name":"Films","type":"radarr","url":"http://%s:%d","enabled":%d},{"id":2,"name":"Shows","type":"sonarr","url":"http://sonarr:%d","enabled":1}]`
	for i, tt := range []struct {
		name, host string
		enabled    int
		change     func(map[string]m)
		films      string
		status     pack.Status
	}{
		{"all is well", "radarr", 1, nil, "@radarr", pack.OK},
		{"the address of itself", "localhost", 1, nil, "", pack.Broken},
		{"Radarr stopped", "radarr", 1, stops("radarr"), "@radarr", engine.Blocked},
		{"somebody switched it off", "localhost", 0, nil, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found := helping(t, 40+i, "profilarr", profilarrImage, "p-secret", theHelped(), func(ports map[string]int) http.HandlerFunc {
				a := profilarr(map[string]string{"/api/v1/arr": fmt.Sprintf(entry, tt.host, ports["radarr"], tt.enabled, ports["sonarr"])})
				open := map[string]string{"/api/v1/health": a["/api/v1/health"]}
				delete(a, "/api/v1/health")
				return guarded(t, "p-secret", open, a)
			}, func(boxes map[string]m) {
				boxes["profilarr"]["Config"].(m)["Env"] = []string{"PROFILARR_API_KEY=p-secret"}
				if tt.change != nil {
					tt.change(boxes)
				}
			})
			if got := found["profilarr/reaches-film-manager"+tt.films]; got.Status != tt.status {
				t.Errorf("the link to Radarr is %q, want %q. Croft says %s", got.Status, tt.status, reached(found, "profilarr"))
			}
			expect(t, found["profilarr/reaches-series-manager@sonarr"], pack.OK, "Profilarr can reach Sonarr.")
			noSecrets(t, found, "p-secret")
		})
	}
}

// Profilarr keeps its keys so that nobody can read them back. Croft asks for one.
func TestProfilarrWithoutKey(t *testing.T) {
	a := profilarr(nil)
	open := map[string]string{"/api/v1/health": a["/api/v1/health"]}
	delete(a, "/api/v1/health")
	found := helping(t, 50, "profilarr", profilarrImage, "", nil, func(map[string]int) http.HandlerFunc { return guarded(t, "p", open, a) }, nil)
	expect(t, found["profilarr/answers"], pack.OK, "Profilarr answers.")
	expect(t, found["profilarr/databases"], pack.OK, "")
	if got := found["profilarr/quality-profiles"]; got.Status != pack.Unknown || !got.NeedsKey {
		t.Errorf("got %s, and Croft asks for a key: %t", got.Status, got.NeedsKey)
	}
	nothingGreen(t, found, "profilarr")
}
