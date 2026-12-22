package packs_test

import (
	"fmt"

	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const lidarrImage = "lscr.io/linuxserver/lidarr:latest"

// lidarr returns the answers of a Lidarr that works. Its folder is called music.
func lidarr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/v1/system/status": `{"appName":"Lidarr"}`, "/api/v1/health": "[]",
		"/api/v1/rootfolder":     `[{"name":"Music","path":"/music","accessible":true}]`,
		"/api/v1/downloadclient": "[]", "/api/v1/indexer": "[" + goodIndexer + "]",
	}
	for path, answer := range over {
		a[path] = answer
	}
	return a
}

// These are the faults that Lidarr shows by itself. The names of its health
// checks and the words come from its source.
func TestMusicManagerFaults(t *testing.T) {
	health := func(entries ...string) map[string]string {
		return map[string]string{"/api/v1/health": "[" + strings.Join(entries, ",") + "]"}
	}
	entry := func(source, kind, message string) string {
		return fmt.Sprintf(`{"source":%q,"type":%q,"message":%q}`, source, kind, message)
	}
	off := strings.Replace(goodIndexer, `"enableRss":true`, `"enableRss":false`, 1)
	for _, tt := range []struct {
		name string
		over map[string]string
		// want lists the checks that aren't plainly ok, with what they say.
		want []string
	}{
		{"nothing", nil, nil},
		{"another app answers", map[string]string{"/api/v1/system/status": `{"appName":"Prowlarr"}`}, []string{"answers broken Lidarr isn't answering."}},
		{"no library folder", map[string]string{"/api/v1/rootfolder": "[]"}, []string{"root-folders broken Lidarr has no library folder."}},
		{"a lost library folder", map[string]string{"/api/v1/rootfolder": `[{"name":"Music","path":"/music","accessible":false}]`}, []string{"root-folders broken Lidarr can't open its library folder /music."}},
		{"no search sites", map[string]string{"/api/v1/indexer": "[]"}, []string{"has-indexers broken Lidarr has no indexers."}},
		{"no search site switched on", map[string]string{"/api/v1/indexer": "[" + off + "]"}, []string{"has-indexers broken Lidarr has no indexer that it checks for new releases."}},
		{"no download client", health(entry("DownloadClientCheck", "warning", "No download client is available")), []string{"download-clients ok No download client is available"}},
		{
			"a wrong key for the download client", health(entry("DownloadClientCheck", "error", "Unable to communicate with SABnzbd. API Key Incorrect")),
			[]string{"download-clients broken Lidarr says: Unable to communicate with SABnzbd. API Key Incorrect"},
		},
		{
			"a client that is being avoided", health(entry("DownloadClientStatusCheck", "error", "All download clients are unavailable due to failures")),
			[]string{"rested-clients broken Lidarr stopped using its download clients for now, because they failed."},
		},
		{
			"one client of several that is being avoided", health(entry("DownloadClientStatusCheck", "warning", "Download clients unavailable due to failures: SABnzbd")),
			[]string{"rested-clients ok Download clients unavailable due to failures: SABnzbd"},
		},
		{"a search site that fails", health(entry("IndexerStatusCheck", "warning", "Indexers unavailable due to failures: Good")), []string{"indexers ok Indexers unavailable due to failures: Good"}},
		{"no search site works", health(entry("IndexerSearchCheck", "error", "No indexers")), []string{"indexers broken Lidarr says: No indexers"}},
		{"an artist's folder is gone", health(entry("RootFolderCheck", "error", "Missing root folder: /old")), []string{"used-folders ok Missing root folder: /old. This can be up to six hours old."}},
		{"it can't write its settings", health(entry("AppDataLocationCheck", "error", "Bad folder")), []string{"own-warnings broken Lidarr says: Bad folder"}},
		{"an artist left MusicBrainz", health(entry("RemovedArtistCheck", "error", "Artist X was removed from MusicBrainz")), []string{"other-warnings ok Artist X was removed from MusicBrainz"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, r := range check(t, "lidarr", lidarr(tt.over)) {
				line := strings.TrimPrefix(r.ID, "app/") + " " + string(r.Status) + " "
				switch {
				case r.Status == engine.Blocked:
				case r.Status != pack.OK:
					got = append(got, line+r.Say)
				case len(r.Notes) > 0:
					got = append(got, line+strings.Join(r.Notes, " "))
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}

// A fault in the music never says that films won't play.
func TestMusicManagerLinks(t *testing.T) {
	sab := fake(t, "127.12.0.1", 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
	films := fake(t, "127.12.0.2", 0, false, answers("r", arr("Radarr", client("sabnzbd", sab))))
	lidarrClient := func(host string, port int) map[string]string {
		return map[string]string{"/api/v1/downloadclient": client(host, port)["/api/v3/downloadclient"]}
	}
	at := 10
	for _, tt := range []struct {
		name string
		host string
		port int
		stop string
		id   string
		want pack.Status
		say  string
		// headline is all that the page says first.
		headline string
	}{
		{"it works", "sabnzbd", sab, "", "lidarr/reaches-download-client@sabnzbd", pack.OK, "Lidarr can reach SABnzbd.", ""},
		{"the wrong port", "sabnzbd", 1, "", "lidarr/reaches-download-client@sabnzbd", pack.Broken, "Lidarr looks for SABnzbd on the wrong port.", "Lidarr looks for SABnzbd on the wrong port."},
		{"its own container", "localhost", 1, "", "lidarr/reaches-download-client", pack.Broken, "Lidarr looks for SABnzbd inside its own container.", "Lidarr looks for SABnzbd inside its own container."},
		{"it stopped", "sabnzbd", sab, "lidarr", "lidarr/running", pack.Broken, "Lidarr stopped.", "Lidarr stopped."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at++
			ip := fmt.Sprintf("127.12.0.%d", at)
			port := fake(t, ip, 0, false, answers("l", lidarr(lidarrClient(tt.host, tt.port))))
			w := world{ports: map[string]int{"lidarr": port, "radarr": films, "sabnzbd": sab}, boxes: []m{
				box("lidarr", lidarrImage, "media", ip, "LIDARR__AUTH__APIKEY=l"),
				box("radarr", radarrImage, "media", "127.12.0.2", "RADARR__AUTH__APIKEY=r"),
				box("sabnzbd", sabImage, "media", "127.12.0.1"),
			}}
			w.stop(tt.stop)
			expect(t, w.look(t)[tt.id], tt.want, tt.say)
			w.says(t, tt.headline)
		})
	}
}

func (w world) stop(name string) {
	for _, b := range w.boxes {
		if b["Name"] == "/"+name {
			b["State"] = m{"ExitCode": 1}
		}
	}
}

// says checks the headline. With "", it only must not be about a problem.
func (w world) says(t *testing.T, headline string) overview.Picture {
	t.Helper()
	report, err := engine.Check(t.Context(), w.config(t))
	if err != nil {
		t.Fatal(err)
	}
	o := overview.Build(report, time.Now())
	if got := strings.Join(o.Headline, " "); headline != "" && got != headline || headline == "" && o.Status == pack.Broken {
		t.Errorf("Croft says %q, want %q", got, headline)
	}
	return overview.Paint(report, "server", time.Now())
}

// Prowlarr serves the films and the music. What goes wrong with the music is no
// problem on the way that a film takes.
func TestMusicSearchSites(t *testing.T) {
	films := fake(t, "127.12.1.1", 0, false, answers("r", arr("Radarr", nil)))
	music := fake(t, "127.12.1.2", 0, false, answers("l", lidarr(nil)))
	app := func(name string, port int) string {
		return fmt.Sprintf(`{"name":%[1]q,"implementation":%[1]q,"syncLevel":"fullSync","fields":[{"name":"baseUrl","value":"http://%[2]s:%[3]d"}]}`, name, strings.ToLower(name), port)
	}
	for i, tt := range []struct {
		name string
		port int
		stop string
		want pack.Status
		say  string
		// headline is what the page says first, and find how the search for films is.
		// Prowlarr has one report about all the apps that it serves. While one of
		// them has a problem, Croft can't tell how the others are.
		headline string
		find     overview.Health
	}{
		{"it works", music, "", pack.OK, "Prowlarr can reach Lidarr.", "", overview.Fine},
		{"the wrong port", 1, "", pack.Broken, "Prowlarr looks for Lidarr on the wrong port.", "Prowlarr looks for Lidarr on the wrong port.", overview.Unknown},
		{"it stopped", music, "lidarr", engine.Blocked, "", "Lidarr stopped.", overview.Unknown},
		{"the films stopped", music, "radarr", pack.OK, "", "New films won't be found. Radarr stopped.", overview.Broken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.12.1.%d", 10+i)
			port := fake(t, ip, 0, false, answers("p", map[string]string{
				"/api/v1/system/status": `{"appName":"Prowlarr"}`, "/api/v1/health": "[]", "/api/v1/indexer": `[{"enable":true}]`, "/api/v1/indexerproxy": "[]",
				"/api/v1/applications": "[" + app("Radarr", films) + "," + app("Lidarr", tt.port) + "]",
			}))
			w := world{ports: map[string]int{"prowlarr": port, "radarr": films, "lidarr": music, "sabnzbd": 1}, boxes: []m{
				box("prowlarr", "lscr.io/linuxserver/prowlarr", "media", ip, "PROWLARR__AUTH__APIKEY=p"),
				box("radarr", radarrImage, "media", "127.12.1.1", "RADARR__AUTH__APIKEY=r"),
				box("lidarr", lidarrImage, "media", "127.12.1.2", "LIDARR__AUTH__APIKEY=l"),
			}}
			w.stop(tt.stop)
			expect(t, w.look(t)["prowlarr/reaches-music-manager@lidarr"], tt.want, tt.say)
			for _, stop := range w.says(t, tt.headline).Routes[0].Stops {
				if stop.Name == "Find" && (stop.Health != tt.find || slices.Contains(stop.Apps, "lidarr")) {
					t.Errorf("the search for films is %+v, want %s", stop, tt.find)
				}
			}
		})
	}
}

// Navidrome says who it is without a login, and nothing about its library.
func TestMusicServer(t *testing.T) {
	about := func(kind string) map[string]string {
		return map[string]string{"/rest/getOpenSubsonicExtensions": `{"subsonic-response":{"status":"ok","version":"1.16.1","type":"` + kind + `","serverVersion":"0.65.0","openSubsonic":true}}`}
	}
	const works = "Navidrome answers. Croft doesn't test whether it finds your music."
	for i, tt := range []struct {
		name, kind, stop, id string
		want                 pack.Status
		say, headline        string
	}{
		{"it works", "navidrome", "", "navidrome/answers", pack.OK, works, ""},
		{"another music server answers", "gonic", "", "navidrome/answers", pack.Broken, "Navidrome isn't answering.", "Navidrome isn't answering."},
		{"it stopped", "navidrome", "navidrome", "navidrome/running", pack.Broken, "Navidrome stopped.", "Navidrome stopped."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.12.2.%d", 10+i)
			port := fake(t, ip, 0, false, answers("", about(tt.kind)))
			w := world{ports: map[string]int{"navidrome": port}, boxes: []m{box("navidrome", "deluan/navidrome:latest", "media", ip)}}
			w.stop(tt.stop)
			expect(t, w.look(t)[tt.id], tt.want, tt.say)
			w.says(t, tt.headline)
		})
	}
}

// Somebody adds music to a stack that Croft built. Nobody else hears about it.
func TestMusicInANewStack(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	read := func(apps string) setup.Stack {
		t.Helper()
		s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\napps: ["+apps+"]\n"), all)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	const films = "radarr, prowlarr, sabnzbd, qbittorrent, jellyfin, plex, emby"
	// words is everything that a person reads or gets, apart from the settings of SABnzbd.
	words := func(s setup.Stack, work setup.Work) string {
		sum, err := s.Summary()
		if err != nil {
			t.Fatal(err)
		}
		text := fmt.Sprint(sum, work.Title, work.Say, work.Finish)
		for _, step := range work.Steps {
			text += step.Say() + "\n"
			if step.File != nil && step.Container == "" {
				text += step.File.Text
			}
			if step.Folders != nil {
				text += strings.Join(step.Folders.Paths, "\n")
			}
			if step.Entry != nil {
				text += string(step.Entry.Body) + "\n"
			}
		}
		return text
	}
	free := func(string) bool { return false }
	plain := read(films)
	first, err := plain.Work(nil, setup.Now{Used: free})
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.ToLower(words(plain, first)); strings.Contains(text, "music") || strings.Contains(text, "lidarr") || strings.Contains(text, "navidrome") {
		t.Errorf("nobody asked for music, and Croft says\n%s", text)
	}

	written, err := plain.Compose()
	if err != nil {
		t.Fatal(err)
	}
	old, err := setup.Written(written, all)
	if err != nil {
		t.Fatal(err)
	}
	running := map[string]bool{}
	for _, name := range plain.Containers() {
		running[name] = true
	}
	musical := read(films + ", lidarr, navidrome")
	for name, start := range map[string]struct {
		old *setup.Stack
		now setup.Now
	}{
		"a new stack":  {nil, setup.Now{Used: free}},
		"one more app": {&old, setup.Now{Containers: running, Used: free}},
	} {
		t.Run(name, func(t *testing.T) {
			work, err := musical.Work(start.old, start.now)
			if err != nil {
				t.Fatal(err)
			}
			text := words(musical, work)
			for _, want := range []string{
				"/srv/media/data/library for films, TV and music",
				"/srv/media/data/library/music\n",
				"/srv/media/data:/data\n",
				"ND_MUSICFOLDER: /data/library/music\n",
				`- "4533:4533"`,
				`- "127.0.0.1:8686:8686"`,
				`{"defaultMetadataProfileId":1,"defaultMonitorOption":"all","defaultNewItemMonitorOption":"all","defaultQualityProfileId":3,"name":"Music","path":"/data/library/music"}`,
				`{"name":"musicCategory","value":"audio"}`,
				`{"name":"musicCategory","value":"music"}`,
				`{"name":"baseUrl","value":"http://lidarr:8686"}`,
				"Open Lidarr at http://localhost:8686 to choose a login. Its music goes in /data/library/music.",
				"Open Navidrome at http://localhost:4533 to make your account.",
			} {
				if !strings.Contains(text, want) {
					t.Errorf("%q isn't in\n%s", want, text)
				}
			}
			// The three media servers see the music too, and nobody but Lidarr can change it.
			if n := strings.Count(text, "/srv/media/data/library:/data/library:ro"); n != 4 {
				t.Errorf("%d apps can only read the library, want 4", n)
			}
		})
	}
	// Navidrome only reads.
	data, err := read("navidrome").Compose()
	if err != nil || !strings.Contains(string(data), "/srv/media/data/library:/data/library:ro") || !strings.Contains(string(data), "user: 1000:1000") {
		t.Errorf("%v\n%s", err, data)
	}
}
