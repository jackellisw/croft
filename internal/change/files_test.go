package change

import (
	"errors"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

// A limit on the size of a file fails a write halfway, as a full disk does.
func TestDiskFull(t *testing.T) {
	const room = 4096
	one, two := strings.Repeat("a", 5000), strings.Repeat("b", 6000)
	uid, gid := os.Getuid(), os.Getgid()
	full := func(t *testing.T, write func() error) {
		t.Helper()
		var was syscall.Rlimit
		if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
			t.Fatal(err)
		}
		signal.Ignore(syscall.SIGXFSZ)
		defer signal.Reset(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: room, Max: was.Max}); err != nil {
			t.Fatal(err)
		}
		err := write()
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(err, syscall.EFBIG) {
			t.Fatalf("the write should fail: %v", err)
		}
	}
	t.Run("a file that Croft replaces", func(t *testing.T) {
		dir := t.TempDir()
		path := dir + "/compose.yaml"
		if err := os.WriteFile(path, []byte(one), 0o600); err != nil {
			t.Fatal(err)
		}
		full(t, func() error {
			return writeFile(engine.File{Path: path, Old: one, Text: two, UID: uid, GID: gid})
		})
		if now, _ := os.ReadFile(path); string(now) != one { //nolint:gosec // The test made it.
			t.Errorf("%d characters of the old file are left", len(now))
		}
		if left, _ := os.ReadDir(dir); len(left) != 1 {
			t.Errorf("Croft left %v", left)
		}
	})
	t.Run("a new file", func(t *testing.T) {
		path := t.TempDir() + "/app.ini"
		full(t, func() error {
			return writeFile(engine.File{Path: path, Text: two, UID: uid, GID: gid, Settings: true})
		})
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("half a file is left: %v", err)
		}
	})
	t.Run("somebody else's file keeps its room", func(t *testing.T) {
		path := t.TempDir() + "/compose.yaml"
		if err := os.WriteFile(path, []byte(one), 0o600); err != nil {
			t.Fatal(err)
		}
		full(t, func() error { return overwrite(path, []byte(two)) })
		if info, err := os.Stat(path); err != nil || info.Size() < int64(len(one)) {
			t.Errorf("there may be no room to put the old text back: %v %v", info, err)
		}
		if err := overwrite(path, []byte(one)); err != nil {
			t.Fatal(err)
		}
		if now, _ := os.ReadFile(path); string(now) != one { //nolint:gosec // The test made it.
			t.Error("the old text isn't back")
		}
	})
}
