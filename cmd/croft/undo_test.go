package main

// These come from a review of updates and undo. Each one was a real fault.

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/history"
)

// The terminal goes away during a step, for example because an SSH connection
// drops. The fake docker sends the signal that Linux sends then. Croft catches Ctrl+C but not this, so it dies where it is. During an
// update, that leaves the app stopped.
func TestTerminalGoesAway(t *testing.T) {
	var running atomic.Bool
	tty, said, done, dir := session(t, alone, "#!/bin/sh\nkill -HUP $PPID\nsleep 1\necho x > \"$DIR/finished\"\n", &running)
	waitFor(t, "the question", func() bool { return strings.Contains(said(), "password: ") })
	time.Sleep(200 * time.Millisecond)
	_, _ = tty.Write([]byte("a good one\n"))
	waitFor(t, "the step", func() bool { _, err := os.Stat(dir + "/finished"); return err == nil })
	running.Store(true)
	code := <-done
	log, err := history.Open(t.Context(), filepath.Join(dir, "croft"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	entries, err := log.Entries(t.Context())
	if err != nil || len(entries) != 1 {
		t.Fatalf("got %d entries, %v", len(entries), err)
	}
	if entries[0].Result == history.Running {
		t.Errorf("Croft died in the middle of a step (exit %d, step %d done) and cleaned nothing up", code, entries[0].Step)
	}
}

// Ctrl+C also stops the program that reads what Croft says, such as tee. Croft
// then has nobody to talk to, but it still has to finish.
func TestNobodyListens(t *testing.T) {
	var running atomic.Bool
	tty, said, _, dir := session(t, piped, "#!/bin/sh\necho x > \"$DIR/started\"\nsleep 1\n", &running)
	waitFor(t, "the question", func() bool { return strings.Contains(said(), "password: ") })
	time.Sleep(200 * time.Millisecond)
	_, _ = tty.Write([]byte("a good one\n"))
	waitFor(t, "the step", func() bool { _, err := os.Stat(dir + "/started"); return err == nil })
	_, _ = tty.Write([]byte{3}) // Ctrl+C
	waitFor(t, "the end in the history", func() bool {
		log, err := history.Open(t.Context(), filepath.Join(dir, "croft"))
		if err != nil {
			return false
		}
		defer func() { _ = log.Close() }()
		entries, err := log.Entries(t.Context())
		return err == nil && len(entries) == 1 && entries[0].Result != history.Running
	})
}

// Forget leaves an empty folder. The next plans each delete it again, while the app is stopped.
func TestEmptyCopiesPileUp(t *testing.T) {
	state := t.TempDir()
	t.Setenv("XDG_STATE_HOME", state)
	for _, n := range []string{"1", "2", "3", "4"} { // Four updates. Only the last copy has anything in it.
		if err := os.MkdirAll(filepath.Join(state, "croft", "copies", "films", n, "1"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "croft", "copies", "films", "4", "1", "films.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, old, err := copiesFor("films")
	if err != nil {
		t.Fatal(err)
	}
	if len(old) != 1 {
		t.Errorf("the plan deletes %d copies, but there is only one: %q", len(old), old)
	}
}
