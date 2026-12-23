package packs_test

// These run the real packs against ordinary stacks that once fooled Croft. They
// talk only to servers they start themselves.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

type m = map[string]any

const lan = "192.0.2.7" // This machine's address, from a range nobody uses.

// fake starts an app on ip:port (0 picks one) that wants key, and returns its port.
func fake(t *testing.T, ip string, port int, tls bool, h http.HandlerFunc) int {
	t.Helper()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(ip, strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(h)
	_ = s.Listener.Close()
	s.Listener = l
	if tls {
		s.StartTLS()
	} else {
		s.Start()
	}
	t.Cleanup(s.Close)
	return l.Addr().(*net.TCPAddr).Port
}

func answers(key string, a map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if key != "" && r.URL.Path != "/api/v1/settings/public" && r.Header.Get("X-Api-Key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := a[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}
}

func arr(name string, over map[string]string) map[string]string {
	a := map[string]string{
		"/api/v3/system/status": `{"appName":"` + name + `"}`, "/api/v3/health": "[]",
		"/api/v3/rootfolder":     `[{"path":"/films","accessible":true}]`,
		"/api/v3/downloadclient": "[]", "/api/v3/indexer": "[" + goodIndexer + "]",
	}
	for k, v := range over {
		a[k] = v
	}
	return a
}

func seerr(radarrs string) map[string]string {
	return map[string]string{
		"/api/v1/settings/public": `{"initialized":true}`, "/api/v1/settings/radarr": radarrs,
		"/api/v1/settings/sonarr": "[]", "/api/v1/settings/jellyfin": `{"name":"","ip":"","port":8096}`,
	}
}

// box describes a container. net "host" or "container:x" is a network mode.
func box(name, image, network, ip string, env ...string) m {
	c := m{
		"Id": "id-" + name, "Name": "/" + name, "State": m{"Running": true},
		"Config": m{"Image": image, "Env": env}, "HostConfig": m{"NetworkMode": network},
		"Mounts": []m{{"Source": "/nowhere/" + name, "Destination": "/config"}},
	}
	switch {
	case strings.HasPrefix(network, "container:"):
		c["NetworkSettings"] = m{"Networks": m{}}
	case network == "host": // What Docker returns for network_mode: host.
		c["NetworkSettings"] = m{"Networks": m{"host": m{"IPAddress": "", "Aliases": nil, "DNSNames": nil}}, "Ports": m{}}
	default:
		c["NetworkSettings"] = m{"Networks": m{network: m{"IPAddress": ip, "DNSNames": []string{name}}}, "Ports": m{}}
	}
	return c
}

func publish(c m, inside, outside int, hostIP string) {
	b := m{fmt.Sprintf("%d/tcp", inside): []m{{"HostIp": hostIP, "HostPort": strconv.Itoa(outside)}}}
	c["NetworkSettings"].(m)["Ports"] = b
	c["HostConfig"].(m)["PortBindings"] = b
}

type world struct {
	ports map[string]int // the default port of each app, by pack
	files map[string]string
	keys  map[string]string
	boxes []m
}

func (w world) config(t *testing.T) engine.Config {
	t.Helper()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	for i := range all {
		if all[i].Run != nil && all[i].API != nil {
			port, ok := w.ports[all[i].ID]
			if !ok {
				port = 1 // Never a real app.
			}
			all[i].Run.Ports = map[string]int{all[i].API.Port: port}
		}
	}
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			_ = json.NewEncoder(rw).Encode(w.boxes)
			return
		}
		for _, b := range w.boxes {
			if r.URL.Path == "/containers/"+b["Id"].(string)+"/json" {
				_ = json.NewEncoder(rw).Encode(b)
			}
		}
	}))
	_ = daemon.Listener.Close()
	daemon.Listener = l
	daemon.Start()
	t.Cleanup(daemon.Close)
	return engine.Config{
		Space: lotsOfRoom,
		Packs: all, Docker: docker.New(socket), Keys: w.keys,
		HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
		Addresses:  []net.IP{net.ParseIP(lan)},
		Dial: func(ctx context.Context, address string) error {
			// This machine can run a real stack, with every app on its usual port.
			_, port, _ := net.SplitHostPort(address)
			if number, err := strconv.Atoi(port); err != nil || number > 1023 && number < 32768 {
				t.Errorf("a test tried to connect to %s, where a real app could be", address)
				return errors.New("refused by the test")
			}
			connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
			if err != nil {
				return err
			}
			return connection.Close()
		},
		ReadKey: func(_ context.Context, root, _ string, source pack.KeySource) (string, appkey.State) {
			if code := w.files[filepath.Base(root)+" code"]; source.Format == "text" && code != "" {
				return code, appkey.Found
			}
			if key := w.files[filepath.Base(root)]; source.Format != "text" && key != "" && !strings.Contains(strings.ToLower(source.At), "port") {
				return key, appkey.Found
			}
			return "", appkey.Missing
		},
	}
}

