//go:build rig

package rig

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The rig is its own debrid service. It answers like Real-Debrid, for an account
// with one film. Decypharr can send its calls to a debrid service through a proxy,
// so the rig is that proxy too. It lets nothing through to anywhere else.
//
// Sources, read 22 December 2026:
//
//	https://api.real-debrid.com/
//	https://github.com/sirrobot01/decypharr/blob/d6f8df094dfe58eff16932f64c5e13bc24ae1d3a/pkg/debrid/providers/realdebrid/realdebrid.go
//	https://github.com/sirrobot01/decypharr/blob/d6f8df094dfe58eff16932f64c5e13bc24ae1d3a/internal/request/request.go
const (
	debridPort = ":18995"
	debridHost = "api.real-debrid.com:443"
	// debridFiles is the end of the name of every server that films come from.
	debridFiles = ".download.real-debrid.com"
	debridKey   = "rig-only-debrid" //nolint:gosec // It isn't a real secret.
	debridFilm  = "Debrid.Film.2019.720p.WEB-DL.x264-RIG"
	debridHash  = "0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a"
	// debridMount is where Decypharr mounts its films, in every container.
	debridMount = "/data/debrid/decypharr"
	// decyphered is where it does that in a stack that Croft built, below the stack's folder too.
	decyphered = "/data/streams/decypharr"
)

// A debrid is a debrid service with one account.
type debrid struct {
	film string
	// name is what the service calls the film.
	name string
	size int64
	// link names the film in the account, and download is where the film comes from.
	link, download string
	// certificate is for an app that checks whose certificate it gets. Decypharr doesn't.
	certificate string

	mu sync.Mutex
	// refuses means that it doesn't accept the key any more.
	refuses bool
	// empty means that the film isn't in the account until an app adds it.
	empty bool
	// holds makes it keep everybody waiting for the list of films, until it is closed.
	holds chan struct{}
	// strays are the places that an app tried to reach through the proxy, other than the service.
	strays []string
}

func (d *debrid) refuse(refuses bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refuses = refuses
}

// hold makes the service slow to list the films, and returns what ends that.
func (d *debrid) hold() (release func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	holds := make(chan struct{})
	d.holds = holds
	return sync.OnceFunc(func() { close(holds) })
}

// has says whether the film is in the account already.
func (d *debrid) has(film bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.empty = !film
}

func (d *debrid) waits(r *http.Request) {
	d.mu.Lock()
	holds := d.holds
	d.mu.Unlock()
	if holds == nil {
		return
	}
	select {
	case <-holds:
	case <-r.Context().Done():
	}
}

// certificate makes one for the names of the real service. No other program trusts it.
func certificate(t *testing.T) (tls.Certificate, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	about := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Croft's rig"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		DNSNames: []string{"api.real-debrid.com", "*" + debridFiles},
	}
	made, err := x509.CreateCertificate(rand.Reader, about, about, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{made}, PrivateKey: key}, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: made}))
}

func serveDebrid(t *testing.T, film, name, link, download string) *debrid {
	t.Helper()
	about, err := os.Stat(film)
	if err != nil {
		t.Fatal(err)
	}
	d := &debrid{film: film, name: name, size: about.Size(), link: link, download: download}
	own, text := certificate(t)
	d.certificate = text
	api := httptest.NewUnstartedServer(d.api())
	api.TLS = &tls.Config{Certificates: []tls.Certificate{own}, MinVersion: tls.VersionTLS12}
	api.StartTLS()
	t.Cleanup(api.Close)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", debridPort)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodConnect && (r.Host == debridHost || strings.HasSuffix(r.Host, debridFiles+":443")):
			tunnel(w, api.Listener.Addr().String())
		case r.Method != http.MethodConnect && r.URL.Path == "/d/film.mkv":
			http.ServeFile(w, r, d.film)
		default:
			d.mu.Lock()
			d.strays = append(d.strays, r.Method+" "+r.Host+r.URL.Path)
			d.mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
		}
	})}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	return d
}

// onlyIt fails the test if an app tried to reach another place through the proxy.
func (d *debrid) onlyIt(t *testing.T, app string) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.strays) > 0 {
		t.Errorf("%s also tried to reach %q", app, d.strays)
	}
}

