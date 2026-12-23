package engine_test

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const providerPack = `
format: 1
id: provider
name: Provider
job: stream-mount
recognise: {images: [test/provider], command: mount}
provides: [streams]
`

const playerPack = `
format: 1
id: player
name: Player
job: media-server
recognise: {images: ["*/player"], version_env: PLAYER_VERSION}
run:
  image: example.org/test/player
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
  folders: {config: /config}
  user_env: [PUID, PGID]
needs:
  - {folder: streams, access: read}
api:
  port: web
  header: X-Key
  value: "{key}"
  key: [{env: PLAYER_KEY}, {file: /config/settings.json, format: json, at: key}]
  ask: Paste a key.
calls:
  info: {get: /info, effect: none}
  folders: {get: /folders, effect: none}
  newest: {get: /newest, effect: none}
  file: {get: "/file/{id}", effect: none, reads_media: true}
checks:
  - id: answers
    call: info
    must: {at: name, exists: true}
    ok: Player answers.
    broken: Player isn't answering.
  - id: folders
    after: [answers]
    call: folders
    each: .
    paths: paths
    empty: {status: broken, say: Player has no folders.}
    ok: Player sees its folders.
    broken: "Player can't see {name}."
  - id: plays
    after: [folders]
    call: newest
    each: items
    read: file
    file: path
    empty: {status: skipped, say: Player has no films yet.}
    ok: "Player can read {name}."
    broken: "Player can't read {name}."
backup: {include: [/config]}
`

// A stack is a healthy pair of apps. Each test breaks one part of it.
type stack struct {
	// scope is the stack that Croft looks after. Without one, that is everything.
	scope      docker.Scope
	logs       string // what every container wrote
	containers []map[string]any
	// answers holds the player's answer for each path, with or without its query.
	// A path without one gives 404.
	answers map[string]string
	// faulty is a path whose answer comes with the status 503.
	faulty string
	// locked is a path that needs a login which Croft can't have.
	locked string
	// wordless is a path that answers with the status 204, and keyless the status
	// for a call without the right key, if it isn't 401.
	wordless string
	keyless  int
	// moved holds the page that the player sends a caller to, for each path.
	moved map[string]string
	key   string
	// want is the key that the player accepts. Without one, that is "right".
	want string
	// saved is what reading the player's settings gives.
	saved      string
	savedState appkey.State
	table      []mounts.Entry
	folders    map[string]mounts.State
	// links holds the links on this machine. gone holds paths that aren't there.
	links map[string]string
	gone  []string
	media bool
	noApp bool
	// checks and extraCalls add to the player's pack.
	checks, extraCalls string
	// keeps adds to the provider's pack.
	keeps string
	// more is the pack of one more app, which needs no key.
	more string
	// inside is the mount table that the player's container sees.
	inside []mounts.Entry
	owner  mounts.Owner
	// compose is the Compose file, and imageID what Docker has for every image name.
	compose, imageID string
	// stop ends the check when the player gets its first call.
	stop func()

	// film replaces how the player sends a file. part is how a read on this
	// machine goes.
	film http.HandlerFunc
	part func(path string, offset, length int64) (mounts.Part, mounts.State)

	mu    sync.Mutex
	calls []string
	// ranges holds the parts of a file that the player was asked for.
	ranges []string
	// playing counts the films being read now, and together is the most at one time.
	playing, together int
}

func healthy() *stack {
	return &stack{
		containers: []map[string]any{
			container("films", "registry.example:5000/test/player:1@sha256:0", nil, "rslave"),
			container("source", "test/provider", []string{"mount", "films:"}, "rshared"),
		},
		answers: map[string]string{
			"/info":          `{"name":"player"}`,
			"/folders":       `[{"name":"Films","paths":["/data/films"]}]`,
			"/newest":        `{"items":[{"id":10000000,"name":"A Film","path":"/library/a/film.mkv"},{"id":2,"name":"B Film","path":"/library/b.mkv"}]}`,
			"/file/10000000": strings.Repeat("x", 2<<20),
			"/file/2":        "a short film on disk",
		},
		key:     "right",
		table:   []mounts.Entry{{Path: "/", Type: "ext4"}, {Path: "/srv/mnt/remote", Type: "fuse.test"}},
		folders: map[string]mounts.State{"/srv/mnt/remote": mounts.Live, "/srv/mnt/films": mounts.Live},
		links:   map[string]string{"/srv/library/a": "/data/remote/a"},
		media:   true,
	}
}

func container(name, image string, args []string, propagation string) map[string]any {
	return map[string]any{
		"Id": name, "Name": "/" + name, "Args": args,
		"State":      map[string]any{"Running": true},
		"Config":     map[string]any{"Image": image},
		"HostConfig": map[string]any{"NetworkMode": "host"},
		"Mounts": []map[string]any{
			{"Source": "/srv/mnt", "Destination": "/data", "Propagation": propagation},
			{"Source": "/srv/settings", "Destination": "/config", "Propagation": "rprivate"},
			{"Source": "/srv/library", "Destination": "/library", "Propagation": "rprivate"},
		},
	}
}