func (w world) look(t *testing.T) map[string]engine.Result {
	t.Helper()
	report, err := engine.Check(t.Context(), w.config(t))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]engine.Result{}
	for _, r := range report.Results {
		found[r.ID] = r
	}
	for _, id := range slices.Sorted(func(yield func(string) bool) {
		for id := range found {
			if !yield(id) {
				return
			}
		}
	}) {
		r := found[id]
		t.Logf("%-50s %-8s %s %v by=%s", id, r.Status, r.Say, r.Evidence, r.BlockedBy)
	}
	return found
}

func expect(t *testing.T, got engine.Result, status pack.Status, say string) {
	t.Helper()
	if got.Status != status || say != "" && got.Say != say {
		t.Errorf("%s: got %s %q, want %s %q", got.ID, got.Status, got.Say, status, say)
	}
}

const (
	radarrImage = "lscr.io/linuxserver/radarr:latest"
	seerrImage  = "ghcr.io/seerr-team/seerr:latest"
	sabImage    = "lscr.io/linuxserver/sabnzbd:latest"
	qbitImage   = "lscr.io/linuxserver/qbittorrent:latest"
)

func client(host string, port int) map[string]string {
	return map[string]string{"/api/v3/downloadclient": fmt.Sprintf(`[{"enable":true,"name":"SABnzbd","fields":[{"name":"host","value":%q},{"name":"port","value":%d}]}]`, host, port)}
}

// Radarr quotes the address of a failed call, with the key in it.
func TestKeyInAnAppsMessage(t *testing.T) {
	const secret = "0f1e2d3c4b5a69788796a5b4c3d2e1f0" //nolint:gosec // It is made up.
	message := "Unable to communicate with SAB. Unable to connect to SABnzbd, HTTP request failed: [403:Forbidden] [GET] at [http://sab:8080/api?mode=queue&ma_password=hunter2&apikey=" + secret + "&output=json] or http://me:hunter2@sab"
	health, _ := json.Marshal([]m{{"source": "DownloadClientCheck", "type": "error", "message": message}, {"source": "UpdateCheck", "type": "warning", "message": "My key is " + ownKey}})
	results := check(t, "radarr", arr("Radarr", map[string]string{"/api/v3/health": string(health)}))
	out, _ := json.Marshal(results)
	for _, private := range []string{secret, "hunter2", ownKey} {
		if strings.Contains(string(out), private) {
			t.Errorf("%s is in the report: %s", private, out)
		}
	}
	if !strings.Contains(string(out), "403:Forbidden") {
		t.Errorf("the message lost its meaning: %s", out)
	}
}

