//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// olderProwlarr is a real release, read from ghcr.io on 22 December 2026.
var olderProwlarr = [2]string{"3.0.2.5780-ls169", "sha256:45117ba8439e2337a92ffe38a451a4dafc0be771754d05d88cdf102419d09646"}

// olderPack makes a pack with another version, and the file that tells Go to
// build with it. It returns that file.
func (s *stack) olderPack(t *testing.T, id string, version [2]string) string {
	t.Helper()
	return s.changedPack(t, id, [2]string{`(?m)^  version: .*\n  digest: .*$`, "  version: " + version[0] + "\n  digest: " + version[1]})
}

// changedPack does the same for any other change. Each one is a pattern that has to
// be in the pack once, and the text that takes its place.
func (s *stack) changedPack(t *testing.T, id string, changes ...[2]string) string {
	t.Helper()
	file, err := filepath.Abs("../packs/" + id + "/pack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(file) //nolint:gosec // It is one of our packs.
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range changes {
		pattern := regexp.MustCompile(change[0])
		if n := len(pattern.FindAll(text, -1)); n != 1 {
			t.Fatalf("the pack has %q %d times", change[0], n)
		}
		text = pattern.ReplaceAllLiteral(text, []byte(change[1]))
	}
	s.write(t, "changed.yaml", string(text))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{file: s.dir + "/changed.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "overlay.json", string(overlay))
	return s.dir + "/overlay.json"
}

// building makes a folder where Croft can build a stack of its own, and cleans
// up afterwards.
func building(t *testing.T, folders ...string) (s *stack, home string) {
	t.Helper()
	s = &stack{dir: t.TempDir(), propagation: "rslave"}
	// Croft looks for the keys here by itself.
	s.croft, s.keys = s.dir+"/croft", s.dir+"/home/croft/keys.json"
	home = s.dir + "/media"
	for _, folder := range append(folders, "media", "home/croft") {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	s.write(t, "home/croft/keys.json", "{}")
	t.Cleanup(func() {
		s.stop(t)
		if out, err := s.command("sudo", "-n", "rm", "-rf", home); err != nil {
			t.Errorf("can't clean up: %v\n%s", err, out)
		}
	})
	s.takesDown(t, home)
	return s, home
}

// takesDown removes the stack that Croft builds in a folder when the test ends,
// also after a failure. What is below the folder can be deleted then.
func (s *stack) takesDown(t *testing.T, folder string) {
	t.Helper()
	t.Cleanup(func() {
		// A mount can outlive the container that made it. This fails when there is none.
		defer func() {
			for _, mount := range []string{streamed, shown, decyphered} {
				_, _ = s.command("sudo", "-n", "umount", "--lazy", folder+mount)
			}
		}()
		file := folder + "/compose.yaml"
		if _, err := os.Stat(file); err != nil {
			return
		}
		if t.Failed() {
			out, _ := s.command("docker", "compose", "--file", file, "logs", "--tail", "60")
			t.Log(out)
		}
		if out, err := s.command("docker", "compose", "--file", file, "down", "--timeout", "5"); err != nil {
			t.Errorf("can't remove the new stack: %v\n%s", err, out)
		}
	})
}

// want writes croft.yaml.
func (s *stack) want(t *testing.T, home, apps, more string) {
	t.Helper()
	s.write(t, "croft.yaml", fmt.Sprintf("format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s]\n%s\n", home, os.Getuid(), os.Getgid(), apps, more))
}

// setUp changes croft.yaml, and lets Croft build what it says.
func (s *stack) setUp(t *testing.T, home, apps, more string) string {
	t.Helper()
	s.want(t, home, apps, more)
	out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
	if err != nil {
		t.Fatalf("croft setup with %s: %v\n%s", apps, err, out)
	}
	t.Log(out)
	return out
}

// held says whether Radarr or Sonarr keeps a download client and sends it nothing new.
func held(t *testing.T, home, app, client string) bool {
	t.Helper()
	port := map[string]string{"radarr": "7878", "sonarr": "8989"}[app]
	var clients []struct {
		Name   string
		Enable bool
		Tags   []int
	}
	withKey("http://127.0.0.1:"+port+"/api/v3", madeKey(t, home+"/settings/"+app+"/config/config.xml")).must(t, "GET", "/downloadclient", nil, &clients)
	for _, c := range clients {
		if c.Name == client {
			if !c.Enable {
				t.Errorf("%s has %s switched off, so it forgets what is downloading", app, client)
			}
			return len(c.Tags) == 1
		}
	}
	t.Errorf("%s has no %s", app, client)
	return false
}

// expect waits until these results are ok, and those aren't there any more.
func (s *stack) expect(t *testing.T, what string, there, gone []string) {
	t.Helper()
	eventually(t, what, func() error {
		results, _, _ := s.check(t)
		var wrong []error
		for _, id := range there {
			if got := results[id]; got.Status != "ok" {
				wrong = append(wrong, fmt.Errorf("%s is %q (%s %q)", id, got.Status, got.Say, got.Evidence))
			}
		}
		for _, id := range gone {
			if got, still := results[id]; still {
				wrong = append(wrong, fmt.Errorf("%s is still there: %s", id, got.Say))
			}
		}
		return errors.Join(wrong...)
	})
}

// allGone checks that no container of the new stack is left.
func (s *stack) allGone(t *testing.T) {
	t.Helper()
	if left, err := s.command("docker", "ps", "--all", "--quiet", "--filter", "label=com.docker.compose.project=croft"); err != nil || strings.TrimSpace(left) != "" {
		t.Errorf("containers are left: %s %v", left, err)
	}
}

// gateway is this machine's address, as the containers of a new stack see it.
func (s *stack) gateway(t *testing.T) string {
	t.Helper()
	out, err := s.command("docker", "network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

// setPassword sets the password that approves changes.
func (s *stack) setPassword(t *testing.T) {
	t.Helper()
	if out, err := s.terminal(rigCroftPassword+"\n"+rigCroftPassword+"\n", "password"); err != nil {
		t.Fatalf("croft password: %v\n%s", err, out)
	}
}

// Croft builds a whole stack in an empty folder, from the short file that a
// person writes. Then it takes the stack away again.
func TestSetup(t *testing.T) {
	s, home := building(t, "config/wireguard/wg_confs", "downloads", "small")
	// The Croft that builds the stack knows an older Prowlarr than the one that updates it.
	s.must(t, "go", "build", "-overlay", s.olderPack(t, "prowlarr", olderProwlarr), "-o", s.croft, "../cmd/croft")

	// The VPN provider is the rig's own server, as in the other tests.
	s.setUpVPN(t)
	s.tracker = serveTracker(t)
	_, _ = s.command("sudo", "-n", "modprobe", "wireguard")
	s.compose(t, "up", "--detach", "--wait", "wireguard")
	gateway := s.gateway(t)

	s.want(t, home, "seerr, sonarr, radarr, prowlarr, sabnzbd, qbittorrent, gluetun, jellyfin", "")
	s.setPassword(t)
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml"); err == nil || !strings.Contains(out, home+"/gluetun.env") {
		t.Fatalf("Croft didn't ask for the VPN's settings: %v\n%s", err, out)
	}
	s.write(t, "media/gluetun.env", fmt.Sprintf(`VPN_SERVICE_PROVIDER=custom
VPN_TYPE=wireguard
WIREGUARD_ENDPOINT_IP=%[1]s
WIREGUARD_ENDPOINT_PORT=51820
WIREGUARD_PRIVATE_KEY=%[2]s
WIREGUARD_PUBLIC_KEY=%[3]s
WIREGUARD_ADDRESSES=10.99.0.2/32
HEALTH_TARGET_ADDRESSES=%[1]s%[4]s
HEALTH_ICMP_TARGET_IPS=10.99.0.1
DNS_SERVER=off
BLOCK_MALICIOUS=off
PUBLICIP_ENABLED=off
VERSION_INFORMATION=off
`, gateway, s.vpn.clientPrivate, s.vpn.serverPublic, trackerPort))

	out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
	t.Log(out)
	if err != nil || !strings.Contains(out, "Your apps are running.") {
		t.Fatalf("croft setup: %v", err)
	}
	linked := []string{
		"croft-radarr/reaches-download-client@croft-sabnzbd", "croft-radarr/reaches-download-client@croft-qbittorrent", "croft-radarr/hardlinks@croft-qbittorrent", "croft-radarr/root-folders",
		"croft-sonarr/reaches-download-client@croft-sabnzbd", "croft-sonarr/reaches-download-client@croft-qbittorrent", "croft-sonarr/hardlinks@croft-qbittorrent", "croft-sonarr/root-folders",
		"croft-prowlarr/reaches-film-manager@croft-radarr", "croft-prowlarr/reaches-series-manager@croft-sonarr",
		"croft-qbittorrent/through-vpn", "croft-qbittorrent/answers", "croft-gluetun/connected", "croft-sabnzbd/answers", "croft-jellyfin/answers", "croft-seerr/answers",
	}
	s.expect(t, "every link to work", linked, nil)
	// Croft says that Radarr can link what qBittorrent saves. The kernel has to agree.
	s.must(t, "docker", "exec", "--user", fmt.Sprint(os.Getuid()), "croft-qbittorrent", "touch", "/data/downloads/torrents/probe")
	s.must(t, "docker", "exec", "--user", fmt.Sprint(os.Getuid()), "croft-radarr", "ln", "/data/downloads/torrents/probe", "/data/library/films/probe")

	// A second time, there is nothing left to do.
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml"); err != nil {
		t.Errorf("croft setup, again: %v\n%s", err, out)
	}

	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	image := func() string {
		out, err := s.command("docker", "inspect", "--format", "{{.Config.Image}}", "croft-prowlarr")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return strings.TrimSpace(out)
	}
	before := image()
	if out, err := s.terminal(rigCroftPassword+"\n", "update", "croft-prowlarr"); err != nil || image() == before {
		t.Errorf("croft update croft-prowlarr: %v, and it runs %s\n%s", err, image(), out)
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || image() != before {
		t.Errorf("croft undo of the update: %v, and it runs %s\n%s", err, image(), out)
	}

	usenet := []string{"croft-sabnzbd/answers", "croft-radarr/reaches-download-client@croft-sabnzbd", "croft-sonarr/reaches-download-client@croft-sabnzbd"}
	torrents := []string{"croft-radarr/reaches-download-client@croft-qbittorrent", "croft-sonarr/reaches-download-client@croft-qbittorrent", "croft-qbittorrent/through-vpn"}
	s.setUp(t, home, "seerr, sonarr, radarr, prowlarr, sabnzbd, qbittorrent, gluetun, jellyfin", "no_new_downloads: [sabnzbd]")
	for _, app := range []string{"radarr", "sonarr"} {
		if held(t, home, app, "SABnzbd") != true {
			t.Errorf("no new downloads: %s has the wrong tags for SABnzbd", app)
		}
	}
	s.expect(t, "SABnzbd to get nothing new, and still be followed", append(usenet, torrents...), nil)
	// One way to download less, and two more media servers. The apps that stay keep their ports.
	s.setUp(t, home, "seerr, sonarr, radarr, prowlarr, qbittorrent, gluetun, jellyfin, emby, plex", "")
	s.expect(t, "SABnzbd to be gone, torrents to work and two more media servers", append(torrents, "croft-emby/answers", "croft-plex/answers", "croft-jellyfin/answers"), usenet)
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of a change: %v\n%s", err, out)
	}
	s.expect(t, "SABnzbd to be back, and the new servers gone", append(usenet, torrents...), []string{"croft-emby/answers", "croft-plex/answers"})
	for _, app := range []string{"radarr", "sonarr"} {
		if held(t, home, app, "SABnzbd") != true {
			t.Errorf("SABnzbd is back: %s has the wrong tags for SABnzbd", app)
		}
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of no new downloads: %v\n%s", err, out)
	}
	for _, app := range []string{"radarr", "sonarr"} {
		if held(t, home, app, "SABnzbd") != false {
			t.Errorf("new downloads again: %s has the wrong tags for SABnzbd", app)
		}
	}

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
	if _, err := os.Stat(home + "/data/library/films/probe"); err != nil {
		t.Errorf("undo touched the library: %v", err)
	}

	// The VPN can get its login from the file that a provider offers. Croft puts
	// the file here for a person who builds the stack on the page.
	s.must(t, "mkdir", "-p", home+"/settings/gluetun/config/wireguard")
	s.write(t, "media/settings/gluetun/config/wireguard/wg0.conf", fmt.Sprintf(
		"[Interface]\nPrivateKey = %s\nAddress = 10.99.0.2/32\n\n[Peer]\nPublicKey = %s\nAllowedIPs = 0.0.0.0/0\nEndpoint = %s:51820\n",
		s.vpn.clientPrivate, s.vpn.serverPublic, gateway))
	details, err := os.ReadFile(home + "/gluetun.env") //nolint:gosec // The test wrote it.
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "media/gluetun.env", regexp.MustCompile(`(?m)^WIREGUARD_.*\n`).ReplaceAllString(string(details), ""))
	s.setUp(t, home, "radarr, prowlarr, qbittorrent, gluetun, jellyfin", "")
	s.expect(t, "the VPN to connect with the provider's file", []string{"croft-gluetun/connected", "croft-qbittorrent/through-vpn"}, nil)
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
	s.setsUpOnThePage(t)
}

// Somebody has made a stack by hand, with the usual names and ports. Croft
// builds a new one beside it, and leaves the other one alone.
func TestSetupBesideAnotherStack(t *testing.T) {
	s, home := building(t, "other")
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)

	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	others := []string{"radarr", "prowlarr", "jellyfin"}
	t.Cleanup(func() {
		if out, err := s.command("docker", append([]string{"rm", "--force", "--volumes"}, others...)...); err != nil {
			t.Errorf("can't remove the other stack: %v\n%s", err, out)
		}
	})
	// They only have to be there, so none of them runs its app. Jellyfin is stopped, and still wants its port.
	for name, port := range map[string]string{"radarr": "7878", "prowlarr": "9696", "jellyfin": "8096"} {
		app := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.ID == name })].Run
		do := []string{"run", "--detach"}
		if name == "jellyfin" {
			do = []string{"create"}
		}
		s.must(t, "docker", append(do, "--name", name, "--label", "croft.rig=true", "--publish", port+":"+port, "--volume", s.dir+"/other:/data",
			"--entrypoint", "sleep", app.Image+":"+app.Version+"@"+app.Digest, "infinity")...)
	}
	state := func() string {
		t.Helper()
		out, err := s.command("docker", append([]string{"inspect", "--format", "{{.Name}} {{.Id}} {{.State.Status}} {{.State.StartedAt}} {{.RestartCount}}"}, others...)...)
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return out
	}
	before := state()
	asks := func(when string) {
		t.Helper()
		if out, err := s.command(s.croft, "check"); err == nil || !strings.Contains(out, "croft use --all") {
			t.Errorf("%s, croft check looked without asking: %v\n%s", when, err, out)
		}
	}
	asks("before")

	s.want(t, s.dir+"/other/new", "radarr, prowlarr, sabnzbd, jellyfin", "")
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml"); err == nil || !strings.Contains(out, "uses "+s.dir+"/other") {
		t.Errorf("Croft would build inside the other stack's folder: %v\n%s", err, out)
	}
	out := s.setUp(t, home, "radarr, prowlarr, sabnzbd, jellyfin", "")
	for _, want := range []string{"http://localhost:7879", "http://localhost:9697", "http://localhost:8097"} {
		if !strings.Contains(out, want) {
			t.Errorf("the plan doesn't say %s", want)
		}
	}
	s.expect(t, "the new stack to work", []string{
		"croft-radarr/reaches-download-client@croft-sabnzbd", "croft-prowlarr/reaches-film-manager@croft-radarr", "croft-jellyfin/answers",
	}, nil)
	results, r, _ := s.check(t)
	for id := range results {
		if !strings.HasPrefix(id, "croft-") {
			t.Errorf("Croft looked at the other stack: %s", id)
		}
	}
	if len(r.NotChecked) > 0 {
		t.Errorf("Croft names containers of the other stack: %q", r.NotChecked)
	}
	if now := state(); now != before {
		t.Errorf("building a stack changed the other one from\n%sto\n%s", before, now)
	}

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
	if now := state(); now != before {
		t.Errorf("croft undo changed the other stack from\n%sto\n%s", before, now)
	}
	asks("afterwards")
}

