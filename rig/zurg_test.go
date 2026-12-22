//go:build rig

package rig

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	// zurgMount is where the rig's Zurg mounts its films, in every container.
	zurgMount = "/data/debrid/zurg"
	// shown is where it does that in a stack that Croft built, below the stack's folder too.
	shown = "/data/streams/zurg"
	// Zurg takes only links with an ID of this length.
	zurgLink     = "RIGFILM000001"
	zurgDownload = "https://20-4" + debridFiles + "/d/RIGLINK000001/film.mkv"
)

// The free Zurg shows what is in a debrid account. While it loads that, nothing is
// broken, and nothing may tell a person to start it again.
//
// Zurg is closed source. This uses its public settings, and what it answers.
//
//	https://github.com/debridmediamanager/zurg-public/blob/main/config.yml
func TestZurg(t *testing.T) {
	s := healthy(t)
	service := serveDebrid(t, filepath.Join(s.dir, "media/film.mkv"), debridFilm, zurgLink, zurgDownload)
	// It is slow to give up on a film that it can't get.
	s.patience = time.Minute
	release := service.hold()
	t.Cleanup(release)
	s.startZurg(t, service.certificate)

	const (
		app      = "rig-zurg"
		playback = "rig-jellyfin/plays-a-file@" + app
		loading  = "Zurg is still loading its library, or your account has no films."
	)
	// Without a server to download from, it takes a minute to start.
	eventually(t, "Zurg to load", func() error {
		results, r, _ := s.check(t)
		if got := results[app+"/library"]; got.Status != "unknown" || got.Say != loading {
			return fmt.Errorf("its library is %s: %s", got.Status, got.Say)
		}
		for _, one := range r.Results {
			if one.Status == "broken" {
				t.Errorf("%s is broken while Zurg loads: %s", one.ID, one.Say)
			}
			if strings.HasPrefix(one.ID, app+"/") && one.Fix.Command != "" {
				t.Errorf("Croft wants to repair Zurg while it loads: %s", one.Fix.Command)
			}
		}
		return nil
	})
	if t.Failed() {
		return
	}

	release()
	film := s.zurgFilm(t, s.dir+"/mnt/debrid/zurg")
	const title = "library/films/Debrid Film (2019)"
	if err := os.MkdirAll(filepath.Join(s.dir, title), 0o755); err != nil { //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	if err := os.Symlink(zurgMount+strings.TrimPrefix(film, s.dir+"/mnt/debrid/zurg"), filepath.Join(s.dir, title, "Debrid Film (2019).mkv")); err != nil {
		t.Fatal(err)
	}
	s.findsThirdFilm(t)
	s.works(t, "with Zurg")
	results, _, _ := s.check(t)
	for id, say := range map[string]string{
		app + "/answers":                 "Zurg answers.",
		app + "/account":                 "Zurg could log in to Real-Debrid when it started.",
		app + "/library":                 "Zurg has loaded its library.",
		app + "/mount":                   "The mount works.",
		"rig-jellyfin/sees-mount@" + app: "",
		playback:                         "Jellyfin can read Debrid Film (2019).",
	} {
		if got := results[id]; got.Status != "ok" || say != "" && got.Say != say {
			t.Errorf("%s is %s and says %q, want %q", id, got.Status, got.Say, say)
		}
	}
	s.takesNoDownloads(t)
	if t.Failed() {
		return
	}

	compose := func(args ...string) func(*testing.T) {
		return func(t *testing.T) { s.compose(t, append([]string{"--profile", "debrid"}, args...)...) }
	}
	restart, advice := compose("restart", "zurg"), func(t *testing.T) { s.followsAdvice(t, app+"/running") }
	if !s.findsEach(t, playback, []streamFault{
		{
			// Zurg asks about its account when it starts.
			name:     "the debrid service refuses the token",
			sabotage: func(t *testing.T) { service.refuse(true); restart(t) },
			repair:   func(t *testing.T) { service.refuse(false); restart(t) },
			problem:  app + "/account",
			say:      "Zurg couldn't log in to Real-Debrid when it started. Either the service refused its token, or Zurg couldn't reach it. Zurg tries again when you restart it.",
		},
		{
			name: "Zurg is stopped", sabotage: compose("stop", "zurg"), repair: advice,
			problem: app + "/running", say: "The mount died because Zurg (free) stopped.",
		},
		{
			name: "Zurg is killed, and leaves a dead mount", sabotage: compose("kill", "--signal", "SIGKILL", "zurg"), repair: advice,
			problem: app + "/running", say: "The mount died because Zurg (free) stopped.",
		},
	}) {
		return
	}
	// Zurg looks after its own mount.
	s.must(t, "sudo", "-n", "umount", "--lazy", s.dir+"/mnt/debrid/zurg")
	s.works(t, "after Zurg has mounted its films again")
	service.onlyIt(t, "Zurg")
}

