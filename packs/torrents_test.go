package packs_test

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	gluetunImage = "qmcgaw/gluetun:latest"
	qbitKey      = "qbt_1111111122222222333333334444"
)

// qbit answers like qBittorrent 5.3.1. Every path but the login wants a key.
func qbit(status, torrents string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+qbitKey {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		answers("", map[string]string{
			"/api/v2/app/webapiVersion":   "2.16.2",
			"/api/v2/app/defaultSavePath": "/downloads",
			"/api/v2/transfer/info":       `{"connection_status":"` + status + `","dht_nodes":0}`,
			"/api/v2/torrents/info":       "[" + torrents + "]",
		})(w, r)
	}
}

func torrent(name, state string, speed int) string {
	return fmt.Sprintf(`{"name":%q,"state":%q,"dlspeed":%d}`, name, state, speed)
}

func TestQBittorrent(t *testing.T) {
	tests := []struct {
		name, status, torrents string
		// want maps a check to its status and what it says.
		want map[string]string
	}{
		{"nothing to do", "connected", "", map[string]string{
			"answers": "ok qBittorrent answers.", "connected": "ok qBittorrent is listening for connections.",
			"files": "skipped qBittorrent has no torrents.", "moving": "ok qBittorrent has no download that is stalled.",
		}},
		{"nobody can connect to it", "firewalled", "", map[string]string{"connected": "ok qBittorrent is listening for connections."}},
		{"it isn't listening", "disconnected", "", map[string]string{"connected": "broken qBittorrent isn't listening for connections, so nobody can connect to it."}},
		{
			"one of two moves", "connected", torrent("A", "stalledDL", 0) + "," + torrent("B", "downloading", 900000),
			map[string]string{"moving": "ok At least one download is moving.", "files": "ok qBittorrent can find the files for its torrents."},
		},
		{"all are stalled", "connected", torrent("A", "stalledDL", 0) + "," + torrent("B", "uploading", 0), map[string]string{"moving": "broken Nothing that qBittorrent downloads is moving."}},
		// A forced download has this state even when nothing arrives.
		{"a forced one is stalled", "connected", torrent("A", "forcedDL", 0), map[string]string{"moving": "broken Nothing that qBittorrent downloads is moving."}},
		{"all are waiting or paused", "connected", torrent("A", "queuedDL", 0) + "," + torrent("B", "stoppedDL", 0) + "," + torrent("C", "metaDL", 0), map[string]string{"moving": "ok qBittorrent has no download that is stalled."}},
		{"a file is gone", "connected", torrent("My Film", "missingFiles", 0), map[string]string{"files": "broken qBittorrent has a problem with the files for My Film."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			port := fake(t, "127.7.1.1", 0, false, qbit(tt.status, tt.torrents))
			found := world{ports: map[string]int{"qbittorrent": port}, files: map[string]string{"qbittorrent": qbitKey}, boxes: []m{box("qbittorrent", qbitImage, "media", "127.7.1.1")}}.look(t)
			for id, want := range tt.want {
				if r := found["qbittorrent/"+id]; string(r.Status)+" "+r.Say != want {
					t.Errorf("%s: got %s %q, want %q", id, r.Status, r.Say, want)
				}
			}
			expect(t, found["qbittorrent/through-vpn"], pack.Skipped, "qBittorrent doesn't go through a VPN that Croft knows.")
		})
	}
}

// Before 5.2, qBittorrent had no API keys. Croft can't log in with a password,
// so it says what it needs and doesn't guess.
func TestQBittorrentWithoutAKey(t *testing.T) {
	port := fake(t, "127.7.1.2", 0, false, qbit("connected", ""))
	found := world{ports: map[string]int{"qbittorrent": port}, boxes: []m{box("qbittorrent", qbitImage, "media", "127.7.1.2")}}.look(t)
	for _, id := range []string{"answers", "connected", "files", "moving"} {
		expect(t, found["qbittorrent/"+id], pack.Unknown, "Croft needs a key for qBittorrent.")
	}
	if fix := found["qbittorrent/answers"].Fix; fix == nil || !strings.Contains(fix.Say, "5.2") {
		t.Errorf("it doesn't say which version has keys: %+v", fix)
	}
}