func (s *stack) check(t *testing.T) engine.Report {
	t.Helper()
	report, err := s.checkWith(t, t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func (s *stack) checkWith(t *testing.T, ctx context.Context) (engine.Report, error) { //nolint:revive // The test comes first.
	t.Helper()
	return engine.Check(ctx, s.config(t, s.packs(t)...))
}

func (s *stack) packs(t *testing.T) []pack.Pack {
	t.Helper()
	player := strings.NewReplacer("PORT", s.serveApp(t), "checks:\n", s.extraCalls+"checks:\n", "backup:", s.checks+"backup:").Replace(playerPack)
	packs := []pack.Pack{parse(t, providerPack+s.keeps), parse(t, player)}
	if s.more != "" {
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s.locked != "" && r.URL.Path == s.locked {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			body, ok := s.answers[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(app.Close)
		port := strconv.Itoa(app.Listener.Addr().(*net.TCPAddr).Port)
		packs = append(packs, parse(t, strings.ReplaceAll(s.more, "PORT", port)))
	}
	return packs
}

// config connects the engine to this stack.
func (s *stack) config(t *testing.T, packs ...pack.Pack) engine.Config {
	t.Helper()
	return engine.Config{
		Space:      lotsOfRoom,
		Packs:      packs,
		Docker:     docker.New(s.serveDocker(t)).Only(s.scope),
		Keys:       map[string]string{"films": s.key},
		ReadMedia:  s.media,
		HostMounts: func() ([]mounts.Entry, error) { return s.table, nil },
		Probe: func(_ context.Context, path string) mounts.State {
			if state, ok := s.folders[path]; ok {
				return state
			}
			return mounts.Missing
		},
		ContainerMounts: func(int) ([]mounts.Entry, error) { return s.inside, nil },
		ComposeFile:     func(string) ([]byte, error) { return []byte(s.compose), nil },
		SameUsers:       func(int) bool { return true },
		ReadPart: func(_ context.Context, path string, offset, length int64) (mounts.Part, mounts.State) {
			if s.part == nil {
				t.Errorf("read %s on this machine", path)
				return mounts.Part{}, mounts.Failed
			}
			return s.part(path, offset, length)
		},
		Owner: func(context.Context, string) (mounts.Owner, mounts.State) { return s.owner, mounts.Live },
		ReadKey: func(_ context.Context, root, file string, _ pack.KeySource) (string, appkey.State) {
			if at := root + " " + file; at != "/srv/settings settings.json" {
				t.Errorf("read a key from %q", at)
			}
			return s.saved, s.savedState
		},
		FirstLink: func(_ context.Context, path string) (mounts.Link, mounts.State) {
			if slices.Contains(s.gone, path) {
				return mounts.Link{}, mounts.Missing
			}
			for at, target := range s.links {
				if path == at || strings.HasPrefix(path, at+"/") {
					return mounts.Link{Path: at, Target: target}, mounts.Live
				}
			}
			if strings.HasPrefix(path, "/srv/mnt/remote/") {
				t.Errorf("looked inside the mount, at %s", path)
			}
			return mounts.Link{}, mounts.Live
		},
	}
}

func (s *stack) serveApp(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.calls = append(s.calls, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		if s.stop != nil {
			s.stop()
			<-r.Context().Done()
			return
		}
		if to := s.moved[r.URL.Path]; to != "" {
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		if r.URL.Path != "/info" && r.Header.Get("X-Key") != cmp.Or(s.want, "right") {
			w.WriteHeader(cmp.Or(s.keyless, http.StatusUnauthorized))
			return
		}
		if s.wordless != "" && r.URL.Path == s.wordless {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, ok := s.answers[r.URL.RequestURI()]
		if !ok {
			body, ok = s.answers[r.URL.Path]
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == s.faulty {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, body)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/file/") {
			s.mu.Lock()
			s.playing++
			s.together = max(s.together, s.playing)
			s.ranges = append(s.ranges, r.Header.Get("Range"))
			s.mu.Unlock()
			if s.film != nil {
				s.film(w, r)
				return
			}
			time.Sleep(20 * time.Millisecond)
			defer func() {
				s.mu.Lock()
				s.playing--
				s.mu.Unlock()
			}()
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	}))
	t.Cleanup(server.Close)
	if s.noApp {
		server.Close()
	}
	return strconv.Itoa(server.Listener.Addr().(*net.TCPAddr).Port)
}

func (s *stack) serveDocker(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(s.containers)
	})
	for _, c := range s.containers {
		mux.HandleFunc("GET /containers/"+c["Id"].(string)+"/json", func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(c)
		})
		mux.HandleFunc("GET /containers/"+c["Id"].(string)+"/logs", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, s.logs)
		})
	}
	mux.HandleFunc("GET /images/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Id": s.imageID})
	})
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(mux)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	return socket
}