// startZurg starts Zurg with the settings that Croft gives it, and the way to the rig's debrid service.
func (s *stack) startZurg(t *testing.T, certificate string) {
	t.Helper()
	for _, folder := range []string{"config/zurg", "mnt/debrid"} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	s.write(t, "config/zurg/rig.pem", certificate)
	s.write(t, "config/zurg/config.yml", fmt.Sprintf(`zurg: v1
token: %q
proxy: "http://debrid.rig%s"
check_for_changes_every_secs: 10
mount_path: %q
rclone_enabled: true
directories:
  movies:
    group_order: 30
    group: media
    filters:
      - regex: /.*/
`, debridKey, debridPort, zurgMount))
	s.compose(t, "--profile", "debrid", "up", "--detach", "--no-deps", "zurg")
}

// zurgFilm waits until the film is in Zurg's mount, and returns its path.
func (s *stack) zurgFilm(t *testing.T, mount string) string {
	t.Helper()
	var films []string
	eventually(t, "the film to appear in Zurg's mount", func() (err error) {
		if films, err = filepath.Glob(mount + "/movies/*/*.mkv"); err == nil && len(films) != 1 {
			err = fmt.Errorf("found %q, want one", films)
		}
		return err
	})
	return films[0]
}

// takesNoDownloads shows why Croft doesn't offer the free Zurg as a way to get new
// films. Radarr can reach it, and finds none of the APIs there that it can use.
func (s *stack) takesNoDownloads(t *testing.T) {
	t.Helper()
	for path, want := range map[string]int{"/http/version.txt": http.StatusOK, "/api/v2/app/webapiVersion": http.StatusNotFound, "/sabnzbd/api?mode=version": http.StatusNotFound} {
		got, err := s.command("docker", "exec", "rig-radarr", "curl", "--silent", "--max-time", "10", "--output", "/dev/null", "--write-out", "%{http_code}", "http://zurg:9999"+path)
		if err != nil || got != fmt.Sprint(want) {
			t.Errorf("Zurg answers %s to %s, %v, want %d", got, path, err, want)
		}
	}
	if err := radarr.call(t, "POST", "/downloadclient", object{
		"name": "Zurg", "enable": true, "protocol": "torrent", "priority": 3,
		"implementation": "QBittorrent", "configContract": "QBittorrentSettings",
		"fields": fields(object{"host": "zurg", "port": 9999, "movieCategory": "radarr"}),
	}, nil); err == nil {
		t.Error("Radarr accepts the free Zurg as a download client. Then Croft can offer more than it does")
	}
}

