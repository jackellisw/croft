package packs_test

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const neutarrImage = "iampuid0/neutarr:latest"

// neutarrHas is the settings of NeutArr, with one entry for each app. An app that
// nobody filled in has an empty entry that is off.
func neutarrHas(entries map[string]string) string {
	var all []string
	for _, app := range []string{"sonarr", "radarr", "lidarr", "readarr", "whisparr", "eros"} {
		entry := entries[app]
		if entry == "" {
			entry = `{"name":"Default","api_url":"","api_key":"","enabled":false}`
		}
		all = append(all, fmt.Sprintf(`%q:{"instances":[%s],"hourly_cap":20}`, app, entry))
	}
	return "{" + strings.Join(all, ",") + `,"general":{"ui_theme":"dark"},"swaparr":{"enabled":false}}`
}

func neutarrEntry(name, url, key string, on bool) string {
	return fmt.Sprintf(`{"name":%q,"api_url":%q,"api_key":%q,"enabled":%t}`, name, url, key, on)
}

func neutarr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/health":      `{"status":"ok","service":"neutarr"}`,
		"/api/auth/status": `{"has_users":true,"setup_token_required":false}`,
		"/api/settings":    neutarrHas(nil),
	}
	maps.Copy(a, over)
	return a
}

func TestNeutArrFaults(t *testing.T) {
	faults(t, "neutarr", neutarr, []fault{
		{"it answers", nil, "answers", pack.OK, "NeutArr answers.", nil},
		{"it is set up", nil, "set-up", pack.OK, "NeutArr is set up.", nil},
		{"another app answers", map[string]string{"/api/health": `{"status":"ok","service":"other"}`}, "answers", pack.Broken, "NeutArr isn't answering.", nil},
		{"an odd answer", map[string]string{"/api/health": `[]`}, "answers", pack.Unknown, "", nil},
		{"nobody has made an account", map[string]string{"/api/auth/status": `{"has_users":false}`}, "set-up", pack.Broken, "Nobody has finished setting up NeutArr.", nil},
		{"an answer without the account", map[string]string{"/api/auth/status": `{}`}, "set-up", pack.Unknown, "", nil},
	})
}

func TestNeutArrLinks(t *testing.T) {
	for i, tt := range []struct {
		name, host, key string
		on              bool
		change          func(map[string]m)
		link            string
		status          pack.Status
		say             string
	}{
		{"all is well", "radarr", "r", true, nil, "@radarr", pack.OK, "NeutArr can reach Radarr."},
		{"an old key", "radarr", "old-secret", true, nil, "@radarr", pack.Broken, "NeutArr's key for Radarr is wrong."},
		{"the address of itself", "localhost", "r", true, nil, "", pack.Broken, "NeutArr looks for Films inside its own container."},
		{"Radarr stopped", "radarr", "r", true, stops("radarr"), "@radarr", engine.Blocked, ""},
		{"somebody switched it off", "localhost", "r", false, nil, "", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found := helping(t, 60+i, "neutarr", neutarrImage, "n-secret", theHelped(), func(ports map[string]int) http.HandlerFunc {
				open := neutarr(nil)
				delete(open, "/api/settings")
				return guarded(t, "n-secret", open, map[string]string{"/api/settings": neutarrHas(map[string]string{
					"radarr": neutarrEntry("Films", fmt.Sprintf("http://%s:%d", tt.host, ports["radarr"]), tt.key, tt.on),
					// Version 2 of Whisparr has one list here, and version 3 has another.
					"whisparr": neutarrEntry("Old", "http://localhost:1", "w", false),
					"eros":     neutarrEntry("New", fmt.Sprintf("http://whisparr:%d", ports["whisparr"]), "w", true),
				})})
			}, tt.change)
			expect(t, found["neutarr/reaches-film-manager"+tt.link], tt.status, tt.say)
			expect(t, found["neutarr/reaches-whisparr-3@whisparr"], pack.OK, "NeutArr can reach Whisparr.")
			if got, ok := found["neutarr/reaches-adult-manager"]; ok {
				t.Errorf("Croft says %q about an entry that is off", got.Say)
			}
			noSecrets(t, found, "n-secret", "old-secret")
		})
	}
}

func TestNeutArrWithoutKey(t *testing.T) {
	open := neutarr(nil)
	delete(open, "/api/settings")
	found := helping(t, 70, "neutarr", neutarrImage, "", nil, func(map[string]int) http.HandlerFunc {
		return guarded(t, "n", open, map[string]string{"/api/settings": neutarrHas(nil)})
	}, nil)
	expect(t, found["neutarr/answers"], pack.OK, "NeutArr answers.")
	expect(t, found["neutarr/reaches-film-manager"], pack.Unknown, "Croft needs a key for NeutArr.")
	nothingGreen(t, found, "neutarr")
}
