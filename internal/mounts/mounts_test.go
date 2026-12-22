package mounts_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/helper"
	"github.com/jackellisw/croft/internal/mounts"
)

// The test program stands in for Croft when Probe starts a second copy of it.
func TestMain(m *testing.M) {
	if helped, err := helper.Serve(os.Args[1:], os.Stdout, mounts.Commands); err != nil {
		os.Exit(1)
	} else if helped {
		return
	}
	os.Exit(m.Run())
}

func TestParse(t *testing.T) {
	table := `24 30 0:22 / /proc rw,nosuid shared:12 - proc proc rw
868 30 0:87 / /srv/my\040films rw,nosuid shared:755 - fuse.example films: rw,user_id=0
42 24 0:34 / /sys/fs/fuse/connections rw - fusectl fusectl rw
`
	got, err := mounts.Parse(strings.NewReader(table))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[1].Path != "/srv/my films" {
		t.Fatalf("got %+v", got)
	}
	for i, want := range []bool{false, true, false} {
		if got[i].FUSE() != want {
			t.Errorf("%s: FUSE() = %v, want %v", got[i].Path, got[i].FUSE(), want)
		}
	}
	if _, err := mounts.Parse(strings.NewReader("nonsense\n")); err == nil {
		t.Error("got no error for a line that isn't a mount")
	}
}

func TestProbe(t *testing.T) {
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	// Opening a pipe with no writer blocks for good, like a hung mount.
	pipe := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path string
		want mounts.State
	}{
		{dir, mounts.Live},
		{filepath.Join(dir, "gone"), mounts.Missing},
		{locked, mounts.Denied},
		{pipe, mounts.Stuck},
	}
	for _, tt := range tests {
		if tt.want == mounts.Denied && os.Getuid() == 0 {
			continue // Nothing is locked for root.
		}
		// The race detector makes the helper take a second to exit, so allow more than that.
		start := time.Now()
		if got := mounts.Probe(t.Context(), tt.path, 3*time.Second); got != tt.want {
			t.Errorf("Probe(%s) = %s, want %s", tt.path, got, tt.want)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("Probe(%s) took %s", tt.path, took)
		}
	}
}

func TestFirstLink(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link, file := filepath.Join(dir, "link"), filepath.Join(dir, "file")
	if err := os.Symlink("/not/here/a\nfilm", link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	found := mounts.Link{Path: link, Target: "/not/here/a\nfilm"}
	tests := []struct {
		path  string
		link  mounts.Link
		state mounts.State
	}{
		{link, found, mounts.Live},
		{filepath.Join(link, "below", "it"), found, mounts.Live},
		{file, mounts.Link{}, mounts.Live},
		{filepath.Join(dir, "gone"), mounts.Link{Path: filepath.Join(dir, "gone")}, mounts.Missing},
	}
	for _, tt := range tests {
		link, state := mounts.FirstLink(t.Context(), tt.path, 3*time.Second)
		if link != tt.link || state != tt.state {
			t.Errorf("FirstLink(%s) = %q, %s, want %q, %s", tt.path, link, state, tt.link, tt.state)
		}
	}
}

// TestProbeRealMount needs permission to mount, so it runs only when
// CROFT_TEST_MOUNT holds a command that mounts one folder on another and
// stays in the foreground. The test adds the two folders to the end.
func TestProbeRealMount(t *testing.T) {
	command := strings.Fields(os.Getenv("CROFT_TEST_MOUNT"))
	if len(command) == 0 {
		t.Skip("CROFT_TEST_MOUNT isn't set")
	}
	source, target := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "film"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), command[0], append(command[1:], source, target)...) //nolint:gosec // The tester chose the program.
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGCONT)
		_ = cmd.Process.Kill()
		_ = exec.Command("fusermount3", "-uz", target).Run() //nolint:gosec,noctx // It unmounts this test's own folder.
	})
	waitForMount(t, target)

	if got := mounts.Probe(t.Context(), target, 2*time.Second); got != mounts.Live {
		t.Fatalf("running mount: got %s", got)
	}
	_ = cmd.Process.Signal(syscall.SIGSTOP)
	if got := mounts.Probe(t.Context(), target, time.Second); got != mounts.Stuck {
		t.Errorf("frozen mount: got %s", got)
	}
	_ = cmd.Process.Signal(syscall.SIGCONT)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if got := mounts.Probe(t.Context(), target, 2*time.Second); got != mounts.Dead {
		t.Errorf("killed mount: got %s", got)
	}
}

func waitForMount(t *testing.T, path string) {
	t.Helper()
	for range 100 {
		table, err := mounts.Host()
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range table {
			if e.Path == path && e.FUSE() {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(fmt.Errorf("%s was never mounted", path))
}