// Somebody builds a stack with the free Zurg, and types the token of their account.
func TestSetupZurg(t *testing.T) {
	s, home := building(t)
	s.vpn = vpn{"none", "none"} // The rig's own Compose file wants a value, but nothing here uses the VPN.
	s.patience = time.Minute
	s.record(t, 60, 24)
	service := serveDebrid(t, filepath.Join(s.dir, "media/film.mkv"), debridFilm, zurgLink, zurgDownload)
	s.staysInside(t)
	// Croft's own Zurg has no way to the rig's debrid service, so this Croft adds one. The rest is as it is.
	s.must(t, "go", "build", "-overlay", s.changedPack(t, "zurg-free",
		[2]string{`(?m)^  files:\n`, "  env: {SSL_CERT_FILE: /app/data/rig.pem}\n  files:\n    - path: /app/data/rig.pem\n      text: |\n        " +
			strings.ReplaceAll(strings.TrimSpace(service.certificate), "\n", "\n        ") + "\n"},
		[2]string{`(?m)^        token: .*\n`, "        token: \"{real-debrid.token}\"\n        proxy: \"http://" + s.gateway(t) + debridPort + "\"\n"},
	), "-o", s.croft, "../cmd/croft")
	s.setPassword(t)

	s.want(t, home, "zurg-free, jellyfin", "")
	out, err := s.terminal(debridKey+"\n"+rigCroftPassword+"\n", "setup", s.dir+"/croft.yaml")
	// Before the first question, the terminal repeats what the test types.
	_, says, _ := strings.Cut(out, "Croft needs your Real-Debrid account first")
	t.Logf("croft setup:\n%s", says)
	if err != nil {
		t.Fatalf("croft setup: %v\n%s", err, out)
	}
	for _, want := range []string{"SYS_ADMIN lets it do much of what root can do on this machine", "Your apps are running.", "can't add new films"} {
		if !strings.Contains(says, want) {
			t.Errorf("croft setup doesn't say %q", want)
		}
	}
	if strings.Contains(says, debridKey) {
		t.Error("Croft shows the token")
	}
	settings := home + "/settings/zurg-free/data/config.yml"
	if about, err := os.Stat(settings); err != nil || about.Mode().Perm() != 0o600 {
		t.Errorf("Zurg's settings: %v, %v", about, err)
	}
	if found, _ := s.command("sudo", "-n", "grep", "--recursive", "--files-with-matches", "--fixed-strings", debridKey, s.dir+"/home", home+"/compose.yaml", home+"/croft.yaml"); found != "" {
		t.Errorf("the token is also in %s", found)
	}

	s.zurgFilm(t, home+shown)
	s.write(t, "home/croft/keys.json", fmt.Sprintf(`{"croft-jellyfin": %q}`, setUpJellyfin(t, "http://127.0.0.1:8096", shown+"/movies", 1)))
	works := []string{"croft-zurg-free/account", "croft-zurg-free/library", "croft-zurg-free/mount", "croft-jellyfin/sees-mount@croft-zurg-free", "croft-jellyfin/plays-a-file@croft-zurg-free"}
	s.expect(t, "the film to play", works, nil)
	// It ends without a warning when the machine does. Jellyfin has to get the new mount.
	s.must(t, "docker", "kill", "croft-zurg-free")
	s.must(t, "docker", "start", "croft-zurg-free")
	s.expect(t, "the film to play after Zurg was killed", works, nil)

	if out, err := s.terminal(rigCroftPassword+"\n", "undo"); err != nil || !strings.Contains(out, "The apps are gone.") {
		t.Errorf("croft undo: %v\n%s", err, out)
	}
	s.allGone(t)
	if out, err := s.command("findmnt", home+shown); err == nil {
		t.Errorf("the mount is still there: %s", out)
	}
	service.onlyIt(t, "Zurg")
}

// staysInside keeps the containers of a new stack off the internet until the test
// ends. Zurg tries the servers of the real service when it starts. Docker itself
// can still download.
//
// https://docs.docker.com/engine/network/packet-filtering-firewalls/
func (s *stack) staysInside(t *testing.T) {
	t.Helper()
	out, err := s.command("ip", "-4", "route", "show", "default")
	_, rest, found := strings.Cut(out, " dev ")
	if words := strings.Fields(rest); err != nil || !found || len(words) == 0 {
		t.Fatalf("this machine's way to the internet: %v\n%s", err, out)
	}
	rule := []string{"DOCKER-USER", "--out-interface", strings.Fields(rest)[0], "--jump", "REJECT"}
	s.must(t, "sudo", append([]string{"-n", "iptables", "--insert"}, rule...)...)
	t.Cleanup(func() { s.must(t, "sudo", append([]string{"-n", "iptables", "--delete"}, rule...)...) })
}
