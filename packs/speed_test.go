package packs_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A tunedStack has apps that keep their settings, and take changes the way that
// the real ones do. The rules come from the sources that the packs link.
type tunedStack struct {
	mu sync.Mutex
	// settings, locked and rev are the streamer's.
	settings m
	locked   []string
	rev      int
	// clash makes the first change meet somebody else's.
	clash bool
	// libraries, servers and prefs are those of the other apps.
	libraries []m
	servers   []m
	prefs     map[string]string
	calls     []string
	world     world
}

func newTunedStack(t *testing.T) *tunedStack {
	t.Helper()
	own := m{}
	for _, name := range []string{"read_ahead_mb", "memory_cache_enabled", "memory_cache_mb", "read_ahead_memory_mb", "fuse_max_readahead_kb", "fuse_max_background", "disk_cache_enabled"} {
		own[name] = nil
	}
	own["preset"] = "balanced"
	s := &tunedStack{
		settings: m{"mount": m{"dir": "/mnt/x"}, "performance": own, "providers": []any{
			m{"id": "1f", "name": "First", "hostname": "News.example.test", "enabled": true, "max_connections": 10, "password": "********"},
			m{"id": "2e", "name": "Off", "hostname": "news.example.test", "enabled": false, "max_connections": 10, "password": "********"},
		}},
		libraries: []m{
			{"Name": "Films", "ItemId": "a1", "LibraryOptions": m{"EnableChapterImageExtraction": true, "EnableTrickplayImageExtraction": false, "PathInfos": []any{"/films"}}},
			{"Name": "Shows", "ItemId": "b2", "LibraryOptions": m{"EnableChapterImageExtraction": false, "EnableTrickplayImageExtraction": false}},
		},
		servers: []m{{"name": "croft-news.example.test", "displayname": "Main", "host": "news.example.test", "connections": 8, "enable": 1, "quota": "500G", "usage_at_start": 7}},
		prefs:   map[string]string{"GenerateBIFBehavior": "asap", "GenerateChapterThumbBehavior": "never"},
	}
	json := func(next func(w http.ResponseWriter, r *http.Request) any) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if r.Method != http.MethodGet {
				s.calls = append(s.calls, r.Method+" "+r.URL.Path)
			}
			if answer := next(w, r); answer != nil {
				_ = json.NewEncoder(w).Encode(answer)
			}
		}
	}
	streamed := box("streamer", streamer2+":v2.3.0", "media", "127.7.9.1", "INFINIDYSK__AUTH__API_KEY=k")
	mount := box("mount", "rclone/rclone:1.76", "media", "127.7.9.9")
	mount["Args"] = []string{"mount", "remote:", "/data", "--vfs-cache-mode=full", "--vfs-read-ahead=128M", "--vfs-cache-max-size", "20G"}
	s.world = world{
		ports: map[string]int{
			"infinidysk-v2": fake(t, "127.7.9.1", 0, false, json(s.streamer)), "jellyfin": fake(t, "127.7.9.2", 0, false, json(s.library)),
			"sabnzbd": fake(t, "127.7.9.3", 0, false, json(s.downloader)), "plex": fake(t, "127.7.9.4", 0, false, json(s.preferences)),
		},
		files: map[string]string{"sab": "sabkey"}, keys: map[string]string{"films": "k", "plex": "k"},
		boxes: []m{
			streamed, box("films", "ghcr.io/linuxserver/jellyfin", "media", "127.7.9.2"), box("sab", sabImage, "media", "127.7.9.3"),
			box("plex", plexImage, "media", "127.7.9.4"), mount,
		},
	}
	return s
}

func merge(into, changes m) {
	for name, value := range changes {
		old, both := into[name].(m)
		if next, ok := value.(m); ok && both {
			merge(old, next)
		} else {
			into[name] = value
		}
	}
}

