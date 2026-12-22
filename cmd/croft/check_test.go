package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

func TestDescribe(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	stopped := time.Date(2026, 12, 21, 21, 14, 0, 0, time.UTC)
	broken := overview.Step{
		Name: "Mount", Apps: []string{"Mounter"}, Status: pack.Broken, Word: "Stopped",
		Details: []overview.Detail{{
			Title: "Mounter stopped", Stopped: &stopped, Text: "There is nothing to play.",
			Evidence: []string{"Exit code 137."}, Fix: &engine.Fix{Say: "Start it again.", Command: "docker start mounter"},
		}},
	}
	works := overview.Step{Name: "Play", Apps: []string{"Player"}, Status: pack.OK, Details: []overview.Detail{{Title: "Player works"}}}
	got := describe(overview.Overview{
		Status: pack.Broken, Headline: []string{"Streamed films won't play.", "The mount is down."}, Note: "Downloaded films still play.",
		Sources: []overview.Source{
			{Name: "Usenet, streamed", Summary: "Broken at the mount", Steps: []overview.Step{broken}},
			{Name: "Debrid", Summary: "Broken at the mount", Steps: []overview.Step{broken, works}},
		},
		NotChecked: []string{"a", "b"},
	})
	want := `Streamed films won't play. The mount is down.
Downloaded films still play.

Usenet, streamed: broken at the mount
  Mount    Mounter (Stopped)

Debrid: broken at the mount
  Mount    Mounter (Stopped)
  Play     Player

Mounter stopped at 21:14 on 21 December
  There is nothing to play.
  Exit code 137.
  Start it again. docker start mounter

Croft doesn't know these containers, so it didn't check them: a, b.
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Finder can't say how its clients are while Loader is down. The person has to
// read that, because the torrents don't look broken.
func TestDescribeSaysWhatWaits(t *testing.T) {
	got := describe(overview.Build(engine.Report{
		Apps: []engine.App{
			{Container: "finder", Name: "Finder", Job: pack.FilmManager},
			{Container: "loader", Name: "Loader", Job: pack.DownloadClient, Source: pack.UsenetDownloaded},
			{Container: "sharer", Name: "Sharer", Job: pack.DownloadClient, Source: pack.Torrents},
		},
		Results: []engine.Result{
			{ID: "loader/running", Container: "loader", App: "Loader", Status: pack.Broken, Down: true, Say: "Loader stopped."},
			{ID: "finder/reaches@loader", Container: "finder", App: "Finder", Peer: "loader", Status: engine.Blocked, BlockedBy: "loader/running"},
			{ID: "finder/reaches@sharer", Container: "finder", App: "Finder", Peer: "sharer", Status: pack.OK, Say: "Finder can reach Sharer."},
			{ID: "finder/clients", Container: "finder", App: "Finder", Status: engine.Blocked, BlockedBy: "loader/running"},
		},
	}, time.Now()))
	for _, want := range []string{
		"\nTorrents: working, but not fully checked\n  Find     Finder (Waiting)\n",
		"\nFinder wasn't fully checked\n  Another problem has to be fixed first. Loader stopped.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("it doesn't say %q:\n%s", want, got)
		}
	}
}

// Two sources share an app that works and has a warning. The warning comes
// once, without a list of everything that works.
func TestDescribeSaysAWarningOnce(t *testing.T) {
	step := func(text string) overview.Step {
		return overview.Step{Name: "Find", Apps: []string{"Finder"}, Status: pack.OK, Details: []overview.Detail{{Title: "Finder works", Text: text, Notes: []string{"Finder says: Site A is down"}}}}
	}
	got := describe(overview.Overview{Headline: []string{"No problems found."}, Sources: []overview.Source{
		{Name: "Usenet", Summary: "Working, with 1 warning", Steps: []overview.Step{step("Finder answers. Finder can reach Loader.")}},
		{Name: "Torrents", Summary: "Working, with 1 warning", Steps: []overview.Step{step("Finder answers. Finder can reach Sharer.")}},
	}})
	if strings.Count(got, "Finder works\n  Finder says: Site A is down\n") != 1 || strings.Count(got, "Site A") != 1 || strings.Contains(got, "Finder answers") {
		t.Errorf("got:\n%s", got)
	}
}

func TestCheckRefusesBadKeysFile(t *testing.T) {
	tests := []struct {
		name, content string
		mode          os.FileMode
		want          string
	}{
		{"open to others", `{"films":"hunter2"}`, 0o644, "chmod 600"},
		{"not JSON", `hunter2`, 0o600, "must look like"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "keys.json")
			if err := os.WriteFile(file, []byte(tt.content), tt.mode); err != nil {
				t.Fatal(err)
			}
			var out, errOut bytes.Buffer
			code := run([]string{"check", "--keys", file}, &out, &errOut)
			if code != 2 || !strings.Contains(errOut.String(), tt.want) {
				t.Errorf("code %d, said %q; want 2 and %q", code, errOut.String(), tt.want)
			}
			if strings.Contains(errOut.String(), "hunter2") {
				t.Error("the message shows a key")
			}
		})
	}
}

func TestCheckWithoutDocker(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "none.sock"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var out, errOut bytes.Buffer
	if code := run([]string{"check"}, &out, &errOut); code != 2 || out.Len() > 0 {
		t.Errorf("code %d, out %q; want 2 and nothing", code, out.String())
	}
}