func parse(t *testing.T, text string) pack.Pack {
	t.Helper()
	p, err := pack.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// statuses maps each result to its status, with the cause after a blocked one.
func statuses(r engine.Report) map[string]string {
	got := map[string]string{}
	for _, result := range r.Results {
		got[result.ID] = strings.TrimSpace(string(result.Status) + " " + result.BlockedBy)
	}
	return got
}

func TestCheck(t *testing.T) {
	allOK := map[string]string{
		"films/running": "ok", "films/answers": "ok", "films/folders": "ok", "films/plays": "ok", "films/plays@source": "ok",
		"source/running": "ok", "source/mount": "ok",
	}
	tests := []struct {
		name  string
		fault func(*stack)
		// want lists the results that differ from a healthy stack.
		want map[string]string
		// say is the sentence for each problem, or for the first unknown when there are none.
		say []string
	}{
		{name: "healthy", fault: func(*stack) {}},
		{
			name: "the mount's container stopped",
			fault: func(s *stack) {
				s.containers[1]["State"] = map[string]any{"ExitCode": 137}
				s.folders["/srv/mnt/remote"] = mounts.Dead
			},
			want: map[string]string{"source/running": "broken", "source/mount": "blocked source/running", "films/plays@source": "blocked source/running", "films/folders@source": "blocked source/running"},
			say:  []string{"The mount died because Provider stopped."},
		},
		{
			name:  "the mount died but its container runs",
			fault: func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Dead },
			want:  map[string]string{"source/mount": "broken", "films/plays@source": "blocked source/mount", "films/folders@source": "blocked source/mount"},
			say:   []string{"The mount died, although Provider is still running."},
		},
		{
			name:  "the mount is stuck",
			fault: func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Stuck },
			want:  map[string]string{"source/mount": "broken", "films/plays@source": "blocked source/mount", "films/folders@source": "blocked source/mount"},
			say:   []string{"The mount isn't responding."},
		},
		{
			name: "nothing is mounted",
			fault: func(s *stack) {
				s.table = s.table[:1]
				s.gone = []string{"/srv/mnt/remote/a/film.mkv"}
			},
			want: map[string]string{"source/mount": "broken", "films/plays@source": "blocked source/mount", "films/folders@source": "blocked source/mount"},
			say:  []string{"Provider is running, but it hasn't mounted anything."},
		},
		{
			name:  "Croft may not look at the mount",
			fault: func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Denied },
			want:  map[string]string{"source/mount": "unknown"},
			say:   []string{"Croft can't look inside the mount."},
		},
		{
			name: "the player has only just started",
			fault: func(s *stack) {
				s.noApp = true
				s.containers[0]["State"] = map[string]any{"Running": true, "StartedAt": time.Now().Add(-5 * time.Second)}
			},
			want: map[string]string{"films/answers": "unknown", "films/folders": "unknown", "films/plays": "unknown", "films/plays@source": "unknown"},
			say:  []string{"Player started a moment ago, and it isn't answering yet."},
		},
		{
			name: "Docker keeps starting the player again",
			fault: func(s *stack) {
				s.noApp = true
				s.containers[0]["State"] = map[string]any{"Running": true, "StartedAt": time.Now().Add(-5 * time.Second)}
				s.containers[0]["RestartCount"] = 7
			},
			want: map[string]string{"films/answers": "broken", "films/folders": "blocked films/answers", "films/plays": "blocked films/answers", "films/plays@source": "blocked films/answers", "films/folders@source": "blocked films/answers"},
			say:  []string{"Player isn't answering."},
		},
		{
			name:  "the app doesn't answer",
			fault: func(s *stack) { s.noApp = true },
			want:  map[string]string{"films/answers": "broken", "films/folders": "blocked films/answers", "films/plays": "blocked films/answers", "films/plays@source": "blocked films/answers", "films/folders@source": "blocked films/answers"},
			say:   []string{"Player isn't answering."},
		},
		{
			name:  "the app has no address of its own",
			fault: func(s *stack) { s.containers[0]["HostConfig"] = map[string]any{"NetworkMode": "container:vpn"} },
			want:  map[string]string{"films/answers": "unknown", "films/folders": "unknown", "films/plays": "unknown", "films/plays@source": "unknown"},
			say:   []string{"Croft can't reach Player to ask."},
		},
		{
			name:  "no key",
			fault: func(s *stack) { s.key = "" },
			want:  map[string]string{"films/folders": "unknown", "films/plays": "unknown", "films/plays@source": "unknown"},
			say:   []string{"Croft needs a key for Player."},
		},
		{
			name:  "wrong key",
			fault: func(s *stack) { s.key = "wrong" },
			want:  map[string]string{"films/folders": "unknown", "films/plays": "unknown", "films/plays@source": "unknown"},
			say:   []string{"Player didn't accept Croft's key."},
		},
		{
			name:  "an answer is missing a field",
			fault: func(s *stack) { s.answers["/folders"] = `[{"name":"Films"}]` },
			want:  map[string]string{"films/folders": "unknown", "films/folders@source": "unknown"},
			say:   []string{"Croft doesn't understand an answer from Player."},
		},
		{
			name:  "a folder is missing",
			fault: func(s *stack) { delete(s.folders, "/srv/mnt/films") },
			want:  map[string]string{"films/folders": "broken", "films/plays": "blocked films/folders", "films/plays@source": "blocked films/folders"},
			say:   []string{"Player can't see Films."},
		},
		{
			name:  "no films",
			fault: func(s *stack) { s.answers["/newest"] = `{"items":[]}` },
			want:  map[string]string{"films/plays": "skipped", "films/plays@source": "skipped"},
		},
		{
			name:  "the film doesn't read",
			fault: func(s *stack) { delete(s.answers, "/file/10000000") },
			want:  map[string]string{"films/plays@source": "broken"},
			say:   []string{"Player can't read A Film."},
		},
		{
			name: "a title holds terminal codes",
			fault: func(s *stack) {
				s.answers["/newest"] = `{"items":[{"id":"../info","name":"\u001b[2JBad\nFilm\u202e","path":"/library/b.mkv"}]}`
			},
			want: map[string]string{"films/plays": "broken", "films/plays@source": "skipped"},
			say:  []string{"Player can't read [2JBadFilm."},
		},
		{
			name: "the mount has gone, and so has everything behind the links",
			fault: func(s *stack) {
				s.table = s.table[:1]
				s.gone = []string{"/srv/mnt/remote/a/film.mkv"}
				s.containers[1]["State"] = map[string]any{"ExitCode": 0}
				delete(s.answers, "/file/10000000")
			},
			want: map[string]string{"source/running": "broken", "source/mount": "blocked source/running", "films/plays@source": "blocked source/running", "films/folders@source": "blocked source/running"},
			say:  []string{"The mount died because Provider stopped."},
		},
		{
			name: "every film is on a mount Croft doesn't know",
			fault: func(s *stack) {
				s.table = append(s.table, mounts.Entry{Path: "/srv/library", Type: "fuse.other"})
			},
			want: map[string]string{"films/plays": "unknown", "films/plays@source": "unknown"},
			say:  []string{"Croft couldn't find a film on disk to test."},
		},
		{
			name: "a library folder is inside the mount that stopped",
			fault: func(s *stack) {
				s.answers["/folders"] = `[{"name":"Films","paths":["/data/films"]},{"name":"Streams","paths":["/data/remote/films"]}]`
				s.containers[1]["State"] = map[string]any{"ExitCode": 137}
				s.folders["/srv/mnt/remote"] = mounts.Dead
			},
			want: map[string]string{"source/running": "broken", "source/mount": "blocked source/running", "films/plays@source": "blocked source/running", "films/folders@source": "blocked source/running"},
			say:  []string{"The mount died because Provider stopped."},
		},
		{
			name: "a library folder was inside the mount, which has gone",
			fault: func(s *stack) {
				s.answers["/folders"] = `[{"name":"Films","paths":["/data/films"]},{"name":"Streams","paths":["/data/remote/films"]}]`
				s.table = s.table[:1]
				s.gone = []string{"/srv/mnt/remote/a/film.mkv"}
			},
			want: map[string]string{"source/mount": "broken", "films/plays@source": "blocked source/mount", "films/folders@source": "blocked source/mount"},
			say:  []string{"Provider is running, but it hasn't mounted anything."},
		},
		{
			name: "a library folder inside a mount that works has gone",
			fault: func(s *stack) {
				s.answers["/folders"] = `[{"name":"Films","paths":["/data/films"]},{"name":"Streams","paths":["/data/remote/films"]}]`
			},
			want: map[string]string{"films/folders@source": "broken", "films/plays@source": "blocked films/folders@source"},
			say:  []string{"Player can't see Streams."},
		},
		{
			name: "the newest film on disk only holds an address",
			fault: func(s *stack) {
				s.answers["/newest"] = `{"items":[{"id":3,"name":"Remote Film","path":"/library/remote.STRM"},{"id":2,"name":"B Film","path":"/library/b.mkv"}]}`
				s.answers["/file/3"] = "from a paid provider"
			},
			want: map[string]string{"films/plays@source": "unknown"},
			say:  []string{"Croft couldn't find a film from the mount to test."},
		},
		{
			name: "every film on disk only holds an address",
			fault: func(s *stack) {
				s.answers["/newest"] = `{"items":[{"id":3,"name":"Remote Film","path":"/library/remote.strm"}]}`
				s.answers["/file/3"] = "from a paid provider"
				s.media = false
			},
			want: map[string]string{"films/plays": "unknown", "films/plays@source": "unknown"},
			say:  []string{"Croft couldn't find a film on disk to test."},
		},
		{
			name:  "nobody asked to read media",
			fault: func(s *stack) { s.media = false },
			want:  map[string]string{"films/plays@source": "unknown"},
			say:   []string{"Croft hasn't tested whether Player can play from the mount. The test reads part of a real file, which can use data from your provider."},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := healthy()
			tt.fault(s)
			report := s.check(t)

			want := map[string]string{}
			for id, status := range allOK {
				want[id] = status
			}
			for id, status := range tt.want {
				want[id] = status
			}
			if got := statuses(report); !reflect.DeepEqual(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}

			var say []string
			for _, p := range report.Problems() {
				say = append(say, p.Say)
			}
			if say == nil {
				for _, r := range report.Results {
					if r.Status == pack.Unknown {
						say = []string{r.Say}
						break
					}
				}
			}
			if !reflect.DeepEqual(say, tt.say) {
				t.Errorf("said %q, want %q", say, tt.say)
			}
			for _, call := range s.calls {
				if !strings.HasPrefix(call, "GET ") {
					t.Errorf("sent %q, want only GET", call)
				}
				if call == "GET /file/3" || !s.media && strings.Contains(call, "/file/10000000") {
					t.Error("read from the mount without being asked")
				}
			}
		})
	}
}

