package setup_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/setup"
)

func TestNewer(t *testing.T) {
	known := linked(t)
	old := built(t, known, wanted("keeper, loader", ""))
	set := func(id, version, digit string) {
		for i := range known {
			if known[i].ID == id {
				run := *known[i].Run
				run.Version, run.Digest = version, "sha256:"+strings.Repeat(digit, 64)
				known[i].Run = &run
			}
		}
	}

	if _, err := old.Newer("croft-keeper", known); !errors.Is(err, engine.UpToDate) {
		t.Errorf("nothing is newer: %v", err)
	}
	set("keeper", "1.10-ls3", "1")
	next, err := old.Newer("croft-keeper", known)
	if err != nil {
		t.Fatal(err)
	}
	if want := "example.org/keeper:1.10-ls3@sha256:" + strings.Repeat("1", 64); next.Image != want {
		t.Errorf("got %s, want %s", next.Image, want)
	}
	before, after := strings.Split(next.File.Old, "\n"), strings.Split(next.File.Text, "\n")
	changed := 0
	for i := range before {
		if before[i] != after[i] {
			changed++
		}
	}
	if changed != 2 || len(before) != len(after) { // The image and the checksum.
		t.Errorf("%d lines changed:\n%s", changed, next.File.Text)
	}

	// Croft can go on from the file that it would write.
	stack, err := setup.Written([]byte(next.File.Text), known)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stack.Newer("croft-keeper", known); !errors.Is(err, engine.UpToDate) {
		t.Errorf("after the update: %v", err)
	}
	set("keeper", "1.9-ls9", "2")
	var no engine.Refusal
	if _, err := stack.Newer("croft-keeper", known); !errors.As(err, &no) || !strings.Contains(err.Error(), "newer than this Croft knows") {
		t.Errorf("an older Croft: %v", err)
	}
	if _, err := stack.Newer("croft-player", known); !errors.As(err, &no) {
		t.Errorf("an app that isn't in the stack: %v", err)
	}
}
