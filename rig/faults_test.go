//go:build rig

package rig

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// Fault 1: nothing is broken. A false alarm is a bug.
func TestNothingBroken(t *testing.T) {
	s := healthy(t)
	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for _, id := range []string{"rig-mount/mount", "rig-jellyfin/library-folders", "rig-jellyfin/plays-a-file", "rig-jellyfin/plays-a-file@rig-mount",
		"rig-seerr/reaches-film-manager@rig-radarr", "rig-seerr/reaches-series-manager@rig-sonarr", "rig-seerr/reaches-media-server@rig-jellyfin",
		"rig-prowlarr/reaches-film-manager@rig-radarr", "rig-prowlarr/reaches-series-manager@rig-sonarr",
		"rig-radarr/reaches-download-client@rig-sabnzbd", "rig-radarr/reaches-indexer-manager@rig-prowlarr",
		"rig-sonarr/reaches-download-client@rig-sabnzbd", "rig-sonarr/reaches-indexer-manager@rig-prowlarr",
		"rig-jellyfin/sees-mount@rig-mount",
		"rig-gluetun/connected", "rig-qbittorrent/network", "rig-qbittorrent/through-vpn", "rig-qbittorrent/connected", "rig-qbittorrent/files", "rig-qbittorrent/moving",
		"rig-radarr/reaches-download-client@rig-qbittorrent", "rig-radarr/hardlinks@rig-qbittorrent"} {
		if _, asked := results[id]; !asked {
			t.Errorf("%s was never checked", id)
		}
	}
	for id, film := range map[string]string{"rig-jellyfin/plays-a-file": "Disk Film", "rig-jellyfin/plays-a-file@rig-mount": "Test Film"} {
		if !strings.Contains(results[id].Say, film) {
			t.Errorf("%s tested the wrong film: %s", id, results[id].Say)
		}
	}
	// Croft says that Radarr can link files. The kernel has to agree.
	if !s.links(t, "/library/torrents") {
		t.Error("Radarr can't link a file, although Croft says that it can")
	}
	// These two aren't apps that Croft knows, and Croft must say so.
	if want := []string{"rig-webdav", "rig-wireguard"}; !slices.Equal(r.NotChecked, want) {
		t.Errorf("not checked: %q, want %q", r.NotChecked, want)
	}
	if got := r.says(); got != "Everything Croft checked is working. That includes reading part of a real film from each source." {
		t.Errorf("Croft says %q", got)
	}
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	// Croft says so if an app didn't look at itself again.
	if out, err := s.command(s.croft, "check", "--fresh", "--keys", s.keys); err != nil || strings.Contains(out, "itself") {
		t.Errorf("croft check --fresh: %v\n%s", err, out)
	}
	s.serves(t)

	agent := s.agent(t)
	var apps struct{ Apps []object }
	agent.ask(t, "list_apps", object{}, &apps)
	var seen []string
	for _, a := range apps.Apps {
		seen = append(seen, fmt.Sprint(a["container"]))
	}
	if want := []string{"rig-gluetun", "rig-jellyfin", "rig-mount", "rig-prowlarr", "rig-qbittorrent", "rig-radarr", "rig-sabnzbd", "rig-seerr", "rig-sonarr"}; !slices.Equal(seen, want) {
		t.Errorf("the agent sees %q, want %q", seen, want)
	}
	var health struct {
		Headline string
		Problems []object
	}
	if agent.ask(t, "get_health", object{}, &health); len(health.Problems) > 0 || health.Headline == "" {
		t.Errorf("the agent hears %q and %d problems", health.Headline, len(health.Problems))
	}
	var logs struct{ Lines []string }
	if agent.ask(t, "read_logs", object{"container": "rig-radarr"}, &logs); len(logs.Lines) == 0 {
		t.Error("the agent gets nothing from Radarr's log")
	}
	var journey struct{ Say string }
	if agent.ask(t, "trace_title", object{"title": "No Such Film"}, &journey); !strings.Contains(journey.Say, "found nothing called “No Such Film”") {
		t.Errorf("the agent hears about a film that isn't there: %q", journey.Say)
	}
}