func gluetun(key, status string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if key != "" && r.Header.Get("X-API-Key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		answers("", map[string]string{"/v1/vpn/status": `{"status":"` + status + `"}`})(w, r)
	}
}

// Radarr uses qBittorrent, which uses Gluetun's network.
func TestTorrentsThroughGluetun(t *testing.T) {
	stack := func(t *testing.T, status, health, lock string, change func(vpn, qb m)) map[string]engine.Result {
		t.Helper()
		control := fake(t, "127.7.1.3", 0, false, gluetun(lock, status))
		web := fake(t, "127.7.1.3", 0, false, qbit("connected", torrent("A", "downloading", 5)))
		rp := fake(t, "127.7.1.4", 0, false, answers("r", arr("Radarr", client("gluetun", web))))
		vpn := box("gluetun", gluetunImage, "media", "127.7.1.3", "HTTP_CONTROL_SERVER_ADDRESS=:"+strconv.Itoa(control))
		vpn["State"].(m)["Health"] = m{"Status": health}
		qb := box("qbittorrent", qbitImage, "container:id-gluetun", "")
		change(vpn, qb)
		return world{ports: map[string]int{"radarr": rp, "qbittorrent": web}, files: map[string]string{"qbittorrent": qbitKey}, boxes: []m{
			vpn, qb, box("radarr", radarrImage, "media", "127.7.1.4", "RADARR__AUTH__APIKEY=r"),
		}}.look(t)
	}
	same := func(m, m) {}

	found := stack(t, "running", "healthy", "", same)
	expect(t, found["gluetun/connected"], pack.OK, "Gluetun says that the VPN is connected.")
	expect(t, found["qbittorrent/through-vpn"], pack.OK, "")
	expect(t, found["qbittorrent/moving"], pack.OK, "")
	expect(t, found["radarr/reaches-download-client@qbittorrent"], pack.OK, "Radarr can reach qBittorrent.")
	// Neither fake shares a media folder, so all this shows is that Croft can read where they are.
	folders := found["radarr/hardlinks@qbittorrent"]
	expect(t, folders, pack.Unknown, "Croft can't tell whether Radarr can link what qBittorrent downloads.")
	if want := "/downloads in container qbittorrent isn't shared with this machine."; len(folders.Evidence) != 1 || folders.Evidence[0] != want {
		t.Errorf("evidence %q, want %q", folders.Evidence, want)
	}

	for _, found := range []map[string]engine.Result{stack(t, "stopped", "unhealthy", "", same), stack(t, "running", "unhealthy", "", same), stack(t, "running", "unhealthy", "locked", same)} {
		expect(t, found["gluetun/connected"], pack.Broken, "The VPN is down.")
		for _, id := range []string{"through-vpn", "connected", "moving"} {
			if r := found["qbittorrent/"+id]; r.Status != engine.Blocked || r.BlockedBy != "gluetun/connected" {
				t.Errorf("%s doesn't point at the VPN: %+v", r.ID, r)
			}
		}
		expect(t, found["qbittorrent/answers"], pack.OK, "")
	}

	found = stack(t, "running", "healthy", "locked", same)
	expect(t, found["gluetun/connected"], pack.Unknown, "Croft needs a key for Gluetun.")
	expect(t, found["qbittorrent/through-vpn"], pack.Unknown, "")
	expect(t, found["qbittorrent/moving"], pack.OK, "")

	found = stack(t, "running", "healthy", "", func(vpn, _ m) { vpn["State"] = m{"ExitCode": 1} })
	expect(t, found["gluetun/running"], pack.Broken, "Gluetun stopped.")
	for _, id := range []string{"qbittorrent/network", "qbittorrent/answers", "qbittorrent/moving", "radarr/reaches-download-client@qbittorrent", "radarr/download-clients"} {
		if r := found[id]; r.BlockedBy != "gluetun/running" {
			t.Errorf("%s doesn't point at the VPN: %+v", id, r)
		}
	}
}
