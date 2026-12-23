package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/warm"
)

func TestWarmSettings(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	// Without a file, nobody has said yes.
	if got, err := loadWarm(); err != nil || got.On {
		t.Errorf("got %+v, %v", got, err)
	}
	if err := newWarmer("").StartOn("media"); err != nil {
		t.Fatal(err)
	}
	if got, err := loadWarm(); err != nil || got != (warm.Settings{Stack: "media", On: true}) {
		t.Errorf("got %+v, %v", got, err)
	}
	file := filepath.Join(dir, "croft", "warm.json")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the file is %v, %v", info, err)
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := loadWarm(); err == nil || got.On {
		t.Errorf("half a file gave %+v, %v", got, err)
	}
}

// What Croft read today counts after a restart too.
func TestWarmIsRemembered(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	w := newWarmer("")
	if got, err := w.Recall(t.Context()); err != nil || got.Used != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, used := range []int64{5, 7} {
		if err := w.Remember(t.Context(), warm.State{Stack: "media", Day: "2026-12-22", Used: used}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := newWarmer("").Recall(t.Context()); err != nil || got.Used != 7 || got.Stack != "media" {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := w.Status(t.Context()); err == nil {
		t.Error("without Docker, Croft says how the warm up goes")
	}
}

// Only a new stack can start with it on, and only if the person could read so.
func TestStartsWarm(t *testing.T) {
	said, unsaid := &api.Review{WarmUp: true}, &api.Review{}
	for _, tt := range []struct {
		name   string
		review *api.Review
		result history.Result
		want   bool
	}{
		{"a new stack", said, history.Worked, true},
		{"a new stack whose last steps are left", said, history.Unfinished, true},
		{"a new stack that failed", said, history.Failed, false},
		{"a new stack without streamed films", unsaid, history.Worked, false},
		{"a fix", nil, history.Worked, false},
	} {
		if got := startsWarm(desk.Work{Review: tt.review}, change.Outcome{Result: tt.result}); got != tt.want {
			t.Errorf("%s: got %v", tt.name, got)
		}
	}
}
