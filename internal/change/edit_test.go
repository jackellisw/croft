package change_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

func TestEditFile(t *testing.T) {
	const wrong, line = "films/sees-mount@source", "    - /srv/mnt:/data"
	const file = "services:\n  films:\n    volumes:\n" + line + "\n"
	const usual = `{"services":{"films":{"environment":{"PASSWORD":"hunter2"},"volumes":[{"type":"bind","source":"/srv/mnt","target":"/data"},{"type":"bind","source":"/a","target":"/b"}]}}}`
	const slave = `"target":"/data","bind":{"propagation":"rslave"}`
	fixed := strings.Replace(file, line, line+":rslave", 1)
	good := strings.Replace(usual, `"target":"/data"`, slave, 1)
	sum := func(text string) string {
		s := sha256.Sum256([]byte(text))
		return hex.EncodeToString(s[:])
	}
	tests := []struct {
		name string
		// before is what the file holds when Croft gets there.
		before string
		// means is what Docker Compose makes of the changed file.
		means  string
		hash   string
		up     error
		after  engine.Report
		result history.Result
		say    string
		ends   string
	}{
		{name: "it works", before: file, means: good, hash: "c0", after: report(ok(wrong)), result: history.Worked, say: "Fixed.", ends: fixed},
		{name: "someone changed the file", before: file + "#\n", means: good, hash: "c0", after: report(broken(wrong)), result: history.Failed, say: "someone changed", ends: file + "#\n"},
		{name: "other changes are waiting", before: file, means: good, hash: "c1", after: report(broken(wrong)), result: history.Failed, say: "other changes for films that aren't running yet", ends: file},
		{name: "it would change something else", before: file, means: strings.Replace(good, "hunter2", "x", 1), hash: "c0", after: report(broken(wrong)), result: history.Failed, say: "would also change something else", ends: file},
		{name: "it makes no difference", before: file, means: usual, hash: "c0", after: report(broken(wrong)), result: history.Failed, say: "makes no difference", ends: file},
		{name: "Compose can't read it", before: file, means: "?", hash: "c0", after: report(broken(wrong)), result: history.Failed, say: "doesn't understand", ends: file},
		{name: "the container doesn't start", before: file, means: good, hash: "c0", up: errors.New("no such folder"), after: report(broken(wrong)), result: history.Undone, say: "no such folder", ends: file},
		{name: "it breaks the app", before: file, means: good, hash: "c0", after: report(ok(wrong), broken("films/answers")), result: history.Undone, say: "something that worked before still doesn't", ends: file},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "compose.yaml")
			if err := os.WriteFile(path, []byte(tt.before), 0o640); err != nil { //nolint:gosec // The test compares the mode.
				t.Fatal(err)
			}
			compose := &docker.Compose{Project: "media", Service: "films", Dir: "/srv", Files: []string{path}, Hash: "c0"}
			steps := []engine.Step{
				{Do: engine.EditFile, Container: "films", Compose: compose, Edit: &engine.Edit{
					File: path, Line: 4, Old: line, New: line + ":rslave", Before: sum(file), After: sum(fixed), Service: "films", Target: "/data",
				}},
				{Do: engine.ComposeUp, Container: "films", Compose: compose, Services: []string{"films"}},
			}
			s := &stack{looks: []engine.Report{report(ok("films/answers"), broken(wrong, steps...)), tt.after}}
			ups := 0
			s.run = func(_ context.Context, args ...string) (string, error) {
				text, err := os.ReadFile(path) //nolint:gosec // The test made it.
				switch {
				case err != nil:
					return "", err
				case slices.Contains(args, "--hash") && string(text) == fixed:
					return "films c-fixed\n", nil // The change is part of what the hash stands for.
				case slices.Contains(args, "--hash"):
					return "films " + tt.hash + "\n", nil
				case slices.Contains(args, "config") && string(text) == fixed:
					return tt.means, nil
				case slices.Contains(args, "config"):
					return usual, nil
				}
				if ups++; ups == 1 && tt.up != nil {
					return "", tt.up
				}
				return "", nil
			}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || !strings.Contains(out.Say, tt.say) {
				t.Errorf("got %s %q, want %s %q", out.Result, out.Say, tt.result, tt.say)
			}
			if got, _ := os.ReadFile(path); string(got) != tt.ends { //nolint:gosec // The test made it.
				t.Errorf("the file ends as\n%s\nwant\n%s", got, tt.ends)
			}
			if info, err := os.Stat(path); err != nil || info.Mode() != 0o640 {
				t.Errorf("the file's mode changed: %v %v", info, err)
			}
			if saved := string(entry.Plan) + out.Say; strings.Contains(saved, "hunter2") {
				t.Errorf("the history holds a password: %s", saved)
			}
			if tt.result == history.Worked {
				kept, _ := filepath.Glob(filepath.Join(s.files, "*-compose.yaml"))
				if len(kept) != 1 {
					t.Fatalf("Croft kept %q, want the original", kept)
				}
				if original, _ := os.ReadFile(kept[0]); string(original) != file {
					t.Errorf("Croft kept %q", original)
				}
			}
		})
	}
}