// Two programs can put their mounts in one shared folder. A fault in one must
// not send the user to restart the other.
func TestTwoMountsInOneFolder(t *testing.T) {
	stackWith := func(argsA, argsB []string) *stack {
		s := healthy()
		s.table = []mounts.Entry{{Path: "/srv/mnt/a", Type: "fuse"}, {Path: "/srv/mnt/b", Type: "fuse"}}
		s.folders["/srv/mnt/a"], s.folders["/srv/mnt/b"] = mounts.Dead, mounts.Live
		s.links = nil
		s.containers[1] = container("a", "test/provider", argsA, "rshared")
		s.containers = append(s.containers, container("b", "test/provider", argsB, "rshared"))
		return s
	}
	says := func(r engine.Report) []string {
		var said []string
		for _, p := range r.Problems() {
			said = append(said, p.ID+": "+p.Fix.Command)
		}
		return said
	}

	s := stackWith([]string{"mount", "x:", "/data/a"}, []string{"mount", "x:", "/data/b/"})
	s.containers[1]["State"] = map[string]any{"ExitCode": 137}
	if got, want := says(s.check(t)), []string{"a/running: sudo umount -l /srv/mnt/a && docker restart a"}; !slices.Equal(got, want) {
		t.Errorf("a stopped: got %q, want %q", got, want)
	}

	// The commands don't say who made which mount, so Croft must not guess.
	r := stackWith([]string{"mount", "x:"}, []string{"mount", "x:"}).check(t)
	if got := says(r); got != nil {
		t.Errorf("no way to tell: got %q, want no advice", got)
	}
	if got := statuses(r); got["a/mount"] != "unknown" || got["b/mount"] != "unknown" {
		t.Errorf("no way to tell: got %v", got)
	}
}