// Radarr behind a proxy sends every other address to its URL base. An app that
// only speaks HTTPS isn't down either, but Croft can't check it yet.
func TestURLBaseAndHTTPS(t *testing.T) {
	port := fake(t, "127.7.0.1", 0, false, func(w http.ResponseWriter, r *http.Request) { // UrlBaseMiddleware.cs
		if path, ok := strings.CutPrefix(r.URL.Path, "/radarr"); ok {
			r.URL.Path = path
			answers("k", arr("Radarr", nil))(w, r)
			return
		}
		w.Header().Set("Location", "/radarr"+r.URL.Path)
		w.WriteHeader(http.StatusTemporaryRedirect)
	})
	sab := fake(t, "127.7.0.2", 0, true, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
	found := world{ports: map[string]int{"radarr": port, "sabnzbd": sab}, boxes: []m{
		box("radarr", radarrImage, "media", "127.7.0.1", "RADARR__AUTH__APIKEY=k"), box("sabnzbd", sabImage, "media", "127.7.0.2"),
	}}.look(t)
	expect(t, found["radarr/answers"], pack.OK, "Radarr answers.")
	expect(t, found["radarr/own-warnings"], pack.OK, "")
	expect(t, found["sabnzbd/answers"], pack.Unknown, "Something answers where SABnzbd should be, but Croft doesn't understand it.")
}

// Two working Radarrs on the machine's network, on different ports.
func TestTwoRadarrsOnHostNetwork(t *testing.T) {
	hd := fake(t, "127.0.0.1", 0, false, answers("key-hd", arr("Radarr", nil)))
	uhd := fake(t, "127.0.0.1", 0, false, answers("key-4k", arr("Radarr", nil)))
	list := fmt.Sprintf(`[{"name":"HD","hostname":%q,"port":%d,"apiKey":"key-hd"},{"name":"4K","hostname":%q,"port":%d,"apiKey":"key-4k"}]`, lan, hd, lan, uhd)
	sp := fake(t, "127.7.0.3", 0, false, answers("s", seerr(list)))
	found := world{ports: map[string]int{"radarr": hd, "seerr": sp}, boxes: []m{
		box("radarr-4k", radarrImage, "host", "", "RADARR__AUTH__APIKEY=key-4k", "RADARR__SERVER__PORT="+strconv.Itoa(uhd)),
		box("radarr-hd", radarrImage, "host", "", "RADARR__AUTH__APIKEY=key-hd"),
		box("seerr", seerrImage, "media", "127.7.0.3", "API_KEY=s"),
	}}.look(t)
	expect(t, found["seerr/reaches-film-manager@radarr-4k"], pack.OK, "")
	expect(t, found["seerr/reaches-film-manager@radarr-hd"], pack.OK, "")
}

// SABnzbd and qBittorrent share a VPN container's network. If Croft can't tell
// that they use different ports, it must not send one app's key to the other.
func TestSharedVPN(t *testing.T) {
	for _, moved := range []bool{true, false} {
		sharedVPN(t, moved)
	}
}

func sharedVPN(t *testing.T, moved bool) {
	t.Helper()
	var sent []string
	// qBittorrent moved to another port. SABnzbd holds the port that both packs name.
	shared := fake(t, "127.7.0.4", 0, false, func(w http.ResponseWriter, r *http.Request) {
		if key := r.Header.Get("Authorization"); key != "" {
			sent = append(sent, key)
		}
		answers("", map[string]string{"/api": `{"version":"5.2.0"}`})(w, r)
	})
	rp := fake(t, "127.7.0.5", 0, false, answers("r", arr("Radarr", client("gluetun", shared))))
	other := fake(t, "127.7.0.4", 0, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer qbt-secret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		answers("", map[string]string{"/api/v2/app/webapiVersion": "2.15.1", "/api/v2/transfer/info": `{"connection_status":"connected"}`, "/api/v2/torrents/info": "[]"})(w, r)
	})
	var env []string
	want, status := "qBittorrent answers.", pack.OK
	if moved {
		env = []string{"WEBUI_PORT=" + strconv.Itoa(other)}
	} else {
		want, status = "Croft can't reach qBittorrent to ask.", pack.Unknown
	}
	found := world{ports: map[string]int{"radarr": rp, "sabnzbd": shared, "qbittorrent": shared}, files: map[string]string{"qbittorrent": "qbt-secret"}, boxes: []m{
		box("gluetun", "qmcgaw/gluetun", "media", "127.7.0.4"),
		box("qbittorrent", qbitImage, "container:id-gluetun", "", env...),
		box("sabnzbd", sabImage, "container:id-gluetun", ""),
		box("radarr", radarrImage, "media", "127.7.0.5", "RADARR__AUTH__APIKEY=r"),
	}}.look(t)
	expect(t, found["qbittorrent/answers"], status, want)
	if len(sent) > 0 {
		t.Errorf("SABnzbd got qBittorrent's key: %q", sent)
	}
}

