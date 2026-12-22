//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// olderProwlarr is a real release, read from ghcr.io on 22 December 2026.
var olderProwlarr = [2]string{"3.0.2.5780-ls169", "sha256:45117ba8439e2337a92ffe38a451a4dafc0be771754d05d88cdf102419d09646"}

// olderPack makes a pack with another version, and the file that tells Go to
// build with it. It returns that file.
func (s *stack) olderPack(t *testing.T, id string, version [2]string) string {
	t.Helper()
	file, err := filepath.Abs("../packs/" + id + "/pack.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(file) //nolint:gosec // It is one of our packs.
	if err != nil {
		t.Fatal(err)
	}
	older := regexp.MustCompile(`(?m)^  version: .*\n  digest: .*$`).ReplaceAll(text, []byte("  version: "+version[0]+"\n  digest: "+version[1]))
	if bytes.Equal(older, text) {
		t.Fatal("the pack has no version to replace")
	}
	s.write(t, "older.yaml", string(older))
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{file: s.dir + "/older.yaml"}})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "overlay.json", string(overlay))
	return s.dir + "/overlay.json"
}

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
	// The Croft that builds the stack knows an older Prowlarr than the one that updates it.
	s.must(t, "go", "build", "-overlay", s.olderPack(t, "prowlarr", olderProwlarr), "-o", s.croft, "../cmd/croft")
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

	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	image := func() string {
		out, err := s.command("docker", "inspect", "--format", "{{.Config.Image}}", "prowlarr")
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return strings.TrimSpace(out)
	}
	before := image()
	if out, err := s.terminal(rigCroftPassword+"\n", "update", "prowlarr"); err != nil || image() == before {
		t.Errorf("croft update prowlarr: %v, and it runs %s\n%s", err, image(), out)
	}
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || image() != before {
		t.Errorf("croft undo of the update: %v, and it runs %s\n%s", err, image(), out)
	}

	// One way to download less, and a second media server. The apps that stay keep their ports.
	change := func(apps string) string {
		t.Helper()
		text, err := os.ReadFile(s.dir + "/croft.yaml")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(text)), "\n")
		s.write(t, "croft.yaml", strings.Join(append(lines[:4], "apps: ["+apps+"]", ""), "\n"))
		out, err := s.terminal(rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
		if err != nil {
			t.Fatalf("croft setup with %s: %v\n%s", apps, err, out)
		}
		return out
	}
	t.Log(change("seerr, sonarr, radarr, prowlarr, qbittorrent, gluetun, jellyfin, emby"))
	expect := func(what string, there, gone []string) {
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
	usenet := []string{"sabnzbd/answers", "radarr/reaches-download-client@sabnzbd", "sonarr/reaches-download-client@sabnzbd"}
	torrents := []string{"radarr/reaches-download-client@qbittorrent", "sonarr/reaches-download-client@qbittorrent", "qbittorrent/through-vpn"}
	expect("SABnzbd to be gone, torrents to work and a second media server", append(torrents, "emby/answers", "jellyfin/answers"), usenet)
	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The stack is as it was.") {
		t.Errorf("croft undo of a change: %v\n%s", err, out)
	}
	expect("SABnzbd to be back, and the second server gone", append(usenet, torrents...), []string{"emby/answers"})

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
