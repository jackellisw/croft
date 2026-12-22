//go:build rig

package rig

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha1" //nolint:gosec // The torrent format is built on it.
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// qBittorrent's traffic goes through Gluetun to a WireGuard server that is part
// of the rig. The only tracker is this test, and the only torrent is made here.
// Nothing reaches a public tracker or swarm.
//
// Sources, read 22 December 2026:
//
//	https://github.com/qbittorrent/qBittorrent/tree/f3cfbccd42dc07e7aa174b525f6d6dfd2d0595a0/src/webui/api
//	https://github.com/passteque/gluetun/tree/3d1e20c5551e9cae1f9d938dc7b7214a6987f27e/internal/configuration/settings
//	https://github.com/linuxserver/docker-wireguard/tree/1.0.20260223-r0-ls134/root
const (
	// qbittorrentKey has the shape that qBittorrent insists on. It isn't a real secret.
	qbittorrentKey = "qbt_0000000000000000000000000004"
	// vpnServer is the WireGuard server's fixed address in compose.yaml. Whatever
	// goes through the VPN comes from here.
	vpnServer   = "172.31.99.2"
	trackerPort = ":18998"
	// anotherDisk is on tmpfs, so no file there can share a disk with the library.
	anotherDisk = "/dev/shm/croft-rig"
)

var (
	qbittorrent = service{url: "http://127.0.0.1:18080/api/v2", header: "Authorization", login: "Bearer " + qbittorrentKey}
	gluetun     = service{url: "http://127.0.0.1:18000/v1"}
)

// DHT, PeX and local discovery would look for other people. This is the layout
// from before 5.3, and qBittorrent moves its key to the new place by itself.
const qbittorrentSettings = `[BitTorrent]
Session\DefaultSavePath=/library/torrents
Session\DHTEnabled=false
Session\LSDEnabled=false
Session\PeXEnabled=false
[LegalNotice]
Accepted=true
[Preferences]
Connection\UPnP=false
WebUI\APIKey=` + qbittorrentKey + `
WebUI\Address=*
WebUI\ServerDomains=*
`

// A vpn holds the keys for both ends of the rig's own VPN.
type vpn struct{ clientPrivate, serverPublic string }

// setUpVPN makes new keys and writes the settings of the WireGuard server.
func (s *stack) setUpVPN(t *testing.T) {
	t.Helper()
	pair := func() (private, public string) {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return base64.StdEncoding.EncodeToString(key.Bytes()), base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	}
	serverPrivate, serverPublic := pair()
	clientPrivate, clientPublic := pair()
	s.vpn = vpn{clientPrivate, serverPublic}
	s.write(t, "config/wireguard/wg_confs/wg0.conf", `[Interface]
Address = 10.99.0.1/24
ListenPort = 51820
PrivateKey = `+serverPrivate+`
PostUp = iptables -A FORWARD -i %i -j ACCEPT; iptables -A FORWARD -o %i -j ACCEPT; iptables -t nat -A POSTROUTING -o eth+ -j MASQUERADE
[Peer]
PublicKey = `+clientPublic+`
AllowedIPs = 10.99.0.2/32
`)
}

// A tracker answers like a private tracker with nobody else on it. It keeps the
// address of everyone who connects, even if they send nothing.
type tracker struct {
	mu        sync.Mutex
	from      map[string]int
	announces int
}

func serveTracker(t *testing.T) *tracker {
	t.Helper()
	found := &tracker{from: map[string]int{}}
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/announce" {
				found.mu.Lock()
				found.announces++
				found.mu.Unlock()
				_, _ = io.WriteString(w, "d8:intervali1800e5:peers0:e")
			}
		}),
		ConnState: func(c net.Conn, state http.ConnState) {
			if state == http.StateNew {
				host, _, _ := net.SplitHostPort(c.RemoteAddr().String())
				found.mu.Lock()
				found.from[strings.TrimPrefix(host, "::ffff:")]++
				found.mu.Unlock()
			}
		},
	}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", trackerPort)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return found
}

// connections returns how often anyone has connected, and stops the test if
// somebody came around the VPN.
func (r *tracker) connections(t *testing.T) int {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	total := 0
	for from, times := range r.from {
		if from != vpnServer {
			t.Fatalf("something reached the tracker from %s, around the VPN", from)
		}
		total += times
	}
	return total
}

// reach tries to open the tracker from inside qBittorrent's container.
func (s *stack) reach() (string, error) {
	return s.command("docker", "exec", "rig-qbittorrent", "timeout", "8", "wget", "-q", "-O", "/dev/null", "http://tracker.rig"+trackerPort+"/")
}

