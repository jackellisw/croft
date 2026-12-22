package packs_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// These answers follow the apps' source code and API documents, which the packs
// link to. The apps' own IDs and times are in them, and only the paths are made up.
const (
	series  = "5e81e51e51e51e51e51e51e51e51e51e"
	third   = "33333333333333333333333333333333"
	fourth  = "44444444444444444444444444444444"
	aFilm   = "22222222222222222222222222222222"
	watcher = "a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0a0"
)

func shownEpisode(id string, number int) string {
	return fmt.Sprintf(`{"Id":%q,"Name":"x","SeriesName":"A Show","SeriesId":%q,"ParentIndexNumber":1,"IndexNumber":%d,"Path":"/data/remote/%d.mkv"}`, id, series, number, number)
}

// itemsServer is Jellyfin and Emby, which share these calls.
func itemsServer(t *testing.T, sessions string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		q := map[string]string{}
		for name, values := range r.URL.Query() {
			q[strings.ToLower(name)] = values[0]
		}
		answer := func(items ...string) { _, _ = w.Write([]byte(`{"Items":[` + strings.Join(items, ",") + `]}`)) }
		film := `{"Id":"` + aFilm + `","Name":"Sintel","ProductionYear":2010,"Path":"/data/remote/sintel.mkv"`
		switch at := r.URL.Path + " " + q["ids"]; at {
		case "/Sessions ":
			_, _ = w.Write([]byte(sessions))
		case "/Shows/" + series + "/Episodes ":
			if q["startitemid"] != third || q["limit"] != "2" {
				t.Errorf("Croft asked for %s", r.URL)
			}
			answer(shownEpisode(third, 3), shownEpisode(fourth, 4))
		case "/Items " + fourth:
			answer(shownEpisode(fourth, 4))
		case "/Items " + aFilm:
			switch q["userid"] {
			case "":
				answer(film + "}")
			case watcher:
				answer(film + `,"UserData":{"PlaybackPositionTicks":3720000000}}`)
			}
		default:
			t.Errorf("Croft asked for %s", r.URL)
		}
	}
}

func itemSession(id, series string, at, length int) string {
	return fmt.Sprintf(`[{%s,"UserId":%q,"PlayState":{"PositionTicks":%d0000000},"NowPlayingItem":{"Id":%q,"SeriesId":%q,"RunTimeTicks":%d0000000,"MediaType":"Video"}}]`,
		privateBit, watcher, at, id, series, length)
}

func plexNext(t *testing.T, sessions string) http.HandlerFunc {
	t.Helper()
	episode := func(id, number int) string {
		return fmt.Sprintf(`{"ratingKey":"%d","type":"episode","title":"x","grandparentTitle":"A Show","grandparentRatingKey":"900","parentIndex":1,"index":%d,"Media":[{"Part":[{"id":%d,"file":"/data/remote/%d.mkv"}]}]}`, id, number, id, number)
	}
	return plex(t, map[string]string{
		"/status/sessions":                sessions,
		"/library/metadata/900/allLeaves": plexList(episode(902, 2) + "," + episode(903, 3) + "," + episode(904, 4)),
		"/library/metadata/904":           plexList(episode(904, 4)),
		"/library/metadata/200":           plexList(`{"ratingKey":"200","type":"movie","title":"Sintel","year":2010,"viewOffset":1,"Media":[{"Part":[{"id":200,"file":"/data/remote/sintel.mkv"}]}]}`),
	})
}

// streaming is a media server behind a mount.
func streaming(t *testing.T, id, image string, app http.HandlerFunc, mount m, more ...m) engine.Config {
	t.Helper()
	server := box(id, image, "media", "127.7.3.5")
	for _, b := range []m{server, mount} {
		b["Mounts"] = append(b["Mounts"].([]m), m{"Source": "/srv/mnt", "Destination": "/data", "Propagation": "rshared"})
	}
	cfg := world{
		ports: map[string]int{id: fake(t, "127.7.3.5", 0, false, app)},
		keys:  map[string]string{id: plexKey},
		boxes: append([]m{server, mount}, more...),
	}.config(t)
	cfg.HostMounts = func() ([]mounts.Entry, error) {
		return []mounts.Entry{{Path: "/srv/mnt/remote", Type: "fuse.rclone"}}, nil
	}
	cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
	return cfg
}

func rcloneBox(args ...string) m {
	c := box("rclone", "rclone/rclone:latest", "media", "127.7.3.6")
	c["Args"] = append([]string{"mount", "films:", "/data/remote"}, args...)
	return c
}

