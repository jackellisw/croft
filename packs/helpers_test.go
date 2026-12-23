package packs_test

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// A helped app is one that another app looks after or asks.
type helped struct {
	id, image, key string
	serve          http.HandlerFunc
}

// theHelped are apps that work, and that a helper can have in its settings.
func theHelped() []helped {
	return []helped{
		{"radarr", radarrImage, "r", answers("r", arr("Radarr", nil))},
		{"sonarr", "lscr.io/linuxserver/sonarr:latest", "s", answers("s", arr("Sonarr", nil))},
		{"whisparr", whisparrImage, "w", answers("w", whisparr(nil))},
	}
}

// helping looks at a helper next to the apps it uses. serve gets the port of each.
// The third part of the addresses is n, so that tests can run at the same time.
func helping(t *testing.T, n int, id, image, key string, others []helped, serve func(map[string]int) http.HandlerFunc, change func(boxes map[string]m)) map[string]engine.Result {
	t.Helper()
	w := world{ports: map[string]int{}, files: map[string]string{id: key}}
	boxes := map[string]m{}
	for i, o := range others {
		ip := fmt.Sprintf("127.41.%d.%d", n, i+2)
		w.ports[o.id] = fake(t, ip, 0, false, o.serve)
		w.files[o.id] = o.key
		boxes[o.id] = box(o.id, o.image, "media", ip)
	}
	ip := fmt.Sprintf("127.41.%d.1", n)
	w.ports[id] = fake(t, ip, 0, false, serve(w.ports))
	boxes[id] = box(id, image, "media", ip)
	if change != nil {
		change(boxes)
	}
	for _, name := range append([]string{id}, func() (names []string) {
		for _, o := range others {
			names = append(names, o.id)
		}
		return names
	}()...) {
		w.boxes = append(w.boxes, boxes[name])
	}
	return w.look(t)
}

// stops makes an app look as if somebody stopped it.
func stops(id string) func(map[string]m) {
	return func(boxes map[string]m) { boxes[id]["State"] = m{"Running": false} }
}

// said finds one result of a pack that check ran.
func said(t *testing.T, results []engine.Result, id string) engine.Result {
	t.Helper()
	i := slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/"+id })
	if i < 0 {
		t.Fatalf("there is no result for %s", id)
	}
	return results[i]
}

// nothingGreen fails for a result of an app that claims a connection works.
func nothingGreen(t *testing.T, found map[string]engine.Result, app string) {
	t.Helper()
	for id, r := range found {
		if strings.HasPrefix(id, app+"/reaches-") && r.Status == pack.OK {
			t.Errorf("%s is ok, but Croft couldn't look: %s", id, r.Say)
		}
	}
}

// noSecrets fails if a report holds one of the keys.
func noSecrets(t *testing.T, found map[string]engine.Result, keys ...string) {
	t.Helper()
	for id, r := range found {
		text := fmt.Sprintf("%+v", r)
		for _, key := range keys {
			if strings.Contains(text, key) {
				t.Errorf("%s shows a key", id)
			}
		}
	}
}

// guarded answers like an app with a key. The open calls work without one, and must
// come without one too.
func guarded(t *testing.T, key string, open, keyed map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if body, ok := open[r.URL.Path]; ok && r.Method == http.MethodGet {
			if r.Header.Get("X-Api-Key") != "" {
				t.Errorf("Croft sent a key to %s, which needs none", r.URL.Path)
			}
			_, _ = w.Write([]byte(body))
			return
		}
		if _, ok := keyed[r.URL.Path]; !ok || r.Method != http.MethodGet || r.URL.RawQuery != "" {
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Api-Key") != key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(keyed[r.URL.Path]))
	}
}

// Some of these apps can delete films and downloads. A new one has no folder with
// films and no page that other machines can open. What it can delete is in what is
// left to do. TestHelpersAreConnected shows what Croft tells them.
func TestNewStackWithHelpers(t *testing.T) {
	s, _ := readerStack(t, "jellyfin, radarr, sonarr, prowlarr, sabnzbd, whisparr, cleanuparr, maintainerr, profilarr, neutarr")
	work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Services map[string]struct {
			Ports, Volumes []string
			Environment    map[string]string
		}
	}
	if err := yaml.Unmarshal([]byte(composeOf(t, work)), &file); err != nil {
		t.Fatal(err)
	}
	for app, warning := range map[string]string{
		"cleanuparr":  "What you switch on there can remove downloads together with their files.",
		"maintainerr": "A rule can delete films and shows for good. Maintainerr has no login, so everyone who can open its page can make one.",
		"profilarr":   "After that it replaces the quality settings that you choose.",
		"neutarr":     "It searches for nothing yet.",
	} {
		service, ok := file.Services[app]
		if !ok {
			t.Fatalf("%s isn't in the stack", app)
		}
		if len(service.Volumes) != 1 || !strings.HasPrefix(service.Volumes[0], "/srv/media/settings/"+app+"/config:") {
			t.Errorf("%s gets the folders %q", app, service.Volumes)
		}
		if len(service.Ports) != 1 || !strings.HasPrefix(service.Ports[0], "127.0.0.1:") {
			t.Errorf("%s has the ports %q", app, service.Ports)
		}
		for name := range service.Environment {
			if !slices.Contains([]string{"PUID", "PGID", "TZ", "TELEMETRY"}, name) {
				t.Errorf("Croft sets %s in %s", name, app)
			}
		}
		if !slices.ContainsFunc(work.Finish, func(line string) bool { return strings.HasSuffix(line, warning) }) {
			t.Errorf("nothing says about %s that %q", app, warning)
		}
		for _, step := range work.Steps {
			if step.Do == engine.Add && step.Container == "croft-"+app && (step.Entry.KeyOf == "" || !step.Entry.Extra) {
				t.Errorf("Croft would do more in %s than connect it: %s", app, step.Say())
			}
		}
	}
}

// A fault is one odd or bad answer, and what Croft makes of it.
type fault struct {
	name  string
	over  map[string]string
	id    string
	want  pack.Status
	say   string
	notes []string
}

// faults checks that each fault lands in one check, with its cause.
func faults(t *testing.T, id string, good func(map[string]string) map[string]string, all []fault) {
	t.Helper()
	for _, tt := range all {
		t.Run(tt.name, func(t *testing.T) {
			got := said(t, check(t, id, good(tt.over)), tt.id)
			expect(t, got, tt.want, tt.say)
			if !slices.Equal(got.Notes, tt.notes) {
				t.Errorf("its notes are %q, want %q", got.Notes, tt.notes)
			}
		})
	}
}

// reached lists the links of an app that Croft says something about, with how each
// one is.
func reached(found map[string]engine.Result, app string) string {
	var all []string
	for id, r := range found {
		if rest, ok := strings.CutPrefix(id, app+"/reaches-"); ok {
			all = append(all, fmt.Sprintf("%s %s", rest, cmp.Or(string(r.Status), "?")))
		}
	}
	slices.Sort(all)
	return strings.Join(all, ", ")
}