// share gives qBittorrent one torrent whose file is already there, and links Radarr to it.
func (s *stack) share(t *testing.T) {
	t.Helper()
	eventually(t, "qBittorrent to start", func() error { return qbittorrent.call(t, "GET", "/transfer/info", nil, nil) })
	data := bytes.Repeat([]byte("Made for the rig. "), 1<<16)
	if err := os.WriteFile(filepath.Join(s.dir, "library/torrents/rig.bin"), data, 0o644); err != nil { //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	s.addTorrent(t, "rig.bin", data, "")
	eventually(t, "qBittorrent to share its torrent through the VPN", func() error {
		var all []struct{ Name, State string }
		if err := qbittorrent.call(t, "GET", "/torrents/info", nil, &all); err != nil {
			return err
		}
		if len(all) != 1 || !strings.HasSuffix(all[0].State, "UP") {
			return fmt.Errorf("its torrents are %+v", all)
		}
		s.tracker.connections(t)
		s.tracker.mu.Lock()
		defer s.tracker.mu.Unlock()
		if s.tracker.announces == 0 {
			return errors.New("it hasn't told the tracker")
		}
		return nil
	})
	if out, err := s.reach(); err != nil {
		t.Fatalf("qBittorrent's container can't open the tracker through the VPN: %v\n%s", err, out)
	}
	eventually(t, "Radarr to accept qBittorrent", func() error {
		return radarr.call(t, "POST", "/downloadclient", object{
			"name": "qBittorrent", "enable": true, "protocol": "torrent", "priority": 1,
			"implementation": "QBittorrent", "configContract": "QBittorrentSettings",
			"fields": fields(object{"host": "gluetun", "port": 18080, "apiKey": qbittorrentKey, "movieCategory": "movies"}),
		}, nil)
	})
}

func (s *stack) addTorrent(t *testing.T, name string, data []byte, category string) {
	t.Helper()
	form := &bytes.Buffer{}
	parts := multipart.NewWriter(form)
	file, err := parts.CreateFormFile("torrents", "rig.torrent")
	if err == nil {
		_, err = file.Write(torrentOf(name, data))
	}
	if err := errors.Join(err, parts.WriteField("savepath", "/library/torrents"), parts.WriteField("category", category), parts.Close()); err != nil {
		t.Fatal(err)
	}
	s.post(t, "/torrents/add", parts.FormDataContentType(), form)
}

// torrentOf describes one file, for one private tracker.
func torrentOf(name string, data []byte) []byte {
	const piece = 256 << 10
	var hashes []byte
	for start := 0; start < len(data); start += piece {
		sum := sha1.Sum(data[start:min(start+piece, len(data))]) //nolint:gosec // The torrent format is built on it.
		hashes = append(hashes, sum[:]...)
	}
	announce := "http://tracker.rig" + trackerPort + "/announce"
	// The names inside each part have to be in order.
	return fmt.Appendf(nil, "d8:announce%d:%s4:infod6:lengthi%de4:name%d:%s12:piece lengthi%de6:pieces%d:%s7:privatei1eee",
		len(announce), announce, len(data), len(name), name, piece, len(hashes), hashes)
}

func (s *stack) post(t *testing.T, path, kind string, body io.Reader) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, qbittorrent.url+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", kind)
	req.Header.Set(qbittorrent.header, qbittorrent.login)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if answer, _ := io.ReadAll(res.Body); res.StatusCode >= 300 {
		t.Fatalf("qBittorrent answered %s to %s: %s", res.Status, path, answer)
	}
}

// saveTo changes where qBittorrent puts new downloads.
func (s *stack) saveTo(t *testing.T, folder string) {
	t.Helper()
	settings, err := json.Marshal(object{"save_path": folder})
	if err != nil {
		t.Fatal(err)
	}
	s.post(t, "/app/setPreferences", "application/x-www-form-urlencoded", strings.NewReader(url.Values{"json": {string(settings)}}.Encode()))
}

// links reports whether Radarr's container can really link a file from folder into the library.
func (s *stack) links(t *testing.T, folder string) bool {
	t.Helper()
	s.must(t, "docker", "exec", "rig-radarr", "touch", folder+"/probe")
	out, err := s.command("docker", "exec", "rig-radarr", "ln", folder+"/probe", "/library/probe")
	t.Logf("ln %s: %v %s", folder, err, out)
	s.must(t, "docker", "exec", "rig-radarr", "rm", "-f", folder+"/probe", "/library/probe")
	return err == nil
}

// noWayOut runs drop, which must take the VPN down. Nothing may then get out.
func (s *stack) noWayOut(t *testing.T, drop func()) {
	t.Helper()
	drop()
	time.Sleep(2 * time.Second) // Let what was already on its way arrive.
	before := s.tracker.connections(t)
	s.post(t, "/torrents/reannounce", "application/x-www-form-urlencoded", strings.NewReader("hashes=all"))
	if _, err := s.reach(); err == nil {
		t.Error("qBittorrent's container still opened the tracker")
	}
	if after := s.tracker.connections(t); after != before {
		t.Errorf("%d connections got out without the VPN", after-before)
	}
}

// gluetunIs waits for the health test in Gluetun's container. A dead WireGuard
// server says nothing, so Gluetun needs up to a minute to try and two to give up.
func (s *stack) gluetunIs(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Minute)
	for start := time.Now(); ; time.Sleep(2 * time.Second) {
		out, err := s.command("docker", "inspect", "--format", "{{.State.Health.Status}}", "rig-gluetun")
		if got := strings.TrimSpace(out); err == nil && got == want {
			t.Logf("Gluetun was %s after %s", want, time.Since(start).Round(time.Second))
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Gluetun is %s (%v), want %s", strings.TrimSpace(out), err, want)
		}
	}
}