// tunnel joins a caller to address, the way a proxy does for HTTPS.
func tunnel(w http.ResponseWriter, address string) {
	service, err := net.Dial("tcp", address) //nolint:noctx // It is the rig itself.
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer func() { _ = service.Close() }()
	caller, rest, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = caller.Close() }()
	_, _ = io.WriteString(caller, "HTTP/1.1 200 Connection established\r\n\r\n")
	go func() {
		_, _ = io.Copy(service, rest)
		_ = service.Close()
	}()
	_, _ = io.Copy(caller, service)
}

// api has the calls that an app makes for an account whose film is ready.
func (d *debrid) api() http.Handler {
	const day = "2026-12-01T00:00:00.000Z"
	link := "https://real-debrid.com/d/" + d.link
	film := object{
		"id": "RIG1", "filename": d.name, "original_filename": d.name, "hash": debridHash,
		"bytes": d.size, "original_bytes": d.size, "host": "real-debrid.com", "split": 2000, "progress": 100,
		"status": "downloaded", "added": day, "ended": day, "links": []string{link},
	}
	say := func(answer any) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(answer) }
	}
	// The next page of a list is empty.
	pages := func(first []any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Has("page") { // An app that asks by page wants to know how many there are.
				w.Header().Set("X-Total-Count", strconv.Itoa(len(first)))
			}
			if offset := r.URL.Query().Get("offset"); offset != "" && offset != "0" {
				say([]any{})(w, r)
				return
			}
			say(first)(w, r)
		}
	}
	mux := http.NewServeMux()
	mux.Handle("GET /rest/1.0/user", say(object{
		"id": 1, "username": "rig", "email": "rig@example.test", "points": 0, "locale": "en", "avatar": "",
		"type": "premium", "premium": 100000000, "expiration": "2030-01-01T00:00:00.000Z",
	}))
	films, nothing := pages([]any{film}), pages([]any{})
	mux.HandleFunc("GET /rest/1.0/torrents", func(w http.ResponseWriter, r *http.Request) {
		d.waits(r)
		d.mu.Lock()
		empty := d.empty
		d.mu.Unlock()
		if empty {
			nothing(w, r)
			return
		}
		films(w, r)
	})
	mux.HandleFunc("POST /rest/1.0/torrents/addMagnet", func(w http.ResponseWriter, r *http.Request) {
		d.has(true)
		w.WriteHeader(http.StatusCreated)
		say(object{"id": "RIG1", "uri": "https://" + debridHost + "/rest/1.0/torrents/info/RIG1"})(w, r)
	})
	info := object{"files": []object{{"id": 1, "path": "/" + d.name + ".mkv", "bytes": d.size, "selected": 1}}}
	for name, value := range film {
		info[name] = value
	}
	mux.Handle("GET /rest/1.0/torrents/info/RIG1", say(info))
	mux.Handle("GET /rest/1.0/torrents/activeCount", say(object{"nb": 0, "limit": 100}))
	mux.Handle("GET /rest/1.0/downloads", pages([]any{}))
	mux.Handle("GET /rest/1.0/traffic/details", say(object{}))
	mux.Handle("POST /rest/1.0/unrestrict/check", say(object{"link": link, "supported": 1}))
	unrestrict := say(object{
		"id": "RIGLINK", "filename": d.name + ".mkv", "mimeType": "video/x-matroska", "filesize": d.size, "link": link,
		"host": "real-debrid.com", "chunks": 8, "crc": 1, "download": d.download, "streamable": 1,
	})
	mux.Handle("POST /rest/1.0/unrestrict/link", unrestrict)
	mux.Handle("POST /rest/1.0/unrestrict/link/", unrestrict)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.Host, debridFiles) { // The address of a film is all that anybody needs.
			http.ServeFile(w, r, d.film)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		d.mu.Lock()
		refuses := d.refuses
		d.mu.Unlock()
		if refuses || r.Header.Get("Authorization") != "Bearer "+debridKey {
			w.WriteHeader(http.StatusUnauthorized)
			say(object{"error": "bad_token", "error_code": 8})(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// Decypharr streams films from a debrid service, beside a stack that has other
// sources too. A fault in it must not make Croft blame anything else.
func TestDecypharr(t *testing.T) {
	s := healthy(t)
	service := serveDebrid(t, filepath.Join(s.dir, "media/film.mkv"), debridFilm, "RIGFILM", "http://debrid.rig"+debridPort+"/d/film.mkv")
	s.startDecypharr(t)

	const (
		app      = "rig-decypharr"
		playback = "rig-jellyfin/plays-a-file@" + app
		reaches  = "rig-radarr/reaches-download-client@" + app
	)
	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for id, say := range map[string]string{
		app + "/answers":                 "Decypharr answers.",
		app + "/debrid-services":         "Decypharr could log in to its debrid services when it last asked them.",
		app + "/mount":                   "",
		"rig-jellyfin/sees-mount@" + app: "",
		playback:                         "Jellyfin can read Debrid Film (2019).",
		reaches:                          "Radarr can reach Decypharr.",
	} {
		if got, asked := results[id]; !asked || say != "" && got.Say != say {
			t.Errorf("%s says %q, want %q", id, got.Say, say)
		}
	}
	if got := r.says(); code != 0 || got != "Everything Croft checked is working. That includes reading part of a real film from each source." {
		t.Errorf("Croft says %q, with exit code %d", got, code)
	}
	if t.Failed() {
		return
	}

	// It is slow to give up on a film that it can't get.
	s.patience = time.Minute
	restart := func(t *testing.T) { s.compose(t, "--profile", "debrid", "restart", "decypharr") }
	if !s.findsEach(t, playback, []streamFault{
		{
			// Decypharr asks about its account when it starts.
			name: "the debrid service refuses the key",
			sabotage: func(t *testing.T) {
				service.refuse(true)
				restart(t)
				s.debridFilm(t) // It still lists the film, and its mount works.
			},
			repair:  func(*testing.T) { service.refuse(false) },
			problem: app + "/debrid-services",
			say:     "Decypharr can't log in to realdebrid. The service refuses its key, or Decypharr can't reach it.",
		},
		{
			name: "Decypharr is killed",
			sabotage: func(t *testing.T) {
				s.compose(t, "--profile", "debrid", "kill", "--signal", "SIGKILL", "decypharr")
			},
			repair:  func(t *testing.T) { s.followsAdvice(t, app+"/running") },
			problem: app + "/running", say: "The mount died because Decypharr stopped.",
		},
		{
			name: "its mount is gone, but it still runs",
			sabotage: func(t *testing.T) {
				s.must(t, "sudo", "-n", "umount", "--lazy", s.dir+"/mnt/debrid/decypharr")
			},
			repair:  restart,
			problem: app + "/mount", say: "Decypharr is running, but it hasn't mounted anything.",
		},
		{
			name: "Decypharr is on another network",
			sabotage: func(t *testing.T) {
				s.must(t, "docker", "network", "disconnect", "croft-rig_default", app)
				s.must(t, "docker", "network", "connect", "--alias", "decypharr", "croft-rig_island", app)
			},
			repair: func(t *testing.T) {
				s.must(t, "docker", "network", "disconnect", "croft-rig_island", app)
				s.must(t, "docker", "network", "connect", "--alias", "decypharr", "croft-rig_default", app)
			},
			problem: reaches, say: "Radarr can't reach Decypharr.",
			plays: true,
		},
	}) {
		return
	}
	service.onlyIt(t, "Decypharr")
}

// Somebody builds a stack with Decypharr. Radarr sends it a film, the debrid
// service has that one, and Jellyfin plays it through a link in the library.
func TestSetupDecypharr(t *testing.T) {
	const (
		app     = "croft-decypharr"
		release = "Sintel.2010.720p.WEB-DL.x264-RIG"
	)
	s, home := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.patience = time.Minute
	s.record(t, 310, 4) // Radarr takes a short copy of a 15 minute film for a sample.
	proxy := "http://" + s.gateway(t) + debridPort
	service := serveDebrid(t, filepath.Join(s.dir, "media/film.mkv"), release, "RIGFILM", proxy+"/d/film.mkv")
	service.has(false)
	// Croft's own Decypharr has no way to the rig's debrid service, so this Croft adds one. The rest is as it is.
	const key = `"api_key": "{debrid-account.token}"`
	s.must(t, "go", "build", "-overlay", s.changedPack(t, "decypharr", [2]string{regexp.QuoteMeta(key), key + `, "proxy": "` + proxy + `"`}), "-o", s.croft, "../cmd/croft")
	s.setPassword(t)

	s.want(t, home, "radarr, decypharr, jellyfin", "")
	out, err := s.terminal("Real-Debrid\n"+debridKey+"\n"+rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
	// Before the first question, the terminal repeats what the test types.
	_, says, _ := strings.Cut(out, "Croft needs your debrid service first")
	t.Logf("croft setup:\n%s", says)
	if err != nil {
		t.Fatalf("croft setup: %v\n%s", err, out)
	}
	for _, want := range []string{"SYS_ADMIN lets it do much of what root can do on this machine", "Your apps are running.", "asks for a key"} {
		if !strings.Contains(says, want) {
			t.Errorf("croft setup doesn't say %q", want)
		}
	}
	if strings.Contains(says, debridKey) {
		t.Error("Croft shows the key")
	}
	if found, _ := s.command("sudo", "-n", "grep", "--recursive", "--files-with-matches", "--fixed-strings", debridKey, s.dir+"/home", home+"/compose.yaml", home+"/croft.yaml"); found != "" {
		t.Errorf("the key is also in %s", found)
	}

	films := withKey("http://127.0.0.1:7878/api/v3", madeKey(t, home+"/settings/radarr/config/config.xml"))
	films.grab(t, release, "torrent", "magnet:?xt=urn:btih:"+debridHash+"&dn="+release+"&tr=http://tracker.example.test/announce")
	links, err := filepath.Glob(home + "/data/library/films/*/*.mkv")
	if err != nil || len(links) != 1 {
		t.Fatalf("the library has %q, %v", links, err)
	}
	// Every container has the mount at this path, so the link works in all of them.
	if target, err := os.Readlink(links[0]); err != nil || !strings.HasPrefix(target, decyphered+"/") {
		t.Errorf("the film in the library is a link to %q, %v", target, err)
	}
	s.write(t, "home/croft/keys.json", fmt.Sprintf(`{"croft-jellyfin": %q}`, setUpJellyfin(t, "http://127.0.0.1:8096", "/data/library/films", 1)))
	works := []string{app + "/debrid-services", app + "/mount", "croft-radarr/reaches-download-client@" + app, "croft-jellyfin/sees-mount@" + app, "croft-jellyfin/plays-a-file@" + app}
	s.expect(t, "the film to play", works, nil)
	// It leaves a dead mount behind. The apps that run must get the new one.
	s.must(t, "docker", "kill", app)
	s.must(t, "docker", "start", app)
	s.expect(t, "the film to play after Decypharr was killed", works, nil)

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
	if out, err := s.command("findmnt", home+decyphered); err == nil {
		t.Errorf("the mount is still there: %s", out)
	}
	service.onlyIt(t, "Decypharr")
}

// A streamFault breaks an app that streams films.
type streamFault struct {
	name             string
	sabotage, repair func(*testing.T)
	// problem is the only one, by ID.
	problem, say string
	// plays means that films from the app still do.
	plays bool
}

// findsEach checks that Croft names the cause of each fault, and blames nothing
// else for it. It stops when a repair fails, because the next result would then
// mean nothing.
func (s *stack) findsEach(t *testing.T, playback string, faults []streamFault) bool {
	t.Helper()
	for _, f := range faults {
		ok := t.Run(f.name, func(t *testing.T) {
			f.sabotage(t)
			var results map[string]result
			var r report
			eventually(t, "Croft to name the cause", func() error {
				if results, r, _ = s.check(t); results[f.problem].Status != "broken" {
					return errors.New(r.says())
				}
				return nil
			})
			if got := results[f.problem].Say; got != f.say {
				t.Errorf("%s says %q, want %q", f.problem, got, f.say)
			}
			for _, one := range r.Results {
				if one.Status == "broken" && one.ID != f.problem {
					t.Errorf("%s is a second problem: %s", one.ID, one.Say)
				}
			}
			if got := results[playback]; f.plays && got.Status != "ok" || !f.plays && (got.Status != "blocked" || got.BlockedBy != f.problem) {
				t.Errorf("%s is %s by %q", playback, got.Status, got.BlockedBy)
			}
			for _, id := range []string{"rig-jellyfin/plays-a-file", "rig-jellyfin/plays-a-file@rig-mount"} {
				if got := results[id]; got.Status != "ok" {
					t.Errorf("%s is %s (%s), want ok", id, got.Status, got.Say)
				}
			}
			f.repair(t)
			s.works(t, "again")
		})
		if !ok {
			return false
		}
	}
	return true
}

// followsAdvice runs the command that Croft gives for a problem.
func (s *stack) followsAdvice(t *testing.T, problem string) {
	t.Helper()
	results, _, _ := s.check(t)
	advice := results[problem].Fix.Command
	if advice == "" {
		t.Fatal("Croft gave no advice")
	}
	s.must(t, "sh", "-c", advice)
}

// startDecypharr starts Decypharr, links Radarr to it the way its own guide
// says, and puts its film in the library.
//
// https://github.com/sirrobot01/decypharr/tree/d6f8df094dfe58eff16932f64c5e13bc24ae1d3a/docs/src/content/docs/guides
func (s *stack) startDecypharr(t *testing.T) {
	t.Helper()
	const title = "library/films/Debrid Film (2019)"
	for _, folder := range []string{"config/decypharr", "mnt/debrid", "downloads/debrid/radarr", title} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	settings, err := json.Marshal(object{
		"use_auth": true, "download_folder": "/downloads/debrid",
		"debrids": []object{{"name": "realdebrid", "provider": "realdebrid", "api_key": debridKey, "proxy": "http://debrid.rig" + debridPort}},
		"mount":   object{"type": "dfs", "mount_path": debridMount, "dfs": object{"cache_dir": "/cache/films"}},
		// This would share what it knows about torrents with strangers, from peer to peer.
		"hearsay": object{"disabled": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "config/decypharr/config.json", string(settings))
	// Decypharr adds a token to this file, and Croft has to find it.
	s.write(t, "config/decypharr/auth.json", `{"token_only": true}`)
	s.compose(t, "--profile", "debrid", "up", "--detach", "--no-deps", "decypharr")

	inside := debridMount + strings.TrimPrefix(s.debridFilm(t), s.dir+"/mnt/debrid/decypharr")
	if err := os.Symlink(inside, filepath.Join(s.dir, title, "Debrid Film (2019).mkv")); err != nil {
		t.Fatal(err)
	}

	var auth struct {
		Token string `json:"api_token"`
	}
	eventually(t, "Decypharr to make a token", func() error {
		data, err := os.ReadFile(filepath.Join(s.dir, "config/decypharr/auth.json"))
		if err == nil {
			err = json.Unmarshal(data, &auth)
		}
		if err == nil && auth.Token == "" {
			err = errors.New("there is no token yet")
		}
		return err
	})
	eventually(t, "Radarr to accept Decypharr", func() error {
		return radarr.call(t, "POST", "/downloadclient", object{
			"name": "Decypharr", "enable": true, "protocol": "torrent", "priority": 2,
			"implementation": "QBittorrent", "configContract": "QBittorrentSettings",
			"fields": fields(object{"host": "decypharr", "port": 8282, "username": "http://radarr:7878", "password": auth.Token, "movieCategory": "radarr"}),
		}, nil)
	})
	// Radarr checks a new client by itself, five seconds later, and keeps the
	// answer for hours. If the test has just stopped Decypharr then, Radarr goes
	// on saying that it can't reach it. This makes Radarr do that check now.
	//
	// https://github.com/Radarr/Radarr/blob/af772b051ac27a0615c7f8b7f78622b6dc183be0/src/NzbDrone.Core/HealthCheck/HealthCheckService.cs
	radarr.run(t, "CheckHealth")

	s.findsThirdFilm(t)
}

// findsThirdFilm lets Jellyfin look at its library again. The film from the debrid
// service is the third one there.
func (s *stack) findsThirdFilm(t *testing.T) {
	t.Helper()
	var keys map[string]string
	data, err := os.ReadFile(s.keys)
	if err == nil {
		err = json.Unmarshal(data, &keys)
	}
	if err != nil {
		t.Fatal(err)
	}
	player := service{url: jellyfin, header: "Authorization", login: `MediaBrowser Token="` + keys["rig-jellyfin"] + `"`}
	player.must(t, "POST", "/Library/Refresh", nil, nil)
	eventually(t, "Jellyfin to add the film", func() error {
		var found struct{ TotalRecordCount int }
		err := player.call(t, "GET", "/Items?Recursive=true&IncludeItemTypes=Movie", nil, &found)
		if err == nil && found.TotalRecordCount != 3 {
			err = errors.New("it has " + strconv.Itoa(found.TotalRecordCount) + " films")
		}
		return err
	})
}

// debridFilm waits until the film is in Decypharr's mount, and returns its path.
func (s *stack) debridFilm(t *testing.T) string {
	t.Helper()
	var films []string
	eventually(t, "the film to appear in Decypharr's mount", func() (err error) {
		if films, err = filepath.Glob(s.dir + "/mnt/debrid/decypharr/__all__/*/*.mkv"); err != nil || len(films) != 1 {
			return fmt.Errorf("found %q, %w", films, cmp.Or(err, errors.New("want one")))
		}
		return nil
	})
	return films[0]
}
