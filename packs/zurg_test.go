package packs_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	zurgImage     = "ghcr.io/debridmediamanager/zurg:latest"
	freeZurgImage = "ghcr.io/debridmediamanager/zurg-public:latest"
	zurgLoading   = "Zurg is still loading its library."
	waitsForZurg  = "Croft can check this when Zurg is ready."
)

// These are what the free Zurg 1.0.2 answered, when it ran in a machine without a network.
const (
	zurgAccount = `{"id":1,"username":"rig","email":"rig@example.test","type":"premium","premium":8640000}`
	zurgStats   = `{"version":"v1.0.2","user_infos":[ACCOUNT],"library_size":SIZE,"config":{"password":"` + zurgSecret + `","plex_token":"` + zurgSecret + `"}}`
	zurgSecret  = "zurg-secret-0123456789" //nolint:gosec // It is made up.
)

func stats(account, size string) string {
	return strings.NewReplacer("ACCOUNT", account, "SIZE", size).Replace(zurgStats)
}

func TestFreeZurg(t *testing.T) {
	const (
		in     = "Zurg could log in to Real-Debrid when it started."
		out    = "Zurg couldn't log in to Real-Debrid when it started. Either the service refused its token, or Zurg couldn't reach it. Zurg tries again when you restart it."
		empty  = "Zurg is still loading its library, or your account has no films."
		loaded = "Zurg has loaded its library."
		odd    = "Croft doesn't understand an answer from Zurg (free)."
	)
	for _, tt := range []struct {
		name, stats           string
		account               pack.Status
		accountSay            string
		library               pack.Status
		librarySay            string
		accountDown, isLoaded bool
	}{
		{name: "works", stats: stats(zurgAccount, "12"), account: pack.OK, accountSay: in, library: pack.OK, librarySay: loaded},
		{name: "loading", stats: stats(zurgAccount, "0"), account: pack.OK, accountSay: in, library: pack.Unknown, librarySay: empty},
		// It still lists the films it knew before, but none of them plays.
		{name: "token refused", stats: stats("", "12"), account: pack.Broken, accountSay: out, library: pack.OK, librarySay: loaded},
		{name: "no paid time left", stats: stats(strings.Replace(zurgAccount, "8640000", "0", 1), "12"), account: pack.Broken,
			accountSay: "Zurg's Real-Debrid account had no paid time left when Zurg started.", library: pack.OK, librarySay: loaded},
		{name: "another shape", stats: `{"version":"v2"}`, account: pack.Unknown, accountSay: odd, library: pack.Unknown, librarySay: odd},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]engine.Result{}
			results := check(t, "zurg-free", map[string]string{"/http/version.txt": "zurg v1.0.2", "/stats": tt.stats})
			for _, r := range results {
				got[r.ID] = r
			}
			expect(t, got["app/answers"], pack.OK, "Zurg answers.")
			expect(t, got["app/account"], tt.account, tt.accountSay)
			expect(t, got["app/library"], tt.library, tt.librarySay)
			if _, there := got["app/mount"]; there {
				t.Error("Croft misses a mount that another container can make")
			}
			if out, _ := json.Marshal(results); strings.Contains(string(out), zurgSecret) || strings.Contains(string(out), "rig@example.test") {
				t.Errorf("the report holds something private: %s", out)
			}
		})
	}
}

// zurgBox is a Zurg that makes its own mount, as its public pages say to do it.
func zurgBox(image, ip, own string) m {
	c := box("zurg", image, "media", ip)
	c["Mounts"] = []m{
		{"Source": "/nowhere/zurg", "Destination": own, "RW": true},
		{"Source": "/zurg_mnt", "Destination": "/zurg_mnt", "Propagation": "rshared", "RW": true},
	}
	return c
}

// lookAtMount checks a stack whose Zurg has a mount in this state.
func lookAtMount(t *testing.T, w world, state mounts.State) map[string]engine.Result {
	t.Helper()
	cfg := w.config(t)
	cfg.HostMounts = func() ([]mounts.Entry, error) {
		return []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}, {Path: "/zurg_mnt/zurg", Type: "fuse.rclone", Device: "0:9"}}, nil
	}
	cfg.Probe = func(context.Context, string) mounts.State { return state }
	report, err := engine.Check(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]engine.Result{}
	for _, r := range report.Results {
		found[r.ID] = r
		t.Logf("%-28s %-8s %s by=%s", r.ID, r.Status, r.Say, r.BlockedBy)
	}
	for _, a := range report.Apps {
		if a.Container == "zurg" && len(a.Restart) > 0 && found["zurg/library"].Loading {
			t.Error("Croft offers to restart Zurg while it loads")
		}
	}
	return found
}