// A media server can fail when two first plays arrive together. Croft would then
// report a fault that it caused itself.
func TestPlaysOneFilmAtATime(t *testing.T) {
	s := healthy()
	if got := statuses(s.check(t)); got["films/plays"] != "ok" || got["films/plays@source"] != "ok" {
		t.Fatalf("both films should play: %v", got)
	}
	if s.together != 1 {
		t.Errorf("Croft read %d films at once, want 1", s.together)
	}
}

func TestNotes(t *testing.T) {
	s := healthy()
	s.checks = `  - id: warnings
    after: [answers]
    call: folders
    each: .
    must: {at: type, not_in: [error]}
    note: {only: [{at: type, is: warning}], say: "{name}"}
    empty: {status: ok, say: Nothing.}
    ok: Player reports no errors.
    broken: "Player says {name}."
`
	ask := func(folders string) engine.Result {
		s.answers["/folders"] = folders
		r := s.check(t)
		return r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/warnings" })]
	}
	if got := ask(`[{"type":"warning","name":"An update is out"},{"type":"notice","name":"Hello"}]`); got.Status != pack.OK || !slices.Equal(got.Notes, []string{"An update is out"}) {
		t.Errorf("a warning: got %+v", got)
	}
	if got := ask(`[{"type":"warning","name":"An update is out"},{"type":"error","name":"no disk"}]`); got.Status != pack.Broken || got.Say != "Player says no disk." || got.Down {
		t.Errorf("an error: got %+v", got)
	}
}

// An app without an API still shows by a redirect whether somebody set it up.
func TestAnswerIsARedirect(t *testing.T) {
	s := healthy()
	s.extraCalls = "  home: {get: /home, effect: none, open: true, redirect: true}\n"
	s.checks = `  - id: shelf
    after: [answers]
    call: home
    must: {at: ., is: /login}
    ok: Player has a shelf.
    broken: Player has no shelf.
`
	for to, want := range map[string]string{"/login?next=/home": "Player has a shelf.", "/setup": "Player has no shelf."} {
		s.moved, s.calls = map[string]string{"/home": to}, nil
		r := s.check(t)
		if got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/shelf" })].Say; got != want {
			t.Errorf("with a redirect to %s, Croft says %q, want %q", to, got, want)
		}
		if slices.Contains(s.calls, "GET /setup") || slices.Contains(s.calls, "GET /login") {
			t.Errorf("Croft followed the redirect: %q", s.calls)
		}
	}
	s.moved, s.answers["/home"] = nil, "{}"
	if got := statuses(s.check(t))["films/shelf"]; got != "unknown" {
		t.Errorf("without a redirect, the shelf is %s", got)
	}
}

