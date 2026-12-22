package change_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

func TestWriteWhatSomebodyTyped(t *testing.T) {
	const typed = "PrivateKey = a-secret\n"
	for name, tt := range map[string]struct {
		there, typed string
		over         bool
		want         string
		works        bool
	}{
		"a new file":                       {"", typed, false, typed, true},
		"the same file":                    {typed, typed, false, typed, true},
		"in place of another":              {"old", typed, true, typed, true},
		"another one that nobody expected": {"old", typed, false, "old", false},
		"nothing typed":                    {"", "", false, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "wg0.conf")
			if tt.there != "" {
				if err := os.WriteFile(file, []byte(tt.there), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := &stack{looks: []engine.Report{report()}, typed: map[string]string{"tunnel": tt.typed}}
			s.again = func(context.Context) (change.Plan, error) {
				return change.Build(change.Plan{Title: "Write it.", Done: "Done.", Steps: []engine.Step{
					{Do: engine.WriteFile, Container: "tunnel", File: &engine.File{Path: file, Typed: "WireGuard file", Over: tt.over, UID: os.Getuid(), GID: os.Getgid(), Settings: true}},
				}}), nil
			}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if (out.Result == history.Worked) != tt.works {
				t.Errorf("got %+v", out)
			}
			got, err := os.ReadFile(file) //nolint:gosec // The test made it.
			if string(got) != tt.want || err != nil && tt.want != "" {
				t.Errorf("the file holds %q, %v", got, err)
			}
			if info, err := os.Stat(file); err == nil && info.Mode().Perm() != 0o600 {
				t.Errorf("others can read it: %v", info.Mode())
			}
			if strings.Contains(string(entry.Plan)+out.Say, "a-secret") {
				t.Errorf("the history holds the key: %s", entry.Plan)
			}
		})
	}
}

// An app's first settings can hold a key that somebody typed.
func TestWriteSettingsWithAKey(t *testing.T) {
	for name, tt := range map[string]struct {
		there, typed, want string
		works              bool
	}{
		"a new app":            {"", "a-secret", "token: \"a-secret\"\n", true},
		"it ran before":        {"mine\n", "a-secret", "mine\n", true},
		"nothing is typed now": {"", "", "", false},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.yml")
			if tt.there != "" {
				if err := os.WriteFile(file, []byte(tt.there), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			s := &stack{looks: []engine.Report{report()}, typed: map[string]string{"service.token": tt.typed}}
			s.again = func(context.Context) (change.Plan, error) {
				return change.Build(change.Plan{Title: "Write it.", Done: "Done.", Steps: []engine.Step{
					{Do: engine.WriteFile, Container: "films", File: &engine.File{Path: file, Text: "token: \"" + engine.Typed("service.token") + "\"\n", UID: os.Getuid(), GID: os.Getgid(), Settings: true}},
				}}), nil
			}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if (out.Result == history.Worked) != tt.works {
				t.Errorf("got %+v", out)
			}
			got, err := os.ReadFile(file) //nolint:gosec // The test made it.
			if string(got) != tt.want || err != nil && tt.want != "" {
				t.Errorf("the file holds %q, %v", got, err)
			}
			if info, err := os.Stat(file); err == nil && info.Mode().Perm() != 0o600 {
				t.Errorf("others can read it: %v", info.Mode())
			}
			if strings.Contains(string(entry.Plan)+out.Say, "a-secret") || !strings.Contains(string(entry.Plan), "{typed service.token}") {
				t.Errorf("the history holds the key: %s", entry.Plan)
			}
		})
	}
}