func TestWhatComesNext(t *testing.T) {
	same := func(sessions string) http.HandlerFunc { return itemsServer(t, sessions) }
	plexSession := func(id string, series string, at, length int) http.HandlerFunc {
		return plexNext(t, plexList(fmt.Sprintf(`{"type":"movie","ratingKey":%q,%s"viewOffset":%d000,"duration":%d000,%s}`, id, series, at, length, plexPrivate)))
	}
	stopped := func(app, id string, near bool, at int) engine.Upcoming {
		return engine.Upcoming{Container: app, ID: id, Title: "Sintel (2010)", At: time.Duration(at) * time.Second, Near: near}
	}
	for _, tt := range []struct {
		id, image     string
		film, episode http.HandlerFunc
		stopped       engine.Upcoming
		next          string
	}{
		{"jellyfin", "ghcr.io/linuxserver/jellyfin", same(itemSession(aFilm, "", 370, 888)), same(itemSession(third, series, 95, 100)), stopped("jellyfin", aFilm, false, 372), fourth},
		{"emby", "ghcr.io/linuxserver/emby", same(itemSession(aFilm, "", 370, 888)), same(itemSession(third, series, 95, 100)), stopped("emby", aFilm, false, 372), fourth},
		{"plex", plexImage, plexSession("200", "", 370, 888), plexSession("903", `"grandparentRatingKey":"900",`, 95, 100), stopped("plex", "200", true, 370), "904"},
	} {
		t.Run(tt.id, func(t *testing.T) {
			look := func(app http.HandlerFunc) (*engine.Scout, engine.Watched) {
				t.Helper()
				s, err := engine.NewScout(t.Context(), streaming(t, tt.id, tt.image, app, rcloneBox("--vfs-cache-mode", "full")))
				if err != nil {
					t.Fatal(err)
				}
				playing, err := s.Playing(t.Context())
				if err != nil || len(playing) != 1 {
					t.Fatalf("got %+v, %v", playing, err)
				}
				return s, playing[0]
			}
			s, w := look(tt.film)
			if got, err := s.Stopped(t.Context(), w); err != nil || got != tt.stopped {
				t.Errorf("stopped at %+v, %v", got, err)
			}
			s, w = look(tt.episode)
			got, err := s.After(t.Context(), w)
			if err != nil || !w.Ending() || got.ID != tt.next || got.Title != "A Show S1 E4" || got.Series == "" {
				t.Errorf("next is %+v, %v", got, err)
			}
		})
	}
}

