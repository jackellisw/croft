package packs_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

const (
	streamer1 = "ghcr.io/infinidysk/infinidysk"
	streamer2 = "ghcr.io/infinidysk/infinidysk-next"
)

func TestInfiniDyskProviders(t *testing.T) {
	const (
		first    = "InfiniDysk reports no problem with at least one usenet provider."
		failed   = "Every usenet provider that InfiniDysk uses has failed, and none has worked since."
		second   = "InfiniDysk can connect to at least one usenet provider."
		refused  = "Every usenet provider that InfiniDysk has tried failed the last time."
		notTried = "InfiniDysk hasn't connected to a usenet provider yet, so nothing shows that one works."
	)
	one := func(kind, state string) string {
		return `{"provider":"news.example","providerType":"` + kind + `","circuitState":"` + state + `"}`
	}
	two := func(state string) string { return `{"id":"a","state":"` + state + `","error":null}` }
	tests := []struct {
		name, pack, rows string
		status           pack.Status
		say              string
	}{
		{"works", "infinidysk-v1", one("Pooled", "closed"), pack.OK, first},
		{"paused", "infinidysk-v1", one("Pooled", "open"), pack.Broken, failed},
		// The pause ends by itself, but the provider still hasn't worked.
		{"paused before", "infinidysk-v1", one("Pooled", "halfOpen"), pack.Broken, failed},
		{"one of two works", "infinidysk-v1", one("Pooled", "open") + "," + one("BackupOnly", "closed"), pack.OK, first},
		// One that is switched off never fails, so it says nothing about the other.
		{"the other is switched off", "infinidysk-v1", one("Pooled", "open") + "," + one("Disabled", "closed"), pack.Broken, failed},
		{"all are switched off", "infinidysk-v1", one("Disabled", "closed"), pack.Broken, "InfiniDysk has no usenet provider that is switched on."},
		{"none", "infinidysk-v1", "", pack.Broken, "InfiniDysk has no usenet provider that is switched on."},

		{"works", "infinidysk-v2", two("connected"), pack.OK, second},
		{"paused", "infinidysk-v2", two("paused"), pack.Broken, refused},
		{"can't connect", "infinidysk-v2", two("failing"), pack.Broken, refused},
		{"refused the login", "infinidysk-v2", two("login_rejected"), pack.Broken, refused},
		{"one of two works", "infinidysk-v2", two("failing") + "," + two("connected"), pack.OK, second},
		{"the other wasn't tried", "infinidysk-v2", two("failing") + "," + two("waiting"), pack.Broken, refused},
		{"not tried", "infinidysk-v2", two("waiting"), pack.Unknown, notTried},
		{"none", "infinidysk-v2", "", pack.Unknown, notTried},
	}
	for _, tt := range tests {
		t.Run(tt.pack+"/"+tt.name, func(t *testing.T) {
			results := check(t, tt.pack, map[string]string{
				"/api":                     `{"status":true,"error":null,"version":"4.5.1"}`,
				"/api/get-overview-stats":  `{"providers":[` + tt.rows + `]}`,
				"/api/v1/providers/status": `[` + tt.rows + `]`,
			})
			i := slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/providers" })
			if i < 0 {
				t.Fatalf("no result for the providers in %+v", results)
			}
			expect(t, results[i], tt.status, tt.say)
		})
	}
}

// Version 2 is another program with another database. Nothing about an app of
// one version may come from the other's pack.
func TestInfiniDyskVersionsAreApart(t *testing.T) {
	w := world{boxes: []m{
		box("one", streamer1+":latest", "media", "192.0.2.21"),
		box("two", streamer2+":v2.3.0@sha256:0", "media", "192.0.2.22"),
		box("old", "infinidysk/infinidysk:v1", "media", "192.0.2.23"),
	}}
	for _, b := range w.boxes {
		b["State"] = m{"Running": false}
	}
	got := w.look(t)
	expect(t, got["one/running"], pack.Broken, "InfiniDysk 1.x (one) stopped.")
	expect(t, got["old/running"], pack.Broken, "InfiniDysk 1.x (old) stopped.")
	expect(t, got["two/running"], pack.Broken, "InfiniDysk 2.x stopped.")
}

// An update must never replace version 1 with version 2. The two have different
// image names, and an update keeps the name that is in the Compose file.
func TestInfiniDyskUpdateStaysOnItsVersion(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	c := box("films", streamer1+":latest", "media", "192.0.2.21")
	c["Image"] = "sha256:old"
	c["Mounts"] = []m{{"Type": "bind", "Source": "/srv/films", "Destination": "/config", "Propagation": "rprivate"}}
	c["Config"].(m)["Labels"] = m{
		"com.docker.compose.project": "media", "com.docker.compose.service": "films", "com.docker.compose.config-hash": "same",
		"com.docker.compose.project.working_dir": "/srv", "com.docker.compose.project.config_files": "/srv/compose.yaml",
	}
	answers := map[string]any{
		"/networks":                                    []m{},
		"/containers/json":                             []m{c},
		"/containers/id-films/json":                    c,
		"/images/" + streamer1 + ":latest/json":        m{"Id": "sha256:old"},
		"/images/" + streamer1 + "@sha256:second/json": m{"Id": "sha256:new"},
		"/images/sha256:old/json":                      m{"RepoDigests": []string{streamer1 + "@sha256:first"}},
		"/distribution/" + streamer1 + ":latest/json":  m{"Descriptor": m{"digest": "sha256:second"}},
	}
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := answers[r.URL.Path]
		if !ok {
			t.Errorf("Croft asked Docker for %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(answer)
	}))
	_ = daemon.Listener.Close()
	daemon.Listener = l
	daemon.Start()
	t.Cleanup(daemon.Close)

	u, err := engine.PlanUpdate(t.Context(), engine.Config{
		Packs: all, Docker: docker.New(socket),
		HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
	}, func(context.Context, docker.Compose) (string, error) { return "same", nil }, nil, "films", "/state/copies/films/2", nil)
	if err != nil {
		t.Fatal(err)
	}
	pulled := false
	for _, step := range u.Steps {
		command := step.Command()
		pulled = pulled || strings.Contains(command, "pull --quiet "+streamer1+"@sha256:second")
		if strings.Contains(command, streamer2) {
			t.Errorf("an update of version 1 would run %q", command)
		}
	}
	if !pulled {
		t.Error("the update doesn't download the new version 1")
	}
}
