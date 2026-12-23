package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/door"
)

func TestAccessNeedsAPerson(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	tests := []struct {
		args string
		say  string
	}{
		{"", "Usage"},
		{"maybe", "Usage"},
		{"off now", "Usage"},
		{"on", "Run the command in a terminal"},
		{"on 203.0.113.9", "isn't a name"},
		{"on *", "isn't a name"},
		{"on http://croft.example", "isn't a name"},
	}
	for _, tt := range tests {
		var errOut bytes.Buffer
		if code := setAccess(strings.Fields(tt.args), in, io.Discard, &errOut); code != 2 || !strings.Contains(errOut.String(), tt.say) {
			t.Errorf("access %s: code %d, said %q; want %q", tt.args, code, errOut.String(), tt.say)
		}
	}
	if s, err := loadAccess(); err != nil || s.On {
		t.Errorf("access is %+v, %v", s, err)
	}
}

func TestAccessInATerminal(t *testing.T) {
	tty, said, done, dir := session(t, `exec "$DIR/real-croft" access on Croft.example`, "", &atomic.Bool{})
	waitFor(t, "the question", func() bool { return strings.Contains(said(), "Croft password: ") })
	if _, err := io.WriteString(tty, "a good one\n"); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 0 || !strings.Contains(said(), "isn't encrypted") || strings.Contains(said(), "a good one") {
		t.Fatalf("code %d, said %q", code, said())
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	s, err := loadAccess()
	if err != nil || !s.On || s.Turn == "" || !slices.Equal(s.Names, []string{"croft.example"}) {
		t.Fatalf("access is %+v, %v", s, err)
	}
	// It is still on after a restart, and nobody needs the password to turn it off.
	d, err := newDoor(1, &approval.Guesses{})
	if err != nil {
		t.Fatal(err)
	}
	if a, err := d.Access(); err != nil || !a.On {
		t.Errorf("a new Croft says %+v, %v", a, err)
	}
	var out bytes.Buffer
	if code := setAccess([]string{"off"}, nil, &out, io.Discard); code != 0 || !strings.Contains(out.String(), "Only this server") {
		t.Errorf("turning it off: code %d, said %q", code, out.String())
	}
	if s, err := loadAccess(); err != nil || s.On {
		t.Errorf("access is %+v, %v", s, err)
	}
}

func TestABrokenAccessFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := saveAccess(door.Setting{On: true}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "croft", "access.json")
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v; want a file that only its owner can open", info, err)
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadAccess(); err == nil {
		t.Error("a broken file says that access is off")
	}
	if code := setAccess([]string{"off"}, nil, io.Discard, io.Discard); code != 0 {
		t.Error("a broken file can't be turned off")
	}
	if s, err := loadAccess(); err != nil || s.On {
		t.Errorf("access is %+v, %v", s, err)
	}
}
