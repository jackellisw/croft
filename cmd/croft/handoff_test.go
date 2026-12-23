package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

func TestHandoffFromThePage(t *testing.T) {
	home(t)
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	player := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == pack.MediaServer && p.Run != nil && p.Run.Image != "" })]
	films := fmt.Sprintf(`{"ID":"films","Name":"/films","State":{"Running":false,"ExitCode":137,"FinishedAt":"2026-12-21T21:14:00Z"},"Config":{"Image":%q},"HostConfig":{"NetworkMode":"none"},"Mounts":[{"Type":"bind","Source":"/srv/media","Destination":"/media","RW":true}]}`, player.Run.Image)
	t.Setenv(stackEnv, everything)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, films))
	t.Chdir(t.TempDir())
	if err := os.WriteFile("keys.json", []byte(`{"films": "correct-horse-battery"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	here, err := filepath.Abs("keys.json")
	if err != nil {
		t.Fatal(err)
	}
	shown, err := newPages("keys.json", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	has := func(text string, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("the text doesn't have %q:\n%s", want, text)
			}
		}
	}

	got, err := shown.TellProblem(t.Context(), "films/running")
	if err != nil {
		t.Fatal(err)
	}
	has(got.Text, player.Name+" (container films)", "Since: 2026-12-21 21:14", "Image: "+player.Run.Image, "/srv/media on the server is /media in the app", "None.", "it wrote nothing", "croft mcp --keys '"+here+"'")
	if got.Note != "" {
		t.Errorf("the note is %q", got.Note)
	}
	var no api.Refusal
	if _, err := shown.TellProblem(t.Context(), "films/other"); !errors.As(err, &no) {
		t.Errorf("a problem that isn't there gives %v", err)
	}

	job := api.Job{Of: "films", Title: "Update Films", Say: "Croft lost Docker. The key is correct-horse-battery."}
	if got, err = shown.TellJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	has(got.Text, "Croft tried this: Update Films", player.Name+" (container films)", "The key is [hidden]")

	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "none.sock"))
	if _, err := shown.TellProblem(t.Context(), "films/running"); err == nil {
		t.Error("Croft tells about a problem without a check")
	}
	if got, err = shown.TellJob(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	has(got.Text, "Croft couldn't check the stack just now", "Not available", "The key is [hidden]")
	has(got.Note, "read it before you share it")
	if _, err := shown.TellJob(t.Context(), api.Job{Running: true}); !errors.As(err, &no) {
		t.Errorf("a job that runs gives %v", err)
	}
}