// Radarr's key comes from a secret file, so config.xml holds an old one. Seerr's key is the right one.
func TestOldKeyInFile(t *testing.T) {
	rp := fake(t, "127.7.0.6", 0, false, answers("real", arr("Radarr", nil)))
	sp := fake(t, "127.7.0.7", 0, false, answers("s", seerr(fmt.Sprintf(`[{"name":"HD","hostname":"radarr","port":%d,"apiKey":"real"}]`, rp))))
	found := world{ports: map[string]int{"radarr": rp, "seerr": sp}, files: map[string]string{"radarr": "old"}, boxes: []m{
		box("radarr", radarrImage, "media", "127.7.0.6", "FILE__RADARR__AUTH__APIKEY=/run/secrets/radarr"),
		box("seerr", seerrImage, "media", "127.7.0.7", "API_KEY=s"),
	}}.look(t)
	expect(t, found["radarr/answers"], pack.Unknown, "Radarr didn't accept Croft's key.")
	if got := found["seerr/reaches-film-manager@radarr"]; got.Status == pack.Broken {
		t.Errorf("Croft blames Seerr: %+v", got)
	}
}

// On the machine's own network there are no container names.
func TestNamesOnHostNetwork(t *testing.T) {
	sab := fake(t, "127.0.0.1", 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
	rp := fake(t, "127.0.0.1", 0, false, answers("r", arr("Radarr", client("sabnzbd", sab))))
	found := world{ports: map[string]int{"radarr": rp, "sabnzbd": sab}, boxes: []m{
		box("radarr", radarrImage, "host", "", "RADARR__AUTH__APIKEY=r"), box("sabnzbd", sabImage, "host", ""),
	}}.look(t)
	expect(t, found["radarr/reaches-download-client"], pack.Unknown, "Croft can't tell whether Radarr can reach SABnzbd.")
}

// The port is open only to this machine, or the name doesn't exist on Linux.
func TestPublishedOnLoopback(t *testing.T) {
	for _, host := range []string{lan, "host.docker.internal"} {
		sab := fake(t, "127.7.0.8", 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
		rp := fake(t, "127.7.0.9", 0, false, answers("r", arr("Radarr", client(host, 8080))))
		s := box("sabnzbd", sabImage, "media", "127.7.0.8")
		publish(s, sab, 8080, "127.0.0.1")
		found := world{ports: map[string]int{"radarr": rp, "sabnzbd": sab}, boxes: []m{
			box("radarr", radarrImage, "media", "127.7.0.9", "RADARR__AUTH__APIKEY=r"), s,
		}}.look(t)
		if host == lan {
			expect(t, found["radarr/reaches-download-client@sabnzbd"], pack.Broken, "Radarr can't reach SABnzbd.")
		} else {
			expect(t, found["radarr/reaches-download-client"], pack.Unknown, "Croft can't tell whether Radarr can reach SABnzbd.")
		}
	}
}

// An indexer that is switched off.
func TestDisabledIndexer(t *testing.T) {
	rp := fake(t, "127.7.0.10", 0, false, answers("r", arr("Radarr", map[string]string{"/api/v3/indexer": `[{"name":"Old Jackett","implementation":"Torznab","enableRss":false,"enableAutomaticSearch":false,"enableInteractiveSearch":false,"fields":[{"name":"baseUrl","value":"http://localhost:9117/api"}]},` + goodIndexer + `]`})))
	found := world{ports: map[string]int{"radarr": rp}, boxes: []m{box("radarr", radarrImage, "media", "127.7.0.10", "RADARR__AUTH__APIKEY=r")}}.look(t)
	if got, ok := found["radarr/reaches-indexer-manager"]; ok {
		t.Errorf("Croft reports it: %+v", got)
	}
	expect(t, found["radarr/indexers"], pack.OK, "")
}

// A container on a macvlan network, which this machine can't reach, and a bridge, which it can.
func TestSeveralNetworks(t *testing.T) {
	rp := fake(t, "127.7.0.11", 0, false, answers("r", arr("Radarr", nil)))
	r := box("radarr", radarrImage, "media", "127.7.0.11", "RADARR__AUTH__APIKEY=r")
	// Nothing listens there, as with a macvlan address seen from its own host.
	r["NetworkSettings"].(m)["Networks"].(m)["br0"] = m{"IPAddress": "127.7.0.99", "DNSNames": []string{"radarr"}}
	found := world{ports: map[string]int{"radarr": rp}, boxes: []m{r}}.look(t)
	expect(t, found["radarr/answers"], pack.OK, "")
}

// SABnzbd stopped, and Radarr uses this machine's address for it.
func TestStoppedBehindPublishedPort(t *testing.T) {
	over := client(lan, 8080)
	over["/api/v3/health"] = "[" + badClient + "]"
	rp := fake(t, "127.7.0.12", 0, false, answers("r", arr("Radarr", over)))
	s := box("sabnzbd", sabImage, "media", "")
	publish(s, 8080, 8080, "")
	s["NetworkSettings"].(m)["Ports"] = m{} // Docker empties it when a container stops.
	s["State"] = m{"ExitCode": 1}
	found := world{ports: map[string]int{"radarr": rp, "sabnzbd": 8080}, boxes: []m{
		box("radarr", radarrImage, "media", "127.7.0.12", "RADARR__AUTH__APIKEY=r"), s,
	}}.look(t)
	expect(t, found["sabnzbd/running"], pack.Broken, "")
	expect(t, found["radarr/reaches-download-client@sabnzbd"], engine.Blocked, "")
	expect(t, found["radarr/download-clients"], engine.Blocked, "")
}

// extra_hosts gives the name an address, so no shared network is needed.
func TestExtraHosts(t *testing.T) {
	sab := fake(t, "127.7.0.13", 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
	rp := fake(t, "127.7.0.14", 0, false, answers("r", arr("Radarr", client("sabnzbd", sab))))
	r := box("radarr", radarrImage, "media", "127.7.0.14", "RADARR__AUTH__APIKEY=r")
	r["HostConfig"].(m)["ExtraHosts"] = []string{"sabnzbd:" + lan}
	s := box("sabnzbd", sabImage, "downloads", "127.7.0.13")
	publish(s, sab, sab, "")
	found := world{ports: map[string]int{"radarr": rp, "sabnzbd": sab}, boxes: []m{r, s}}.look(t)
	expect(t, found["radarr/reaches-download-client@sabnzbd"], pack.OK, "Radarr can reach SABnzbd.")
}

// A long message is cut before the key is hidden, so part of the key stays.
func TestKeyAtTheCut(t *testing.T) {
	message := strings.Repeat("a long message ", 12) + " key " + ownKey + " was refused by the server"
	health, _ := json.Marshal([]m{{"source": "UpdateCheck", "type": "warning", "message": message}})
	out, _ := json.Marshal(check(t, "radarr", arr("Radarr", map[string]string{"/api/v3/health": string(health)})))
	for n := len(ownKey); n >= 6; n-- {
		if strings.Contains(string(out), ownKey[:n]) {
			t.Fatalf("the report holds the first %d of the key's %d characters", n, len(ownKey))
		}
	}
}

// Radarr and an indexer proxy that Croft doesn't know share a VPN container's
// network. This machine reaches them only through published ports, as with
// Docker without root, where container addresses don't work from outside.
func TestListensOnTheWrongMachine(t *testing.T) {
	inside := fake(t, "127.7.0.20", 0, false, answers("r", nil)) // Only finds a free port number.
	rp := fake(t, "127.0.0.1", 0, false, answers("r", arr("Radarr", map[string]string{"/api/v3/indexer": fmt.Sprintf(
		`[{"name":"Jackett","implementation":"Torznab","enableRss":true,"fields":[{"name":"baseUrl","value":"http://localhost:%d/api"}]}]`, inside)})))
	vpn := box("gluetun", "qmcgaw/gluetun", "media", "127.7.0.98") // Nothing answers there from this machine.
	publish(vpn, rp, rp, "")
	found := world{ports: map[string]int{"radarr": rp}, boxes: []m{
		vpn, box("jackett", "linuxserver/jackett", "container:id-gluetun", ""),
		box("radarr", radarrImage, "container:id-gluetun", "", "RADARR__AUTH__APIKEY=r"),
	}}.look(t)
	expect(t, found["radarr/answers"], pack.OK, "")
	if got := found["radarr/reaches-indexer-manager"]; got.Status == pack.Broken {
		t.Errorf("Croft can't see that port from here, but says: %s %v", got.Say, got.Evidence)
	}
}