// Fault 2: the mount's process is killed. That is one problem.
func TestMountKilled(t *testing.T) {
	s := healthy(t)
	s.compose(t, "kill", "--signal", "SIGKILL", "mount")
	results, r, code := s.check(t)

	const cause = "rig-mount/running"
	for _, one := range r.Results {
		if one.Status == "broken" && one.ID != cause {
			t.Errorf("%s is a second problem: %s", one.ID, one.Say)
		}
	}
	if got := results[cause]; got.Status != "broken" || got.Say != "The mount died because rclone stopped." {
		t.Errorf("%s is %s: %q", cause, got.Status, got.Say)
	}
	if got := results["rig-jellyfin/plays-a-file@rig-mount"]; got.Status != "blocked" || got.BlockedBy != cause {
		t.Errorf("playback is %s by %q, want blocked by %s", got.Status, got.BlockedBy, cause)
	}
	if got := results["rig-jellyfin/plays-a-file"]; got.Status != "ok" {
		t.Errorf("playback from disk is %s (%s), want ok, because it doesn't need the mount", got.Status, got.Say)
	}
	if got := results["rig-jellyfin/answers"]; got.Status != "ok" {
		t.Errorf("Jellyfin is %s, want ok, because it still answers", got.Status)
	}
	if got := r.says(); got != "Streamed films won't play. The mount is down. Downloaded films still play." {
		t.Errorf("Croft says %q", got)
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}

	// An agent hears the cause and the exact command, and only a person can approve it.
	var explained struct {
		Say, Approve string
		Steps        []object
	}
	s.agent(t).ask(t, "explain_problem", object{"id": cause}, &explained)
	if explained.Say != results[cause].Say || explained.Approve != "croft fix "+cause || len(explained.Steps) == 0 {
		t.Errorf("the agent hears %+v", explained)
	}

	// Croft's advice has to work. The rig pastes it into a shell, word for word.
	advice := results[cause].Fix.Command
	if advice == "" {
		t.Fatal("Croft gave no advice")
	}
	s.must(t, "sh", "-c", advice)
	eventually(t, "everything to work after following the advice", func() error {
		if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
			return errors.New(r.says())
		}
		return nil
	})

	// The second time, Croft does it itself. A wrong password changes nothing.
	s.compose(t, "kill", "--signal", "SIGKILL", "mount")
	if out, err := s.terminal("a guess\na guess\na guess\n", "fix", "--keys", s.keys, cause); err == nil || !strings.Contains(out, "Croft didn't change anything") {
		t.Fatalf("a wrong password: %v\n%s", err, out)
	}
	if results, _, _ := s.check(t); results[cause].Status != "broken" {
		t.Errorf("%s is %s after a wrong password, want broken", cause, results[cause].Status)
	}
	s.fix(t, cause)
	if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
		t.Errorf("after croft fix, Croft says %q", r.says())
	}

	// The third time, a person approves it on the page. Nobody else can.
	s.compose(t, "kill", "--signal", "SIGKILL", "mount")
	p := s.opens(t)
	plan := p.plan(t, "fix", cause)
	if code, text := p.approve(t, plan, rigCroftPassword, "https://example.test"); code != 403 {
		t.Errorf("another website approved a plan, and got %d %s", code, text)
	}
	if code, text := p.approve(t, plan, "a guess", p.address); code != 403 {
		t.Errorf("a guess approved a plan, and got %d %s", code, text)
	}
	if results, _, _ := s.check(t); results[cause].Status != "broken" {
		t.Errorf("%s is %s before anyone approved the plan, want broken", cause, results[cause].Status)
	}
	p.does(t, "fix", cause)
	if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
		t.Errorf("after the page's fix, Croft says %q", r.says())
	}
}