// Some health pages say what is wrong with a status that usually means no answer.
func TestAnswerWithAFault(t *testing.T) {
	s := healthy()
	s.answers["/health"], s.faulty = `{"shelf":"gone"}`, "/health"
	s.checks = `  - id: shelf
    after: [answers]
    call: health
    must: {at: shelf, is: here}
    ok: Player has its shelf.
    broken: Player has no shelf.
`
	for faults, want := range map[string]string{", faults: [503]": "Player has no shelf.", "": "Croft didn't get an answer from Player."} {
		s.extraCalls = "  health: {get: /health, effect: none" + faults + "}\n"
		r := s.check(t)
		if got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/shelf" })].Say; got != want {
			t.Errorf("with %q, Croft says %q, want %q", faults, got, want)
		}
	}
}

// Some apps say how a thing is only when they are asked about that one.
func TestAsksAboutEachItem(t *testing.T) {
	s := healthy()
	s.faulty = "/rooms/attic/door"
	s.extraCalls = "  rooms: {get: /rooms, effect: none}\n  door: {get: \"/rooms/{name}/door\", effect: none, faults: [503]}\n"
	s.checks = `  - id: doors
    after: [answers]
    call: rooms
    each: .
    only: [{at: used, is: true}]
    then: door
    must: {at: answer.lock, exists: true}
    empty: {status: skipped, say: Player uses no rooms.}
    ok: Player can open its rooms.
    broken: "Player can't open the {name}."
`
	const cellar, hall = `{"name":"cellar","used":true}`, `{"name":"hall","used":true}`
	s.answers["/rooms/cellar/door"], s.answers["/rooms/attic/door"] = `{"lock":"new"}`, `{"error":"no lock"}`
	for _, tt := range []struct{ rooms, want string }{
		{"[" + cellar + "]", "Player can open its rooms."},
		{"[" + cellar + `,{"name":"attic","used":true}]`, "Player can't open the attic."},
		{"[" + cellar + `,{"name":"attic","used":false}]`, "Player can open its rooms."},
		{`[{"name":"attic","used":false}]`, "Player uses no rooms."},
		// The hall gives no answer, which says nothing about its door.
		{"[" + cellar + "," + hall + "]", "Croft didn't get an answer from Player."},
		{"[" + hall + `,{"name":"attic","used":true}]`, "Player can't open the attic."},
		{`[{"name":"..","used":true}]`, "Croft can't reach Player to ask."},
		{`["cellar"]`, "Croft doesn't understand an answer from Player."},
		{"[" + strings.Repeat(cellar+",", 20) + cellar + "]", "Croft doesn't understand an answer from Player."},
	} {
		s.answers["/rooms"], s.calls = tt.rooms, nil
		r := s.check(t)
		if got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/doors" })].Say; got != tt.want {
			t.Errorf("with %.80s, Croft says %q, want %q", tt.rooms, got, tt.want)
		}
		if strings.Contains(tt.rooms, `"attic","used":false`) && slices.Contains(s.calls, "GET /rooms/attic/door") {
			t.Error("Croft asked about a room that isn't used")
		}
	}
}

// A date can be too long ago to be good news.
func TestDateIsRecent(t *testing.T) {
	s := healthy()
	s.extraCalls = "  copy: {get: /copy, effect: none}\n"
	s.checks = `  - id: copied
    after: [answers]
    call: copy
    must: {at: at, within_hours: 48}
    ok: Player made a copy.
    broken: Player made no copy in two days.
`
	ago := func(hours int) string {
		return `"` + time.Now().Add(-time.Duration(hours)*time.Hour).Format(time.RFC3339) + `"`
	}
	for at, want := range map[string]pack.Status{ago(1): pack.OK, ago(47): pack.OK, ago(49): pack.Broken, "null": pack.Broken, `"Never"`: pack.Broken} {
		s.answers["/copy"] = `{"at":` + at + `}`
		if got := statuses(s.check(t))["films/copied"]; got != string(want) {
			t.Errorf("with a copy at %s, the check is %s, want %s", at, got, want)
		}
	}
}

// An app can say "nothing" with a status and no words at all.
func TestAnswerWithoutWords(t *testing.T) {
	s := healthy()
	s.wordless = "/owner"
	s.checks = `  - id: owned
    after: [answers]
    call: owner
    must: {at: name, exists: true}
    ok: Player has an owner.
    broken: Player has no owner.
`
	for blank, want := range map[string]string{", blank: true": "Player has no owner.", "": "Croft didn't get an answer from Player."} {
		s.extraCalls = "  owner: {get: /owner, effect: none" + blank + "}\n"
		r := s.check(t)
		if got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/owned" })].Say; got != want {
			t.Errorf("with %q, Croft says %q, want %q", blank, got, want)
		}
	}
}