// A provider is a usenet server in the settings of an app.
type provider struct {
	Host                  string
	Connections, Priority int
}

// another is a second address of this machine. The rig's provider and indexer
// answer at every address, so to an app this is another provider.
func another(t *testing.T, first string) string {
	t.Helper()
	all, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if at, ok := a.(*net.IPNet); ok && at.IP.To4() != nil && !at.IP.IsLoopback() && at.IP.String() != first {
			return at.IP.String()
		}
	}
	t.Fatal("this machine has only one address, and the rig needs two providers")
	return ""
}

// hasProviders compares the providers in an app with want, the main one first.
func hasProviders(t *testing.T, app string, got []provider, want ...provider) {
	t.Helper()
	slices.SortFunc(got, func(a, b provider) int { return a.Priority - b.Priority })
	if !slices.Equal(got, want) {
		t.Errorf("%s has the providers %+v, want %+v", app, got, want)
	}
}

// inSABnzbd reads SABnzbd's servers.
// https://sabnzbd.org/wiki/configuration/5.0/api, under "get_config".
func inSABnzbd(t *testing.T, folder string) []provider {
	t.Helper()
	settings, err := os.ReadFile(folder + "/settings/sabnzbd/config/sabnzbd.ini") //nolint:gosec // The test chose the folder.
	if err != nil {
		t.Fatal(err)
	}
	key := regexp.MustCompile(`(?m)^api_key = (\w+)$`).FindSubmatch(settings)
	if key == nil {
		t.Fatal("SABnzbd has no key")
	}
	var found struct{ Config struct{ Servers []provider } }
	service{url: "http://127.0.0.1:8080"}.must(t, "GET", "/api?mode=get_config&section=servers&output=json&apikey="+string(key[1]), nil, &found)
	return found.Config.Servers
}