// The faults below share one stack. Each is undone before the next, so this
// also checks that Croft stops reporting a problem once it is fixed.
func TestFaults(t *testing.T) {
	s := healthy(t)
	sonarr := s.sonarr(t)
	torrents := []string{"rig-qbittorrent/through-vpn", "rig-qbittorrent/connected", "rig-qbittorrent/moving"}
	small := smallDisk(s.dir)
	film := s.dir + "/library/films/Test Film (2020)/Test Film (2020).mkv"
	if !t.Run("nothing is broken, and a film goes from request to playback", s.followFilm) {
		return
	}
	if !t.Run("a series says which episodes are missing", s.followSeries) {
		return
	}
	faults := []struct {
		name             string
		sabotage, repair func(*testing.T)
		// want holds every problem, by ID.
		want map[string]string
		// waiting names checks that must point at the first problem.
		waiting []string
		// trace is what Croft says about the film on the mount, for a fault that matters to it.
		trace string
		// sources is what the Home screen says about each source, for a fault that breaks only some.
		sources map[string]string
	}{
		{
			name: "3: Jellyfin starts before the mount",
			sabotage: func(t *testing.T) {
				s.compose(t, "stop", "mount")
				s.propagation = "rprivate"
				s.compose(t, "up", "--detach", "--no-deps", "jellyfin")
				s.compose(t, "start", "mount")
				eventually(t, "Jellyfin to start", func() error {
					// It answers for a moment before it is ready, and only then opens its library.
					results, _, _ := s.check(t)
					if got := results["rig-jellyfin/library-folders"]; got.Status != "ok" {
						return errors.New(got.Say)
					}
					return nil
				})
			},
			repair: func(t *testing.T) {
				results, _, _ := s.check(t)
				s.must(t, "sh", "-c", results["rig-jellyfin/sees-mount@rig-mount"].Fix.Command)
				eventually(t, "Croft's advice to work", func() error {
					if _, r, code := s.check(t); code != 0 {
						return errors.New(r.says())
					}
					return nil
				})
				s.propagation = "rslave"
				s.compose(t, "up", "--detach", "--no-deps", "jellyfin")
			},
			want:    map[string]string{"rig-jellyfin/sees-mount@rig-mount": "Jellyfin can't see the mount, although this machine can."},
			waiting: []string{"rig-jellyfin/plays-a-file@rig-mount"},
		},
		{
			// The same fault, in a file that Croft can correct. Then it stays away.
			name: "3: Jellyfin's Compose file has no rslave",
			sabotage: func(t *testing.T) {
				text, err := os.ReadFile("compose.yaml")
				if err != nil {
					t.Fatal(err)
				}
				plain := strings.NewReplacer(":${RIG_PROPAGATION:?}", "", "${RIG_DIR:?}", s.dir).Replace(string(text))
				s.write(t, "compose.yaml", plain)
				s.compose(t, "stop", "mount")
				s.must(t, "docker", "compose", "--file", s.dir+"/compose.yaml", "up", "--detach", "--no-deps", "jellyfin")
				s.compose(t, "start", "mount")
				eventually(t, "Jellyfin to start", func() error {
					results, _, _ := s.check(t)
					if got := results["rig-jellyfin/library-folders"]; got.Status != "ok" {
						return errors.New(got.Say)
					}
					return nil
				})
			},
			repair: func(t *testing.T) {
				s.fix(t, "rig-jellyfin/sees-mount@rig-mount")
				if text, err := os.ReadFile(s.dir + "/compose.yaml"); err != nil || !strings.Contains(string(text), s.dir+"/mnt:/data:rslave") {
					t.Errorf("%v, or the Compose file has no :rslave", err)
				}
				s.compose(t, "restart", "mount")
				eventually(t, "the mount to come back without restarting Jellyfin", func() error {
					if _, r, code := s.check(t); code != 0 {
						return errors.New(r.says())
					}
					return nil
				})
				s.compose(t, "up", "--detach", "--no-deps", "jellyfin")
			},
			want:    map[string]string{"rig-jellyfin/sees-mount@rig-mount": "Jellyfin can't see the mount, although this machine can."},
			waiting: []string{"rig-jellyfin/plays-a-file@rig-mount"},
		},
		{
			name:     "4: mount reads hang",
			sabotage: func(t *testing.T) { s.compose(t, "kill", "--signal", "SIGSTOP", "mount") },
			repair:   func(t *testing.T) { s.fix(t, "rig-mount/mount") },
			want:     map[string]string{"rig-mount/mount": "The mount isn't responding."},
			waiting:  []string{"rig-jellyfin/plays-a-file@rig-mount"},
			trace:    "The mount isn't responding, so Jellyfin can't open Test Film (2020).",
		},
		{
			name:     "5: Radarr stops",
			sabotage: func(t *testing.T) { s.compose(t, "stop", "radarr") },
			repair:   func(t *testing.T) { s.fix(t, "rig-radarr/running") },
			want:     map[string]string{"rig-radarr/running": "Radarr stopped."},
			waiting:  []string{"rig-seerr/reaches-film-manager@rig-radarr", "rig-prowlarr/reaches-film-manager@rig-radarr"},
			trace:    testFilmPlays, // It is in Jellyfin already.
		},
		{
			name: "6: Seerr has a wrong key for Radarr",
			sabotage: func(t *testing.T) {
				seerr.must(t, "PUT", "/settings/radarr/0", seerrServer("Radarr", "radarr", 7878, "wrong", "/library/films"), nil)
			},
			repair: func(t *testing.T) { s.fix(t, "rig-seerr/reaches-film-manager@rig-radarr") },
			want:   map[string]string{"rig-seerr/reaches-film-manager@rig-radarr": "Seerr's key for Radarr is wrong."},
		},
		{
			// Found in a real stack.
			name: "15: Radarr doesn't answer to the name that the other apps use",
			sabotage: func(t *testing.T) {
				s.radarrName = "films.example.test"
				s.compose(t, "up", "--detach", "--no-deps", "radarr")
				eventually(t, "Radarr to start", func() error { return radarr.call(t, "GET", "/system/status", nil, nil) })
				if err := prowlarr.call(t, "POST", "/applications/test", application("Radarr", "http://radarr:7878", rigKey), nil); err == nil {
					t.Error("Prowlarr can reach Radarr, so this isn't a fault")
				}
			},
			repair: func(t *testing.T) {
				s.radarrName = ""
				s.compose(t, "up", "--detach", "--no-deps", "radarr")
			},
			want: map[string]string{
				"rig-seerr/reaches-film-manager@rig-radarr":    "Radarr doesn't answer to the name that Seerr uses.",
				"rig-prowlarr/reaches-film-manager@rig-radarr": "Radarr doesn't answer to the name that Prowlarr uses.",
			},
		},
		{
			name:     "8: a library folder is deleted",
			sabotage: func(t *testing.T) { s.must(t, "mv", s.dir+"/library/tv", s.dir+"/library/gone") },
			repair:   func(t *testing.T) { s.must(t, "mv", s.dir+"/library/gone", s.dir+"/library/tv") },
			want:     map[string]string{"rig-sonarr/root-folders": "Sonarr can't open its library folder /library/tv."},
		},
		{
			name:     "9: a library folder is read-only",
			sabotage: func(t *testing.T) { s.must(t, "chmod", "555", s.dir+"/library/tv") },
			repair:   func(t *testing.T) { s.must(t, "chmod", "755", s.dir+"/library/tv") },
			want:     map[string]string{"rig-sonarr/root-folders": "Sonarr isn't allowed to save files in /library/tv."},
		},
		{
			name: "7: the download client is on another network",
			sabotage: func(t *testing.T) {
				s.must(t, "docker", "network", "disconnect", "croft-rig_default", "rig-sabnzbd")
				s.must(t, "docker", "network", "connect", "--alias", "sabnzbd", "croft-rig_island", "rig-sabnzbd")
			},
			repair: func(t *testing.T) {
				s.must(t, "docker", "network", "disconnect", "croft-rig_island", "rig-sabnzbd")
				s.must(t, "docker", "network", "connect", "--alias", "sabnzbd", "croft-rig_default", "rig-sabnzbd")
			},
			want: map[string]string{
				"rig-radarr/reaches-download-client@rig-sabnzbd": "Radarr can't reach SABnzbd.",
				"rig-sonarr/reaches-download-client@rig-sabnzbd": "Sonarr can't reach SABnzbd.",
			},
		},
		{
			name:     "7: the download client has the wrong port",
			sabotage: func(t *testing.T) { setPort(t, sonarr, 8081) },
			repair: func(t *testing.T) {
				const problem = "rig-sonarr/reaches-download-client@rig-sabnzbd"
				s.fix(t, problem)
				if out, err := s.terminal(rigCroftPassword+"\n", "undo", "--keys", s.keys); err != nil || !strings.Contains(out, "Undone.") {
					t.Errorf("croft undo: %v\n%s", err, out)
				}
				if results, _, _ := s.check(t); results[problem].Status != "broken" {
					t.Errorf("after the undo, %s is %s, want broken", problem, results[problem].Status)
				}
				s.fix(t, problem)
			},
			want: map[string]string{"rig-sonarr/reaches-download-client@rig-sabnzbd": "Sonarr looks for SABnzbd on the wrong port."},
		},
		{
			// The link still works on this machine, so only the container's view is wrong.
			name:     "10: a link leads outside Jellyfin's container",
			sabotage: func(t *testing.T) { s.must(t, "ln", "-sfn", s.dir+"/mnt/remote/film.mkv", film) },
			repair:   func(t *testing.T) { s.must(t, "ln", "-sfn", "/data/remote/film.mkv", film) },
			want:     map[string]string{"rig-jellyfin/links": "Jellyfin's library has links to files that it can't see."},
			waiting:  []string{"rig-jellyfin/plays-a-file@rig-mount"},
			trace:    "Jellyfin can't open Test Film (2020), because its file is a link that leads nowhere.",
		},
		{
			name: "11: the VPN is switched off",
			sabotage: func(t *testing.T) {
				s.noWayOut(t, func() { gluetun.must(t, "PUT", "/vpn/status", object{"status": "stopped"}, nil) })
			},
			repair:  func(t *testing.T) { gluetun.must(t, "PUT", "/vpn/status", object{"status": "running"}, nil) },
			want:    map[string]string{"rig-gluetun/connected": "The VPN is down."},
			waiting: torrents,
		},
		{
			// Gluetun goes on saying that the VPN runs until its health test gives up.
			name: "11: the VPN server dies",
			sabotage: func(t *testing.T) {
				s.noWayOut(t, func() { s.compose(t, "kill", "wireguard") })
				before := s.tracker.connections(t)
				s.gluetunIs(t, "unhealthy")
				if after := s.tracker.connections(t); after != before {
					t.Errorf("%d connections got out while the VPN was down", after-before)
				}
			},
			repair: func(t *testing.T) {
				s.compose(t, "start", "wireguard")
				s.gluetunIs(t, "healthy")
			},
			want:    map[string]string{"rig-gluetun/connected": "The VPN is down."},
			waiting: torrents,
		},
		{
			name: "11: Gluetun restarts without qBittorrent",
			sabotage: func(t *testing.T) {
				s.must(t, "docker", "restart", "rig-gluetun")
				s.gluetunIs(t, "healthy")
			},
			repair:  func(t *testing.T) { s.fix(t, "rig-qbittorrent/network") },
			want:    map[string]string{"rig-qbittorrent/network": "qBittorrent lost its network when Gluetun restarted."},
			waiting: append([]string{"rig-qbittorrent/answers", "rig-radarr/reaches-download-client@rig-qbittorrent"}, torrents...),
		},
		{
			// It is the same disk, but Radarr's container sees two shares.
			name: "12: downloads are under another share",
			sabotage: func(t *testing.T) {
				s.saveTo(t, "/downloads/torrents")
				if s.links(t, "/downloads/torrents") {
					t.Error("Radarr can link from there, so this isn't a fault")
				}
			},
			repair: func(t *testing.T) { s.saveTo(t, "/library/torrents") },
			want:   map[string]string{"rig-radarr/hardlinks@rig-qbittorrent": "Radarr copies what qBittorrent downloads, so each file takes up space twice."},
		},
		{
			name: "12: downloads are on another disk",
			sabotage: func(t *testing.T) {
				s.saveTo(t, "/other")
				if s.links(t, "/other") {
					t.Error("Radarr can link from there, so this isn't a fault")
				}
			},
			repair: func(t *testing.T) { s.saveTo(t, "/library/torrents") },
			want:   map[string]string{"rig-radarr/hardlinks@rig-qbittorrent": "Radarr copies what qBittorrent downloads, so each file takes up space twice."},
		},
		{
			name: "13: the download disk is full",
			sabotage: func(t *testing.T) {
				if out, err := s.command("docker", "exec", "rig-sabnzbd", "dd", "if=/dev/zero", "of=/small/film", "bs=1M"); err == nil || !strings.Contains(out, "No space left") {
					t.Fatalf("the disk didn't fill up: %v\n%s", err, out)
				}
			},
			repair:  func(t *testing.T) { s.must(t, "docker", "exec", "rig-sabnzbd", "rm", "/small/film") },
			want:    map[string]string{"rig-sabnzbd/room@" + small: "The disk at " + small + " is full."},
			waiting: []string{"rig-sonarr/room@" + small},
			sources: map[string]string{"Usenet, downloaded": "Disk full"},
		},
		{
			name:     "14: torrents break, usenet doesn't",
			sabotage: func(t *testing.T) { s.compose(t, "stop", "qbittorrent") },
			repair:   func(t *testing.T) { s.fix(t, "rig-qbittorrent/running") },
			want:     map[string]string{"rig-qbittorrent/running": "qBittorrent stopped."},
			waiting:  []string{"rig-radarr/reaches-download-client@rig-qbittorrent", "rig-radarr/hardlinks@rig-qbittorrent"},
			sources:  map[string]string{"Usenet, downloaded": "Working, but not fully checked", "Torrents": "Broken at Fetch"},
		},
	}
	for _, f := range faults {
		ok := t.Run(f.name, func(t *testing.T) {
			f.sabotage(t)
			results, r, code := s.check(t)
			got := map[string]string{}
			for _, one := range r.Results {
				if one.Status == "broken" {
					got[one.ID] = one.Say
				}
			}
			if !maps.Equal(got, f.want) {
				t.Errorf("Croft reports %q, want %q", got, f.want)
			}
			for _, id := range f.waiting {
				if _, known := f.want[results[id].BlockedBy]; results[id].Status != "blocked" || !known {
					t.Errorf("%s is %s by %q, want it blocked by the problem", id, results[id].Status, results[id].BlockedBy)
				}
			}
			for _, source := range r.Overview.Sources {
				if want, ok := f.sources[source.Name]; ok && source.Summary != want {
					t.Errorf("%s: %s, want %s", source.Name, source.Summary, want)
				}
			}
			if len(f.sources) > len(r.Overview.Sources) {
				t.Errorf("Croft shows only %d sources", len(r.Overview.Sources))
			}
			if code != 1 {
				t.Errorf("exit code %d, want 1", code)
			}
			if f.trace != "" {
				if got := s.trace(t, "test film"); got != f.trace {
					t.Errorf("croft trace says %q, want %q", got, f.trace)
				}
			}
			f.repair(t)
			// An app that is still starting is "unknown", and would spoil the next fault.
			eventually(t, "everything to work again", func() error {
				if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
					return errors.New(r.says())
				}
				return nil
			})
		})
		if !ok {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}
}

// setPort changes where an app looks for its only download client, without testing it.
func setPort(t *testing.T, app service, port int) {
	t.Helper()
	var clients []object
	app.must(t, "GET", "/downloadclient", nil, &clients)
	for _, f := range clients[0]["fields"].([]any) {
		if field := f.(object); field["name"] == "port" {
			field["value"] = port
		}
	}
	app.must(t, "PUT", fmt.Sprintf("/downloadclient/%v?forceSave=true", clients[0]["id"]), clients[0], nil)
}