// Some apps call a request without a key a bad one, and not one that is refused.
func TestNoKeyIsABadRequest(t *testing.T) {
	s := healthy()
	s.key, s.keyless = "", http.StatusBadRequest
	r := s.check(t)
	got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/folders" })]
	if got.Status != pack.Unknown || got.Say != "Croft needs a key for Player." {
		t.Errorf("without a key, got %s %q", got.Status, got.Say)
	}
	s.key, s.want = "wrong", "right"
	r = s.check(t)
	got = r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/folders" })]
	if got.Say == "Croft needs a key for Player." {
		t.Errorf("with a key, a bad request says nothing about it, but Croft says %q", got.Say)
	}
}

// Some settings name each thing instead of listing them. Croft looks at every
// object there, and a plain value beside them is none.
func TestChecksEveryObject(t *testing.T) {
	s := healthy()
	s.extraCalls = "  settings: {get: /settings, effect: none}\n"
	s.checks = `  - id: rooms
    after: [answers]
    call: settings
    each: house.rooms.*
    must: {at: open, is: true}
    empty: {status: ok, say: Player has no rooms.}
    ok: Player can open its rooms.
    broken: "Player can't open the {name}."
`
	for settings, want := range map[string]string{
		`{"house":{"rooms":{"count":2,"b":{"name":"cellar","open":true},"a":{"name":"attic","open":true}}}}`:  "Player can open its rooms.",
		`{"house":{"rooms":{"count":2,"b":{"name":"cellar","open":false},"a":{"name":"attic","open":true}}}}`: "Player can't open the cellar.",
		`{"house":{"rooms":{"count":0}}}`:         "Player has no rooms.",
		`{"house":{}}`:                            "Croft doesn't understand an answer from Player.",
		`{"house":{"rooms":[{"name":"cellar"}]}}`: "Croft doesn't understand an answer from Player.",
	} {
		s.answers["/settings"] = settings
		r := s.check(t)
		if got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/rooms" })].Say; got != want {
			t.Errorf("with %s, Croft says %q, want %q", settings, got, want)
		}
	}
}

// Calls that Croft itself cut short look like faults, so there is no report.
// An app can say how its own folders are. A folder inside a dead mount is a
// symptom, so it points at the mount.
func TestAppReportsItsFolders(t *testing.T) {
	const check = `  - id: roots
    after: [answers]
    call: roots
    each: .
    paths: path
    must: {at: open, is: true}
    empty: {status: broken, say: Player has no root folder.}
    ok: Player can open its root folders.
    broken: "Player can't open {path}."
`
	s := healthy()
	s.answers["/roots"] = `[{"path":"/library","open":true},{"path":"/data/remote/films","open":false}]`
	s.checks = check
	s.extraCalls = "  roots: {get: /roots, effect: none}\n"
	got := statuses(s.check(t))
	if got["films/roots"] != "ok" || got["films/roots@source"] != "broken" {
		t.Errorf("a folder missing from a live mount: %q and %q", got["films/roots"], got["films/roots@source"])
	}
	s.folders["/srv/mnt/remote"] = mounts.Dead
	if got := statuses(s.check(t)); got["films/roots"] != "ok" || got["films/roots@source"] != "blocked source/mount" {
		t.Errorf("a folder in a dead mount: %q and %q", got["films/roots"], got["films/roots@source"])
	}
	s.answers["/roots"] = `[{"path":"/library","open":false}]`
	if got := statuses(s.check(t)); got["films/roots"] != "broken" || got["films/roots@source"] != "" {
		t.Errorf("a missing folder on disk: %q and %q", got["films/roots"], got["films/roots@source"])
	}
}

func TestCheckStoppedHalfway(t *testing.T) {
	s := healthy()
	ctx, stop := context.WithCancel(t.Context())
	s.stop = stop
	if r, err := s.checkWith(t, ctx); err == nil {
		t.Errorf("got a report: %+v", r.Problems())
	}
}