// inInfiniDysk signs in to InfiniDysk with the login from the page, and reads its providers.
func inInfiniDysk(t *testing.T) []provider {
	t.Helper()
	const page = "http://127.0.0.1:3000/api/v1"
	account, err := json.Marshal(object{"username": rigUser, "password": rigPassword})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, page+"/auth/login", bytes.NewReader(account))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNoContent || len(res.Cookies()) != 1 {
		t.Fatalf("InfiniDysk doesn't know the login from the page: %s", res.Status)
	}
	cookie := res.Cookies()[0]
	var found struct {
		Settings struct {
			Providers []struct {
				Hostname       string
				Connections    int `json:"max_connections"`
				Port, Priority int
			}
		}
	}
	service{url: page, header: "Cookie", login: cookie.Name + "=" + cookie.Value}.must(t, "GET", "/settings", nil, &found)
	var got []provider
	for _, p := range found.Settings.Providers {
		if p.Port != 119 {
			t.Errorf("InfiniDysk has %s on port %d", p.Hostname, p.Port)
		}
		got = append(got, provider{p.Hostname, p.Connections, p.Priority})
	}
	return got
}

// setsUpOnThePage builds a stack with nothing but the page, and takes it away again.
func (s *stack) setsUpOnThePage(t *testing.T) {
	t.Helper()
	p := s.opens(t)
	var choices struct {
		Why  string
		Apps []struct{ ID string }
	}
	if code, text := p.ask(t, "GET", "/api/setup", "", ""); code != 200 || json.Unmarshal([]byte(text), &choices) != nil || choices.Why != "" || len(choices.Apps) < 9 {
		t.Fatalf("what a new stack can have: %d %s", code, text)
	}
	// Croft encrypts what it sends to a provider on any port but this one.
	host := s.gateway(t)
	serveNewsAt(t, ":119")
	serveIndexer(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	typed := object{
		"login.name": rigUser, "login.password": rigPassword,
		"usenet-provider.address": host + ":119", "usenet-provider.name": newsUser, "usenet-provider.password": "not-the-password", "usenet-provider.connections": "4",
	}
	job := func() string {
		_, text := p.ask(t, "GET", "/api/job", "", "")
		return text
	}
	builds := func(apps ...string) {
		p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{"folder": folder, "apps": apps, "typed": typed}}))
		for _, secret := range []string{rigPassword, newsPassword, "not-the-password"} {
			if strings.Contains(job(), secret) {
				t.Errorf("what Croft did holds %q", secret)
			}
		}
	}
	// The provider refuses the password. The stack stays, and InfiniDysk doesn't keep it.
	builds("infinidysk-v2")
	if text := job(); !strings.Contains(text, "InfiniDysk 2.x didn't accept your usenet provider") {
		t.Errorf("with a wrong password: %s", text)
	}
	p.does(t, "undo", "")
	s.allGone(t)

	// Two providers and two indexers. The first one typed is only the backup.
	main := another(t, host)
	typed = object{
		"login.name": rigUser, "login.password": rigPassword,
		"usenet-provider@other.address": host + ":119", "usenet-provider@other.name": newsUser, "usenet-provider@other.password": newsPassword, "usenet-provider@other.connections": "4",
		"usenet-provider@other-2.address": main + ":119", "usenet-provider@other-2.name": newsUser, "usenet-provider@other-2.password": newsPassword, "usenet-provider@other-2.connections": "7",
		"usenet-provider@other-2.role": "main",
		"usenet-indexer@other.address": "http://" + host + indexerPort, "usenet-indexer@other.key": "rig",
		"usenet-indexer@other-2.address": "http://" + main + indexerPort, // This one needs no key.
	}
	builds("radarr", "prowlarr", "sabnzbd", "jellyfin", "infinidysk-v2")
	if text := job(); strings.Contains(text, "didn't accept") || strings.Contains(text, "couldn't add") {
		t.Errorf("an app refused an account: %s", text)
	}
	s.expect(t, "the stack from the page to work", []string{
		"croft-radarr/reaches-download-client@croft-sabnzbd", "croft-prowlarr/reaches-film-manager@croft-radarr", "croft-prowlarr/has-indexers", "croft-jellyfin/answers",
	}, nil)
	indexers := func() int {
		var all []object
		withKey("http://127.0.0.1:9696/api/v1", madeKey(t, folder+"/settings/prowlarr/config/config.xml")).must(t, "GET", "/indexer", nil, &all)
		return len(all)
	}
	if n := indexers(); n != 2 {
		t.Errorf("Prowlarr has %d indexers, want 2", n)
	}
	// The two apps together stay within what each provider allows.
	hasProviders(t, "SABnzbd", inSABnzbd(t, folder), provider{main, 4, 0}, provider{host, 2, 1})
	hasProviders(t, "InfiniDysk", inInfiniDysk(t), provider{main, 3, 0}, provider{host, 2, 1})
	if code, text := p.ask(t, "GET", "/api/setup", "", ""); code != 200 || !strings.Contains(text, "Croft built a stack in "+folder+" already.") {
		t.Errorf("what a new stack can have, with one there: %d %s", code, text)
	}
	// What the page built can be changed with croft setup.
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", folder+"/croft.yaml"); err != nil || !strings.Contains(out, "Make sure that the stack in "+folder) {
		t.Errorf("croft setup with the page's croft.yaml: %v\n%s", err, out)
	}
	// A provider and an indexer go away with their lines in croft.yaml.
	wanted, err := os.ReadFile(folder + "/croft.yaml") //nolint:gosec // The test chose the folder.
	if err != nil {
		t.Fatal(err)
	}
	fewer := regexp.MustCompile(`(?m)^ *- "?(http://)?`+regexp.QuoteMeta(host)+`(:\d+)?"?\n`).ReplaceAllString(string(wanted), "")
	s.write(t, "croft.yaml", fewer)
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml"); err != nil || !strings.Contains(out, "Croft keeps no logins") {
		t.Errorf("croft setup with a provider less: %v\n%s", err, out)
	}
	hasProviders(t, "SABnzbd", inSABnzbd(t, folder), provider{main, 4, 0})
	hasProviders(t, "InfiniDysk", inInfiniDysk(t), provider{main, 3, 0})
	if n := indexers(); n != 1 {
		t.Errorf("Prowlarr has %d indexers, want 1", n)
	}
	p.does(t, "undo", "")
	p.does(t, "undo", "")
	s.allGone(t)
}