// While Zurg loads, its folders are empty or give errors. A restart, or clearing
// the mount, would make it begin again.
func TestZurgLoadsItsLibrary(t *testing.T) {
	for _, tt := range []struct {
		name    string
		loading bool
		mount   mounts.State
		status  pack.Status
		say     string
	}{
		{"ready", false, mounts.Live, pack.OK, "The mount works."},
		{"loading, and the folder is empty", true, mounts.Live, engine.Blocked, waitsForZurg},
		{"loading, and the folder gives errors", true, mounts.Failed, engine.Blocked, waitsForZurg},
		{"loading, and the folder looks dead", true, mounts.Dead, engine.Blocked, waitsForZurg},
		{"loading, and the folder hangs", true, mounts.Stuck, engine.Blocked, waitsForZurg},
		{"ready, and the mount is dead", false, mounts.Dead, pack.Broken, "The mount died, although Zurg is still running."},
		{"ready, and the mount hangs", false, mounts.Stuck, pack.Broken, "The mount isn't responding."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			port := fake(t, "127.7.5.1", 0, false, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method != http.MethodGet:
					t.Errorf("Croft sent %s %s", r.Method, r.URL)
				case r.URL.Path == "/ready" && tt.loading:
					w.Header().Set("Retry-After", "5")
					w.WriteHeader(http.StatusServiceUnavailable)
				case r.URL.Path == "/ready":
					_, _ = w.Write([]byte("ready\n"))
				case r.URL.Path == "/http/version.txt":
					_, _ = w.Write([]byte("zurg 2026.12.20.0100-nightly\n"))
				default:
					t.Errorf("Croft asked Zurg for %s", r.URL)
				}
			})
			got := lookAtMount(t, world{ports: map[string]int{"zurg": port}, boxes: []m{zurgBox(zurgImage, "127.7.5.1", "/config")}}, tt.mount)
			expect(t, got["zurg/answers"], pack.OK, "Zurg answers.")
			expect(t, got["zurg/mount"], tt.status, tt.say)
			if tt.loading {
				expect(t, got["zurg/library"], pack.Unknown, zurgLoading)
				for id, r := range got {
					if r.Fix != nil || r.Status == pack.Broken {
						t.Errorf("%s is %s with the fix %+v", id, r.Say, r.Fix)
					}
				}
			} else {
				expect(t, got["zurg/library"], pack.OK, "Zurg has loaded its library.")
			}
		})
	}
}

// Its own Compose file mounts the free Zurg with rclone in another container.
// That mount waits for Zurg too.
func TestFreeZurgBehindRclone(t *testing.T) {
	size := "0"
	port := fake(t, "127.7.5.2", 0, false, func(w http.ResponseWriter, r *http.Request) {
		answers("", map[string]string{"/http/version.txt": "zurg v1.0.2", "/stats": stats(zurgAccount, size)})(w, r)
	})
	mounter := box("rclone", "rclone/rclone:latest", "media", "127.7.5.3")
	mounter["Args"] = []string{"mount", "zurg:", "/data"}
	mounter["Mounts"] = []m{{"Source": "/zurg_mnt/zurg", "Destination": "/data", "Propagation": "rshared"}}
	w := world{ports: map[string]int{"zurg-free": port}, boxes: []m{box("zurg", freeZurgImage, "media", "127.7.5.2"), mounter}}

	got := lookAtMount(t, w, mounts.Stuck)
	expect(t, got["rclone/mount"], engine.Blocked, "Croft can check this when Zurg (free) is ready.")
	if _, there := got["zurg/mount"]; there {
		t.Error("Croft expects a mount from Zurg itself")
	}
	size = "12"
	got = lookAtMount(t, w, mounts.Stuck)
	expect(t, got["rclone/mount"], pack.Broken, "The mount isn't responding.")
	got = lookAtMount(t, w, mounts.Live)
	expect(t, got["rclone/mount"], pack.OK, "The mount works.")
}

func TestZurgStopped(t *testing.T) {
	for _, image := range []string{zurgImage, freeZurgImage} {
		c := zurgBox(image, "127.7.5.4", "/config")
		c["State"] = m{"Running": false, "ExitCode": 1}
		got := lookAtMount(t, world{boxes: []m{c}}, mounts.Dead)
		if r := got["zurg/running"]; r.Status != pack.Broken || !strings.Contains(r.Say, "stopped") {
			t.Errorf("%s: got %s %q", image, r.Status, r.Say)
		}
		for id, r := range got {
			if id != "zurg/running" && r.Status == pack.Broken {
				t.Errorf("%s is a second problem: %s", id, r.Say)
			}
		}
	}
}

// The mount keeps every file that somebody plays, so it can fill the disk with
// Zurg's own folder.
func TestZurgFillsItsDisk(t *testing.T) {
	port := fake(t, "127.7.5.5", 0, false, answers("", map[string]string{"/http/version.txt": "zurg", "/ready": "ready"}))
	w := world{ports: map[string]int{"zurg": port}, boxes: []m{zurgBox(zurgImage, "127.7.5.5", "/config")}}
	cfg := w.config(t)
	cfg.HostMounts = func() ([]mounts.Entry, error) { return []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}}, nil }
	cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
	cfg.Space = func(_ context.Context, path string) (mounts.Space, mounts.State) {
		return mounts.Space{Free: 0, Total: 1e12}, mounts.Live
	}
	report, err := engine.Check(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range report.Results {
		if r.ID == "zurg/room@/" && r.Status == pack.Broken && r.FullDisk == "/" {
			return
		}
	}
	t.Errorf("Croft doesn't see that Zurg's disk is full: %+v", report.Results)
}

// Radarr reaches the sponsor version as if it were qBittorrent.
func TestRadarrReachesZurg(t *testing.T) {
	port := fake(t, "127.7.5.6", 0, false, answers("", map[string]string{"/http/version.txt": "zurg", "/ready": "ready"}))
	rp := fake(t, "127.7.5.7", 0, false, answers("r", arr("Radarr", client("zurg", port))))
	got := world{ports: map[string]int{"zurg": port, "radarr": rp}, boxes: []m{
		box("zurg", zurgImage, "media", "127.7.5.6"), box("radarr", radarrImage, "media", "127.7.5.7", "RADARR__AUTH__APIKEY=r"),
	}}.look(t)
	expect(t, got["radarr/reaches-download-client@zurg"], pack.OK, "Radarr can reach Zurg.")
}
