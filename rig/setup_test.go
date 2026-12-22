//go:build rig

package rig

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Croft builds a whole stack in an empty folder, from the short file that a
// person writes. Then it takes the stack away again.
func TestSetup(t *testing.T) {
	s := &stack{dir: t.TempDir(), propagation: "rslave"}
	s.croft, s.keys = s.dir+"/croft", s.dir+"/keys.json"
	home := s.dir + "/media"
	for _, folder := range []string{home, s.dir + "/config/wireguard/wg_confs", s.dir + "/home", s.dir + "/downloads", s.dir + "/small"} {
		if err := os.MkdirAll(folder, 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	s.write(t, "keys.json", "{}")
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	t.Cleanup(func() {
		s.stop(t)
		if out, err := s.command("sudo", "-n", "rm", "-rf", home); err != nil {
			t.Errorf("can't clean up: %v\n%s", err, out)
		}
	})
	t.Cleanup(func() {
		file := home + "/compose.yaml"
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

	// The VPN provider is the rig's own server, as in the other tests.
	s.setUpVPN(t)
	s.tracker = serveTracker(t)
	_, _ = s.command("sudo", "-n", "modprobe", "wireguard")
	s.compose(t, "up", "--detach", "--wait", "wireguard")
	gateway, err := s.command("docker", "network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}")
	if err != nil {
		t.Fatal(err)
	}
	gateway = strings.TrimSpace(gateway)

	s.write(t, "croft.yaml", fmt.Sprintf(`format: 1
folder: %s
user: "%d:%d"
timezone: Etc/UTC
apps: [seerr, sonarr, radarr, prowlarr, sabnzbd, qbittorrent, gluetun, jellyfin]
`, home, os.Getuid(), os.Getgid()))
	if out, err := s.terminal(rigCroftPassword+"\n"+rigCroftPassword+"\n", "password"); err != nil {
		t.Fatalf("croft password: %v\n%s", err, out)
	}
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
		"radarr/reaches-download-client@sabnzbd", "radarr/reaches-download-client@qbittorrent", "radarr/hardlinks@qbittorrent", "radarr/root-folders",
		"sonarr/reaches-download-client@sabnzbd", "sonarr/reaches-download-client@qbittorrent", "sonarr/hardlinks@qbittorrent", "sonarr/root-folders",
		"prowlarr/reaches-film-manager@radarr", "prowlarr/reaches-series-manager@sonarr",
		"qbittorrent/through-vpn", "qbittorrent/answers", "gluetun/connected", "sabnzbd/answers", "jellyfin/answers", "seerr/answers",
	}
	eventually(t, "every link to work", func() error {
		results, _, _ := s.check(t)
		var wrong []error
		for _, id := range linked {
			if got := results[id]; got.Status != "ok" {
				wrong = append(wrong, fmt.Errorf("%s is %q (%s %q)", id, got.Status, got.Say, got.Evidence))
			}
		}
		return errors.Join(wrong...)
	})
	// Croft says that Radarr can link what qBittorrent saves. The kernel has to agree.
	s.must(t, "docker", "exec", "--user", fmt.Sprint(os.Getuid()), "qbittorrent", "touch", "/data/downloads/torrents/probe")
	s.must(t, "docker", "exec", "--user", fmt.Sprint(os.Getuid()), "radarr", "ln", "/data/downloads/torrents/probe", "/data/library/films/probe")

	// A second time, there is nothing left to do.
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml"); err != nil {
		t.Errorf("croft setup, again: %v\n%s", err, out)
	}

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	if left, err := s.command("docker", "ps", "--all", "--quiet", "--filter", "label=com.docker.compose.project=croft"); err != nil || strings.TrimSpace(left) != "" {
		t.Errorf("containers are left: %s %v", left, err)
	}
	if _, err := os.Stat(home + "/data/library/films/probe"); err != nil {
		t.Errorf("undo touched the library: %v", err)
	}
}