// What the mounts keep of a film follows from their settings.
func TestWhatMountsKeep(t *testing.T) {
	withFiles := func(id, image, folder string, saved map[string]string) (m, map[string]string) {
		c := box(id, image, "media", "127.7.3.6")
		c["Mounts"] = []m{{"Source": "/nowhere/" + id, "Destination": folder}}
		return c, saved
	}
	infinidysk := func(performance string) http.HandlerFunc {
		return answers("", map[string]string{"/api/v1/settings": `{"revision":"x","settings":{"providers":[],"performance":{` + performance + `}}}`})
	}
	type mount struct {
		box   m
		saved map[string]string // by the place in the file
		app   http.HandlerFunc
		more  []m
	}
	from := func(c m, saved map[string]string) mount { return mount{box: c, saved: saved} }
	zurg := func(args string) mount {
		return from(withFiles("zurg", "ghcr.io/debridmediamanager/zurg:latest", "/config", map[string]string{"rclone_extra_args": args}))
	}
	free := func(args string) mount {
		return from(withFiles("zurg-free", "ghcr.io/debridmediamanager/zurg-public:v1.0.2", "/app/data", map[string]string{"rclone_extra_args": args}))
	}
	decypharr := func(saved map[string]string) mount {
		return from(withFiles("decypharr", decypharrImage, "/app", saved))
	}
	old := func(on string) mount {
		c, saved := withFiles("infinidysk-v1", "ghcr.io/infinidysk/infinidysk:v1.7.3", "/config", map[string]string{"ConfigValue": on})
		return mount{box: rcloneBox(), saved: saved, more: []m{c}}
	}
	disk := func(name string) string { return name + " keeps nothing of what was read" }
	unsure := func(name string) string { return "Croft can't tell whether " + name + " keeps what it reads" }
	for _, tt := range []struct {
		name  string
		mount mount
		why   string
	}{
		{"rclone as it comes", mount{box: rcloneBox()}, disk("rclone")},
		{"rclone with a cache", mount{box: rcloneBox("--vfs-cache-mode=full", "--vfs-cache-max-age", "1d")}, ""},
		{"rclone that only keeps what is written", mount{box: rcloneBox("--vfs-cache-mode=writes")}, disk("rclone")},
		{"InfiniDysk 2.x as it comes", mount{box: box("infinidysk-v2", "ghcr.io/infinidysk/infinidysk-next:v2.3.0", "media", "127.7.3.6"), app: infinidysk(`"disk_cache_enabled":null,"memory_cache_enabled":null`)}, ""},
		{"InfiniDysk 2.x with a disk cache", mount{box: box("infinidysk-v2", "ghcr.io/infinidysk/infinidysk-next:v2.3.0", "media", "127.7.3.6"), app: infinidysk(`"disk_cache_enabled":true,"disk_cache_max_age_hours":24,"memory_cache_enabled":false`)}, ""},
		{"InfiniDysk 2.x without any", mount{box: box("infinidysk-v2", "ghcr.io/infinidysk/infinidysk-next:v2.3.0", "media", "127.7.3.6"), app: infinidysk(`"disk_cache_enabled":false,"memory_cache_enabled":false`)}, disk("InfiniDysk 2.x")},
		{"InfiniDysk 1.x as it comes", old(""), "rclone and InfiniDysk 1.x keep nothing of what was read"},
		{"InfiniDysk 1.x with its cache", old("true"), ""},
		{"Zurg as it comes", zurg(""), ""},
		{"Zurg with its cache off", zurg("--vfs-cache-mode off"), disk("Zurg")},
		{"free Zurg as it comes", free("--vfs-cache-max-size 50G"), unsure("Zurg (free)")},
		{"free Zurg as Croft sets it up", free("--vfs-cache-mode full --vfs-cache-max-size 50G"), ""},
		{"Decypharr with its own mount", decypharr(map[string]string{"mount.type": "dfs"}), ""},
		{"Decypharr with rclone in it", decypharr(map[string]string{"mount.type": "rclone"}), disk("Decypharr")},
		{"Decypharr with rclone and a cache", decypharr(map[string]string{"mount.type": "rclone", "mount.rclone.vfs_cache_mode": "full"}), ""},
		{"Decypharr that says nothing", decypharr(nil), unsure("Decypharr")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := streaming(t, "jellyfin", "ghcr.io/linuxserver/jellyfin", itemsServer(t, "[]"), tt.mount.box, tt.mount.more...)
			if tt.mount.app != nil {
				port := fake(t, "127.7.3.6", 0, false, tt.mount.app)
				for i, p := range cfg.Packs {
					if p.ID == "infinidysk-v2" {
						cfg.Packs[i].Run.Ports = map[string]int{p.API.Port: port}
					}
				}
				cfg.Keys["infinidysk-v2"] = ownKey
			}
			cfg.ReadKey = func(_ context.Context, _, _ string, source pack.KeySource) (string, appkey.State) {
				if value := tt.mount.saved[source.At]; value != "" {
					return value, appkey.Found
				}
				return "", appkey.Missing
			}
			s, err := engine.NewScout(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			if streams, why := s.Helps(t.Context()); !streams || why != tt.why {
				t.Errorf("got %v, %q, want %q", streams, why, tt.why)
			}
		})
	}
}

// The review of a new stack says that warm up starts on, if it can help there.
func TestNewStackWarmsUp(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	for apps, want := range map[string]bool{
		"jellyfin, infinidysk-v2, radarr, prowlarr": true,
		"plex, infinidysk-v2, radarr, prowlarr":     true,
		"jellyfin, sabnzbd, radarr, prowlarr":       false,
		"infinidysk-v2, radarr, prowlarr":           false,
		// A small server has better things to do.
		"jellyfin, infinidysk-v2, radarr, prowlarr]\nspeed: balanced\nopen: [": true,
		"jellyfin, infinidysk-v2, radarr, prowlarr]\nspeed: light\nopen: [":    false,
	} {
		s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+apps+"]\n"), all)
		if err != nil {
			t.Fatal(err)
		}
		if sum, err := s.Summary(); err != nil || sum.WarmUp != want {
			t.Errorf("with %s, warm up starts on: %v, %v", apps, sum.WarmUp, err)
		}
	}
}
