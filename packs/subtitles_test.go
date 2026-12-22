package packs_test

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	bazarrImage = "lscr.io/linuxserver/bazarr:latest"
	// Bazarr reports this until somebody lists the names it may answer to.
	anyHost   = `{"object":"Host name checking disabled","issue":"general.allowed_hosts is empty"}`
	noProfile = `{"object":"Missing languages profile","issue":"You must create at least one languages profile and assign it to your content."}`
)

// bazarr answers like the real one. It takes a ping without a key.
func bazarr(settings, health string) http.HandlerFunc {
	keyed := answers("b", map[string]string{"/api/system/settings": settings, "/api/system/health": `{"data":[` + health + `]}`})
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/system/ping" {
			_, _ = w.Write([]byte(`{"status":"OK"}`))
			return
		}
		keyed(w, r)
	}
}

func TestBazarrLinks(t *testing.T) {
	const direct, stray = "bazarr/reaches-film-manager@radarr", "bazarr/reaches-film-manager"
	tests := []struct {
		name, host, key string
		use             bool
		id              string
		status          pack.Status
		say             string
	}{
		{"all is well", "radarr", "r", true, direct, pack.OK, "Bazarr can reach Radarr."},
		{"a wrong key", "radarr", "old", true, direct, pack.Broken, "Bazarr's key for Radarr is wrong."},
		{"the address it starts with", "127.0.0.1", "r", true, stray, pack.Broken, "Bazarr looks for 127.0.0.1 inside its own container."},
		{"it doesn't use Radarr", "127.0.0.1", "", false, "", "", ""},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.7.%d.%d", i+1, app) }
			rp := fake(t, at(1), 0, false, answers("r", arr("Radarr", nil)))
			bp := fake(t, at(2), 0, false, bazarr(fmt.Sprintf(`{"general":{"use_sonarr":false,"use_radarr":%t},
				"sonarr":{"ip":"127.0.0.1","port":8989,"apikey":""},"radarr":{"ip":%q,"port":%d,"apikey":%q}}`, tt.use, tt.host, rp, tt.key), anyHost))
			found := world{ports: map[string]int{"radarr": rp, "bazarr": bp}, files: map[string]string{"bazarr": "b"}, boxes: []m{
				box("radarr", radarrImage, "media", at(1), "RADARR__AUTH__APIKEY=r"), box("bazarr", bazarrImage, "media", at(2)),
			}}.look(t)
			expect(t, found["bazarr/answers"], pack.OK, "Bazarr answers.")
			for _, id := range []string{direct, stray, "bazarr/reaches-series-manager"} {
				got, asked := found[id]
				switch {
				case id != tt.id && asked:
					t.Errorf("%s: %s %q, want nothing", id, got.Status, got.Say)
				case id == tt.id:
					expect(t, got, tt.status, tt.say)
					if got.Status == pack.Broken && got.Fix != nil && len(got.Fix.Steps) > 0 {
						t.Errorf("Croft offers to save it, but Bazarr takes no JSON: %+v", got.Fix.Steps)
					}
				}
			}
		})
	}
}

// What Bazarr says about itself is worth knowing, but isn't a fault.
func TestBazarrWarnings(t *testing.T) {
	for _, tt := range []struct {
		name, health string
		notes        []string
	}{
		{"none", "", nil},
		{"the one that is on by default", anyHost, nil},
		{"no languages", anyHost + "," + noProfile, []string{"Missing languages profile: You must create at least one languages profile and assign it to your content."}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := check(t, "bazarr", map[string]string{
				"/api/system/ping": `{"status":"OK"}`, "/api/system/health": `{"data":[` + tt.health + `]}`,
				"/api/system/settings": `{"general":{"use_sonarr":false,"use_radarr":false}}`,
			})
			i := slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/own-warnings" })
			if got := results[i]; got.Status != pack.OK || !slices.Equal(got.Notes, tt.notes) {
				t.Errorf("got %s, %q, want ok, %q", got.Status, got.Notes, tt.notes)
			}
		})
	}
}
