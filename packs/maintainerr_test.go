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

const maintainerrImage = "ghcr.io/maintainerr/maintainerr:latest"

// maintainerrUses is its settings, with more fields in front of the usual empty ones.
func maintainerrUses(more string) string {
	return `{` + more + `"clientId":"x","plex_auth_token":"abc••••xyz","seerr_url":null,"tautulli_url":null,"download_client_url":null}`
}

func maintainerr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/health/ready":           `{"status":"ok","database":"ok"}`,
		"/api/settings/test/setup":    "true",
		"/api/settings":               maintainerrUses(`"media_server_type":"jellyfin","jellyfin_url":"http://192.0.2.60:8096",`),
		"/api/settings/radarr":        "[]",
		"/api/settings/sonarr":        "[]",
		"/api/media-server/libraries": `[{"id":"1","title":"Films","type":"movie"}]`,
	}
	maps.Copy(a, over)
	return a
}

func TestMaintainerrFaults(t *testing.T) {
	faults(t, "maintainerr", maintainerr, []fault{
		{"it answers", nil, "answers", pack.OK, "Maintainerr answers.", nil},
		{"it can see the libraries", nil, "sees-libraries", pack.OK, "Maintainerr can see the libraries of your media server.", nil},
		{"another app answers", map[string]string{"/api/health/ready": `{"service":"other"}`}, "answers", pack.Unknown, "", nil},
		{"its database is gone", map[string]string{"/api/health/ready": `{"status":"degraded","database":"unreachable"}`}, "database", pack.Broken, "Maintainerr can't open its own database.", nil},
		{"nobody has set it up", map[string]string{"/api/settings/test/setup": "false"}, "set-up", pack.Broken, "Nobody has connected Maintainerr to a media server.", nil},
		{"an odd answer about its setup", map[string]string{"/api/settings/test/setup": `{"done":"maybe"}`}, "set-up", pack.Unknown, "", nil},
		{"the media server doesn't answer it", map[string]string{"/api/media-server/libraries": `{"statusCode":503,"message":"Media server is configured but unreachable."}`}, "sees-libraries", pack.Broken, "Maintainerr gets no libraries from your media server.", nil},
		{"the media server shows it nothing", map[string]string{"/api/media-server/libraries": "[]"}, "sees-libraries", pack.Broken, "Maintainerr gets no libraries from your media server.", nil},
		{"an odd answer about the libraries", map[string]string{"/api/media-server/libraries": `{"libraries":3}`}, "sees-libraries", pack.Unknown, "", nil},
	})
}

// Maintainerr has a setting for each kind of media server, and uses one of them.
func TestMaintainerrMediaServer(t *testing.T) {
	servers := map[string]helped{
		"jellyfin": {"jellyfin", "ghcr.io/linuxserver/jellyfin:latest", "", answers("", map[string]string{"/System/Info/Public": `{"Id":"x","ServerName":"Home","ProductName":"Jellyfin Server","Version":"12.4.0","StartupWizardCompleted":true}`})},
		"plex":     {"plex", plexImage, "", plex(t, nil)},
		"emby":     {"emby", "ghcr.io/linuxserver/emby:latest", "", answers("", map[string]string{"/System/Info/Public": `{"Id":"x","ServerName":"Home","ProductName":"Jellyfin Server","Version":"12.4.0","StartupWizardCompleted":true}`})},
	}
	for i, tt := range []struct {
		name, server, settings string // PORT is the server's port.
		change                 func(map[string]m)
		links                  string
		sees                   pack.Status
	}{
		{"Jellyfin", "jellyfin", `"media_server_type":"jellyfin","jellyfin_url":"http://jellyfin:PORT","plex_hostname":"old","plex_port":1,`, nil, "jellyfin-server@jellyfin ok", pack.OK},
		{"Plex", "plex", `"media_server_type":"plex","plex_hostname":"plex","plex_port":PORT,"plex_ssl":0,"plex_name":"Home",`, nil, "media-server@plex ok", pack.OK},
		{"Emby", "emby", `"media_server_type":"emby","emby_url":"http://emby:PORT","jellyfin_url":"http://old:1",`, nil, "emby-server@emby ok", pack.OK},
		{"Jellyfin stopped", "jellyfin", `"media_server_type":"jellyfin","jellyfin_url":"http://jellyfin:PORT",`, stops("jellyfin"), "jellyfin-server@jellyfin blocked", engine.Blocked},
		{"the address of itself", "emby", `"media_server_type":"emby","emby_url":"http://localhost:PORT",`, nil, "emby-server broken", engine.Blocked},
		{"Plex with HTTPS, maybe at another address", "plex", `"media_server_type":"plex","plex_hostname":"plex","plex_port":PORT,"plex_ssl":1,"plex_name":"Home",`, nil, "", pack.OK},
		{"no media server yet", "plex", `"media_server_type":null,`, nil, "", pack.OK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			found := helping(t, 20+i, "maintainerr", maintainerrImage, "", []helped{servers[tt.server]}, func(ports map[string]int) http.HandlerFunc {
				return onlyThese(t, maintainerr(map[string]string{"/api/settings": maintainerrUses(strings.ReplaceAll(tt.settings, "PORT", fmt.Sprint(ports[tt.server])))}))
			}, tt.change)
			if got := reached(found, "maintainerr"); got != tt.links {
				t.Errorf("its links are %q, want %q", got, tt.links)
			}
			expect(t, found["maintainerr/sees-libraries"], tt.sees, "")
		})
	}
}

// Its settings hold the real keys of Radarr and Sonarr, so Croft can compare them.
func TestMaintainerrFinders(t *testing.T) {
	for i, tt := range []struct {
		name, key, say string
		status         pack.Status
	}{
		{"all is well", "r-secret", "Maintainerr can reach Radarr.", pack.OK},
		{"an old key", "o-secret", "Maintainerr's key for Radarr is wrong.", pack.Broken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			others := []helped{{"radarr", radarrImage, "r-secret", answers("r-secret", arr("Radarr", nil))}}
			found := helping(t, 30+i, "maintainerr", maintainerrImage, "", others, func(ports map[string]int) http.HandlerFunc {
				return onlyThese(t, maintainerr(map[string]string{
					"/api/settings/radarr": fmt.Sprintf(`[{"id":1,"serverName":"Films","url":"http://radarr:%d","apiKey":%q}]`, ports["radarr"], tt.key),
				}))
			}, nil)
			expect(t, found["maintainerr/reaches-film-manager@radarr"], tt.status, tt.say)
			noSecrets(t, found, "r-secret", "o-secret")
		})
	}
}
