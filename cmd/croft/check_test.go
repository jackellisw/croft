package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestDescribe(t *testing.T) {
	ok := engine.Result{ID: "films/running", Status: pack.OK, Say: "Player is running."}
	unknown := engine.Result{ID: "films/plays", Status: pack.Unknown, Say: "Croft needs a key."}
	tests := []struct {
		name   string
		report engine.Report
		want   string
	}{
		{"all good", engine.Report{Results: []engine.Result{ok}}, "Everything is working.\n\nChecks that passed: 1.\n"},
		{
			"a container Croft doesn't know", engine.Report{Results: []engine.Result{ok}, NotChecked: []string{"a"}},
			"Everything Croft checked is working.\n\nCroft doesn't know these containers: a.\n\nChecks that passed: 1.\n",
		},
		{"nothing known", engine.Report{NotChecked: []string{"a", "b"}}, "Croft found no apps that it knows.\n\nCroft doesn't know these containers: a, b.\n"},
		{
			"one unknown", engine.Report{Results: []engine.Result{ok, unknown}},
			"Croft found no problems, but it couldn't check everything.\n\nNot checked:\n  Croft needs a key.\n\nChecks that passed: 1.\n",
		},
		{
			"one cause", engine.Report{Results: []engine.Result{
				{ID: "source/running", Status: pack.Broken, Say: "The mount died because Provider stopped.", Evidence: []string{"Exit code 137."}},
				{ID: "films/plays", Status: engine.Blocked, BlockedBy: "source/running"},
			}},
			"Croft found 1 problem.\n\nThe mount died because Provider stopped.\n  Exit code 137.\n  Croft can't check these until it's fixed: films/plays.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describe(tt.report); got != tt.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tt.want)
			}
		})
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