// A mount outlives the program behind it. The app can't mount over what is left,
// so starting it again fails until someone clears the dead mount.
func TestAdviceForADeadMount(t *testing.T) {
	stopped := map[string]any{"ExitCode": 137}
	tests := []struct {
		name  string
		state map[string]any
		table []mounts.Entry
		// folder is what Croft finds at each mount.
		folder mounts.State
		say    string
		// want is what to type, and does is what Croft would do.
		want string
		does []string
	}{
		{"it left a dead mount", stopped, nil, mounts.Dead, "Clear the dead mount, then start Provider again.", "sudo umount -l /srv/mnt/remote && docker restart source", []string{"unmount /srv/mnt/remote", "restart "}},
		{"it can't start over a dead mount", map[string]any{"Running": true, "Restarting": true, "ExitCode": 1}, nil, mounts.Dead, "Clear the dead mount, then start Provider again.", "sudo umount -l /srv/mnt/remote && docker restart source", []string{"unmount /srv/mnt/remote", "restart "}},
		{"only the mount died", map[string]any{"Running": true}, nil, mounts.Dead, "Clear the dead mount, then start Provider again.", "sudo umount -l /srv/mnt/remote && docker restart source", []string{"unmount /srv/mnt/remote", "restart "}},
		{"it hangs", map[string]any{"Running": true}, nil, mounts.Stuck, "Clear the stuck mount, then start Provider again.", "sudo umount -l /srv/mnt/remote && docker restart source", []string{"unmount /srv/mnt/remote", "restart "}},
		{"it left nothing", stopped, []mounts.Entry{}, mounts.Missing, "Start it again.", "docker start source", []string{"start "}},
		{"something else is mounted there and works", stopped, nil, mounts.Live, "Start it again.", "docker start source", []string{"start "}},
		{"it left two, one inside the other", stopped, []mounts.Entry{{Path: "/srv/mnt/a", Type: "fuse"}, {Path: "/srv/mnt/a/b", Type: "fuse"}}, mounts.Dead,
			"Clear the dead mount, then start Provider again.", "sudo umount -l /srv/mnt/a/b && sudo umount -l /srv/mnt/a && docker restart source", []string{"unmount /srv/mnt/a", "restart "}},
		{"a shell would run part of the path", stopped, []mounts.Entry{{Path: "/srv/mnt/$(reboot)", Type: "fuse"}}, mounts.Dead,
			`Unmount "/srv/mnt/$(reboot)", which is dead, then start Provider again.`, "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := healthy()
			s.containers[1]["Args"] = []string{"mount", "films:", "/data/remote", "/data/a", "/data/a/b", "/data/$(reboot)"}
			s.containers[1]["State"] = tt.state
			if tt.table != nil {
				s.table = tt.table
				s.links = nil // They lead to the usual mount, which this table doesn't have.
			}
			for _, e := range s.table {
				s.folders[e.Path] = tt.folder
			}
			problems := s.check(t).Problems()
			if len(problems) != 1 || problems[0].Fix == nil {
				t.Fatalf("got %+v, want one problem with advice", problems)
			}
			if got := *problems[0].Fix; got.Say != tt.say || got.Command != tt.want {
				t.Errorf("got  %q %q\nwant %q %q", got.Say, got.Command, tt.say, tt.want)
			}
			var does []string
			for _, step := range problems[0].Fix.Steps {
				if step.Container != "source" || step.ID != "source" {
					t.Errorf("a step names the wrong container: %+v", step)
				}
				does = append(does, string(step.Do)+" "+step.Path)
			}
			if !slices.Equal(does, tt.does) {
				t.Errorf("Croft would do %q, want %q", does, tt.does)
			}
		})
	}
}

// Without a path in the command, the dead mount could be another program's.
func TestDeadMountWithoutAName(t *testing.T) {
	s := healthy()
	s.folders["/srv/mnt/remote"] = mounts.Dead
	problems := s.check(t).Problems()
	if len(problems) != 1 || problems[0].Fix == nil || problems[0].Fix.Command == "" || problems[0].Fix.Steps != nil {
		t.Errorf("want advice, and nothing that Croft would do itself: %+v", problems)
	}
}

func TestCheckFindsTheKeyItself(t *testing.T) {
	const denied = "Croft isn't allowed to read /srv/settings/settings.json."
	tests := []struct {
		name              string
		given, env, saved string
		state             appkey.State
		say               string
		why               string
	}{
		{name: "from the app's settings", saved: "right", state: appkey.Found, say: "Player sees its folders."},
		{name: "from the environment", env: "right", state: appkey.Missing, say: "Player sees its folders."},
		{name: "the user's key comes first", given: "right", env: "wrong", saved: "wrong", state: appkey.Found, say: "Player sees its folders."},
		{name: "settings Croft may not read", state: appkey.Denied, say: "Croft needs a key for Player.", why: denied},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := healthy()
			s.key, s.saved, s.savedState = tt.given, tt.saved, tt.state
			s.containers[0]["Config"].(map[string]any)["Env"] = []string{"PLAYER_KEY=" + tt.env}
			r := s.check(t)
			got := r.Results[slices.IndexFunc(r.Results, func(r engine.Result) bool { return r.ID == "films/folders" })]
			if got.Say != tt.say || tt.why != "" && !slices.Contains(got.Evidence, tt.why) {
				t.Errorf("got %q %q, want %q %q", got.Say, got.Evidence, tt.say, tt.why)
			}
		})
	}
}

func TestCheckNamesContainersItDoesNotKnow(t *testing.T) {
	s := healthy()
	// The same image doing another job isn't a mount.
	s.containers = []map[string]any{
		container("backup", "test/provider", []string{"sync"}, ""),
		container("other", "test/other", nil, ""),
	}
	report := s.check(t)
	if want := []string{"backup", "other"}; !reflect.DeepEqual(report.NotChecked, want) || len(report.Results) != 0 {
		t.Errorf("not checked: %q, results: %v; want %q and no results", report.NotChecked, report.Results, want)
	}
}

func TestCheckTellsTwoOfTheSameAppApart(t *testing.T) {
	s := healthy()
	s.containers = append(s.containers, container("source-2", "test/provider", []string{"mount"}, "rshared"))
	s.containers[2]["State"] = map[string]any{"Restarting": true, "Running": true}
	problems := s.check(t).Problems()
	if len(problems) != 1 || problems[0].Say != "The mount died because Provider (source-2) keeps restarting." {
		t.Errorf("got %+v", problems)
	}
}