func (s *tunedStack) streamer(w http.ResponseWriter, r *http.Request) any {
	if r.URL.Path != "/api/v1/settings" || r.Header.Get("X-Api-Key") != "k" {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	if r.Method == http.MethodPatch {
		var patch struct {
			Revision string
			Changes  m
		}
		if s.clash {
			s.rev, s.clash = s.rev+1, false
		}
		if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || patch.Revision != fmt.Sprint(s.rev) {
			w.WriteHeader(http.StatusConflict)
			return m{"error": "the settings changed"}
		}
		merge(s.settings, patch.Changes)
		s.rev++
	}
	return m{"settings": s.settings, "locked": s.locked, "revision": fmt.Sprint(s.rev), "restart_required": false}
}

func (s *tunedStack) library(w http.ResponseWriter, r *http.Request) any {
	switch r.Method + " " + r.URL.Path {
	case "GET /Library/VirtualFolders":
		return s.libraries
	case "POST /Library/VirtualFolders/LibraryOptions":
		var body struct {
			ID             string `json:"Id"`
			LibraryOptions m
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, l := range s.libraries {
			if l["ItemId"] == body.ID {
				l["LibraryOptions"] = body.LibraryOptions
			}
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return nil
}

func (s *tunedStack) downloader(w http.ResponseWriter, r *http.Request) any {
	query := r.URL.Query()
	if query.Get("apikey") != "sabkey" {
		w.WriteHeader(http.StatusForbidden)
		return nil
	}
	if query.Get("mode") == "set_config" {
		_ = r.ParseForm()
		for _, one := range s.servers {
			if one["name"] == r.PostForm.Get("keyword") {
				if r.PostForm.Get("quota") != one["quota"] {
					one["usage_at_start"] = 0
				}
				one["connections"], _ = strconv.Atoi(r.PostForm.Get("connections"))
			}
		}
	}
	return m{"config": m{"servers": s.servers}}
}

func (s *tunedStack) preferences(w http.ResponseWriter, r *http.Request) any {
	if r.URL.Path != "/:/prefs" {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	var list []m
	for _, id := range slices.Sorted(maps.Keys(s.prefs)) {
		list = append(list, m{"id": id, "value": s.prefs[id]})
	}
	return m{"MediaContainer": m{"Setting": list}}
}

func (s *tunedStack) look(t *testing.T) engine.Speeds {
	t.Helper()
	found, err := engine.SpeedsOf(t.Context(), s.world.config(t))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func rowOf(t *testing.T, s engine.Speeds, pack, name string) engine.SpeedRow {
	t.Helper()
	i := slices.IndexFunc(s.Rows, func(r engine.SpeedRow) bool { return r.Pack == pack && r.Name == name })
	if i < 0 {
		t.Fatalf("no row %q for %s in %+v", name, pack, s.Rows)
	}
	return s.Rows[i]
}

const longJobs = "Jobs that read whole films"

func TestSpeedSettings(t *testing.T) {
	s := newTunedStack(t)
	found := s.look(t)
	if len(found.Paces) != 0 || !found.Changes || len(found.Unseen) != 0 {
		t.Errorf("a library makes pictures, so this is nobody's pace: %+v", found)
	}
	for _, want := range []struct{ pack, name, now, light, why string }{
		{"infinidysk-v2", "Preset", "Balanced", "Low resources", ""},
		{"jellyfin", longJobs, "On, Off", "Off", ""},
		{"plex", longJobs, "Off, Always", "Off", "Set it in Plex's settings, under Library"},
		{"rclone", "Read ahead", "128 MB", "32 MB", "Set it in your Compose file"},
		{"rclone", "Kept on disk", "20 GB", "5 GB", "Set it in your Compose file"},
		{"rclone", "Room left on disk", "Not set", "5 GB", "Set it in your Compose file"},
	} {
		got := rowOf(t, found, want.pack, want.name)
		if got.Now != want.now || got.Wants[pack.Light] != want.light || got.Why != want.why {
			t.Errorf("%s, %s: got %+v, want %+v", want.pack, want.name, got, want)
		}
	}
	if len(found.Rows) != 6 {
		t.Errorf("there are %d rows, want 6: %+v", len(found.Rows), found.Rows)
	}

	// A value of a person's own shows up, and belongs to no pace.
	s.settings["performance"].(m)["read_ahead_mb"] = 33
	s.libraries[0]["LibraryOptions"].(m)["EnableChapterImageExtraction"] = false
	found = s.look(t)
	if row := rowOf(t, found, "infinidysk-v2", "Read ahead in MB"); row.Now != "33" || row.Wants[pack.Fastest] != "the preset's own" || len(found.Paces) != 0 {
		t.Errorf("got %+v and the paces %v", row, found.Paces)
	}
	s.settings["performance"].(m)["read_ahead_mb"] = nil
	if found = s.look(t); !reflect.DeepEqual(found.Paces, []pack.Pace{pack.Balanced}) {
		t.Errorf("every setting is on Balanced, but Croft says %v", found.Paces)
	}
}

// Croft says why, and changes nothing, if a change isn't safe or it can't see.
func TestSpeedSettingsThatStay(t *testing.T) {
	tests := []struct {
		name   string
		change func(*tunedStack)
		why    string
		unseen bool
	}{
		{"locked by a variable", func(s *tunedStack) { s.locked = []string{"performance.preset"} }, "The container sets this itself", false},
		{"no key", func(s *tunedStack) { s.world.boxes[0]["Config"].(m)["Env"] = []string{} }, "Croft needs a key for InfiniDysk 2.x", true},
		{"stopped", func(s *tunedStack) { s.world.boxes[0]["State"] = m{"Running": false} }, "InfiniDysk 2.x isn't running", true},
		{"another answer", func(s *tunedStack) { s.settings = m{} }, "Croft can't see this now", true},
		{"a player that would lose the films", func(s *tunedStack) {
			s.world.boxes[0]["Mounts"] = []m{{"Source": "/srv/streams", "Destination": "/mnt/infinidysk", "Propagation": "rshared"}}
			s.world.boxes[1]["Mounts"] = []m{{"Source": "/srv/streams", "Destination": "/films", "Propagation": "rprivate"}}
		}, "Jellyfin would lose the streamed films, because it only sees a mount that was there first", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newTunedStack(t)
			tt.change(s)
			found := s.look(t)
			if row := rowOf(t, found, "infinidysk-v2", "Preset"); row.Why != tt.why || tt.unseen && row.Now != "" {
				t.Errorf("got %+v, want %q", row, tt.why)
			}
			if tt.unseen != (len(found.Unseen) > 0) || tt.unseen && len(found.Paces) > 0 {
				t.Errorf("got %+v", found)
			}
			steps, restart := found.To(pack.Light)
			if len(restart) > 0 || slices.ContainsFunc(steps, func(s engine.Step) bool { return s.Container == "streamer" }) {
				t.Errorf("Croft would do %+v", steps)
			}
		})
	}
}

// run approves a plan and carries it out against the pretend apps.
func (s *tunedStack) run(t *testing.T, dir string, make func(engine.Report, engine.Speeds) (change.Plan, error)) (change.Plan, change.Outcome, []string) {
	t.Helper()
	var ran []string
	again := func(ctx context.Context) (change.Plan, error) {
		cfg := s.world.config(t)
		report, err := engine.Check(ctx, cfg)
		if err != nil {
			return change.Plan{}, err
		}
		speeds, err := engine.SpeedsOf(ctx, cfg)
		if err != nil {
			return change.Plan{}, err
		}
		return make(report, speeds)
	}
	plan, err := again(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "password.json")
	approvaltest.Save(t, file, "a good one")
	yes, err := approval.Give(file, "a good one", plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	out, err := change.Changer{
		Look: func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
		Docker: func(_ context.Context, args ...string) (string, error) {
			ran = append(ran, strings.Join(args, " "))
			return "", nil
		},
		Open: func(ctx context.Context, container string) (engine.Door, error) {
			return engine.Open(ctx, s.world.config(t), container)
		},
		Log: log, Tell: func(string) {}, Settle: time.Second, Pause: time.Millisecond, Down: time.Hour,
	}.Apply(t.Context(), plan.ID, again, yes)
	if err != nil {
		t.Fatal(err)
	}
	return plan, out, ran
}

func undo(t *testing.T, dir string) func(engine.Report, engine.Speeds) (change.Plan, error) {
	t.Helper()
	entries, _, err := history.Read(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return func(engine.Report, engine.Speeds) (change.Plan, error) { return change.TakeBack(entries, time.Now()) }
}

func (s *tunedStack) state() string {
	data, _ := json.Marshal([]any{s.settings, s.libraries, s.servers})
	return string(data)
}

func sayings(p change.Plan) string {
	var list []string
	for _, step := range p.Steps {
		list = append(list, step.Say())
	}
	return strings.Join(list, "\n")
}

func TestSwitchSpeedAndBack(t *testing.T) {
	s, dir := newTunedStack(t), t.TempDir()
	s.settings["performance"].(m)["fuse_max_background"] = 40
	s.clash = true
	before := s.state()
	plan, out, ran := s.run(t, dir, func(r engine.Report, now engine.Speeds) (change.Plan, error) {
		return change.Speed(r, now, pack.Fastest)
	})
	want := "In InfiniDysk 2.x, change the preset from Balanced to Max playback.\n" +
		"In InfiniDysk 2.x, change the number of requests of the mount from 40 to the preset's own.\n" +
		"Restart container streamer."
	if got := sayings(plan); !strings.HasSuffix(got, want) || !strings.Contains(got, "In Jellyfin, change the chapter pictures for Films from On to Off.\n") || len(plan.Steps) != 4 {
		t.Errorf("the plan says\n%s\nwant it to end in\n%s", got, want)
	}
	if plan.Title != "Switch to Fastest." || plan.Say != "What plays now stops for a moment." || !reflect.DeepEqual(plan.Affects, []string{"streamer"}) || len(plan.Back) != 4 {
		t.Errorf("got the plan %+v", plan)
	}
	if out.Result != history.Worked || out.Say != "What Croft can change is on Fastest." || !reflect.DeepEqual(ran, []string{"restart streamer"}) {
		t.Errorf("got %+v after %v", out, ran)
	}
	if found := s.look(t); !reflect.DeepEqual(found.Paces, []pack.Pace{pack.Fastest}) {
		t.Errorf("Croft says %v", found.Paces)
	}
	if !strings.Contains(s.state(), `"PathInfos":["/films"]`) || !strings.Contains(s.state(), `"mount":{"dir":"/mnt/x"}`) {
		t.Errorf("a change took something else away: %s", s.state())
	}

	plan, out, ran = s.run(t, dir, undo(t, dir))
	if plan.Title != "Take this back: Switch to Fastest." || out.Say != "Undone. The speed settings are as they were." || !reflect.DeepEqual(ran, []string{"restart streamer"}) {
		t.Errorf("got %+v and %+v after %v", plan, out, ran)
	}
	if after := s.state(); after != before {
		t.Errorf("undo left\n%s\nwant\n%s", after, before)
	}
}

// What a person chose after Croft's change is theirs, and undo leaves it.
func TestUndoSpeedLeavesNewerValues(t *testing.T) {
	s, dir := newTunedStack(t), t.TempDir()
	s.run(t, dir, func(r engine.Report, now engine.Speeds) (change.Plan, error) { return change.Speed(r, now, pack.Light) })
	s.settings["performance"].(m)["preset"] = "max_playback"
	_, out, _ := s.run(t, dir, undo(t, dir))
	if out.Result != history.Worked || !reflect.DeepEqual(out.Left, []string{"Croft left the preset of InfiniDysk 2.x as it is, because somebody has set it."}) {
		t.Errorf("got %+v", out)
	}
	if got := s.settings["performance"].(m)["preset"]; got != "max_playback" {
		t.Errorf("the preset is %v now", got)
	}
	if on := s.libraries[0]["LibraryOptions"].(m)["EnableChapterImageExtraction"]; on != true {
		t.Error("undo didn't bring back the chapter pictures")
	}
}

func TestShareConnections(t *testing.T) {
	s, dir := newTunedStack(t), t.TempDir()
	const host = "news.example.test"
	if got := s.look(t).Providers; len(got) != 2 || got[0].Host != host || got[0].Connections+got[1].Connections != 18 {
		t.Fatalf("got %+v, want the provider in both apps, without the entry that is off", got)
	}
	share := func(n int) func(engine.Report, engine.Speeds) (change.Plan, error) {
		return func(_ engine.Report, now engine.Speeds) (change.Plan, error) { return change.Connections(now, host, n) }
	}
	before := s.state()
	plan, out, ran := s.run(t, dir, share(15))
	// SABnzbd has its 8 already.
	if got := sayings(plan); got != "In InfiniDysk 2.x, change the connections for First from 10 to 7." || plan.Provider != host || plan.Allowed != 15 {
		t.Errorf("the plan for %d connections of %s says\n%s", plan.Allowed, plan.Provider, got)
	}
	if out.Result != history.Worked || len(ran) > 0 {
		t.Errorf("got %+v after %v", out, ran)
	}
	total := 0
	for _, p := range s.look(t).Providers {
		total += p.Connections
	}
	if total != 15 || !strings.Contains(s.state(), `"usage_at_start":7`) || !strings.Contains(s.state(), `"max_connections":10,"name":"Off"`) {
		t.Errorf("the apps use %d connections, and have %s", total, s.state())
	}
	if _, out, _ = s.run(t, dir, undo(t, dir)); out.Say != "Undone. The connections are as they were." || s.state() != before {
		t.Errorf("got %+v with %s", out, s.state())
	}

	for n, want := range map[int]string{1: "2 apps use this provider", 0: "between 1 and 500", 501: "between 1 and 500"} {
		_, err := change.Connections(s.look(t), host, n)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%d connections: got %v, want %q", n, err, want)
		}
	}
	if _, err := change.Connections(s.look(t), "other.example.test", 5); err == nil {
		t.Error("Croft made a plan for a provider that nobody has")
	}

	// This one takes usenet too, and shows nobody how much of it.
	s.world.boxes = append(s.world.boxes, box("zurg", "ghcr.io/debridmediamanager/zurg:latest", "media", "127.7.9.8"))
	if plan, err := change.Connections(s.look(t), host, 15); err != nil || !strings.HasPrefix(plan.Say, "Croft can't see how many connections Zurg uses.") {
		t.Errorf("beside an app that also takes usenet, the plan says %q, %v", plan.Say, err)
	}
}

// A new stack starts with the speed that its owner chose. The files say so, or
// Croft tells the app once it runs.
func TestNewStackHasItsSpeed(t *testing.T) {
	const three = `"--vfs-read-ahead", "%s", "--vfs-cache-max-size", "%s", "--vfs-cache-min-free-space", "%s"`
	const tune = "In InfiniDysk 2.x, change the preset from Balanced to "
	tests := []struct{ speed, readAhead, kept, free, says string }{
		{"", "128M", "50G", "20G", ""},
		{"fastest", "128M", "50G", "20G", tune + "Max playback."},
		{"balanced", "64M", "20G", "10G", ""},
		{"light", "32M", "5G", "5G", tune + "Low resources."},
	}
	for _, tt := range tests {
		t.Run(cmp.Or(tt.speed, "no speed"), func(t *testing.T) {
			steps := func(apps string, typed map[string]string) []engine.Step {
				if tt.speed != "" {
					apps += "]\nspeed: " + tt.speed + "\nopen: ["
				}
				s, err := zurgStack(t, apps)
				if err != nil {
					t.Fatal(err)
				}
				if err := s.Take(typed, nil); err != nil {
					t.Fatal(err)
				}
				work, err := s.Work(nil, setup.Now{
					Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true },
				})
				if err != nil {
					t.Fatal(err)
				}
				return work.Steps
			}
			steps1 := steps("radarr, prowlarr, zurg-free, sabnzbd, jellyfin", map[string]string{"real-debrid.token": "made-up"})
			if want := fmt.Sprintf(three, tt.readAhead, tt.kept, tt.free); !slices.ContainsFunc(steps1, func(s engine.Step) bool { return s.File != nil && strings.Contains(s.File.Text, want) }) {
				t.Errorf("no file has %s", want)
			}
			var says []string
			up := false
			for _, step := range steps("radarr, prowlarr, infinidysk-v2, jellyfin", nil) {
				up = up || step.Do == engine.ComposeAll
				if step.Do == engine.Tune || step.Do == engine.Restart {
					says = append(says, step.Say())
					if !up {
						t.Error("Croft would change an app before it runs")
					}
				}
			}
			want := []string{tt.says, "Restart container croft-infinidysk-v2."}
			if tt.says == "" {
				want = nil
			}
			if !reflect.DeepEqual(says, want) {
				t.Errorf("got %q, want %q", says, want)
			}
		})
	}
	if _, err := zurgStack(t, "jellyfin]\nspeed: warp\nopen: ["); err == nil || !strings.Contains(err.Error(), "speed must be one of [fastest balanced light]") {
		t.Errorf("got %v for a speed that Croft doesn't know", err)
	}
}

// Nobody loses a choice of their own when Croft goes on with a stack.
func TestSpeedOfARunningStack(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	stack := func(apps, speed string) setup.Stack {
		if speed != "" {
			apps += "]\nspeed: " + speed + "\nopen: ["
		}
		s, err := zurgStack(t, apps)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	old := stack("radarr, prowlarr, infinidysk-v2, jellyfin", "light")
	file, err := old.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if old, err = setup.Written(file, all); err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return true }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }}
	for _, name := range old.Containers() {
		now.Containers[name] = true
	}
	for speed, note := range map[string]bool{"light": false, "fastest": true} {
		next := stack("radarr, prowlarr, infinidysk-v2, jellyfin", speed)
		work, err := next.Work(&old, now)
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(work.Steps, func(s engine.Step) bool { return s.Do == engine.Tune || s.Do == engine.Restart }) {
			t.Errorf("Croft would change the speed of an app that runs already: %+v", work.Steps)
		}
		if strings.Contains(work.Say, "choose it on the Performance page") != note {
			t.Errorf("for %s, the plan says %q", speed, work.Say)
		}
	}

	// An app that joins later gets the speed of the stack, also from a page that
	// doesn't ask for one.
	next := stack("radarr, prowlarr, infinidysk-v2, jellyfin, zurg-free", "")
	if err := next.Take(map[string]string{"real-debrid.token": "made-up"}, nil); err != nil {
		t.Fatal(err)
	}
	work, err := next.Work(&old, now)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(work.Steps, func(s engine.Step) bool {
		return s.File != nil && strings.Contains(s.File.Text, `"--vfs-read-ahead", "32M"`)
	}) {
		t.Error("the new app doesn't have the speed of its stack")
	}
	if strings.Contains(work.Say, "The new speed") {
		t.Errorf("nobody chose a new speed, and the plan says %q", work.Say)
	}
}
