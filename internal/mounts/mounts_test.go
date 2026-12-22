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
51 24 0:40 / /tank/media rw - zfs tank/my\040media rw
`
	got, err := mounts.Parse(strings.NewReader(table))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[1].Path != "/srv/my films" || got[1].Pool != "" || got[3].Pool != "tank" {
		t.Fatalf("got %+v", got)
	}
	for i, want := range []bool{false, true, false, false} {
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

func TestOwnerOf(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "shared")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	above, _ := mounts.OwnerOf(t.Context(), filepath.Dir(dir), 3*time.Second)
	want := mounts.Owner{UID: os.Getuid(), GID: os.Getgid(), Mode: 0o750, Device: above.Device}
	if got, state := mounts.OwnerOf(t.Context(), dir, 3*time.Second); got != want || state != mounts.Live {
		t.Errorf("got %+v and %s, want %+v", got, state, want)
	}
	if proc, _ := mounts.OwnerOf(t.Context(), "/proc", 3*time.Second); want.Device == "" || proc.Device == want.Device {
		t.Errorf("/proc is on %q and the folder on %q, want two filesystems", proc.Device, want.Device)
	}
	if _, state := mounts.OwnerOf(t.Context(), dir+"/gone", 3*time.Second); state != mounts.Missing {
		t.Errorf("a folder that isn't there: %s", state)
	}
	setfacl, err := exec.LookPath("setfacl")
	if err != nil {
		t.Skip("setfacl isn't installed")
	}
	if err := exec.CommandContext(t.Context(), setfacl, "-m", "u:12345:rwx", dir).Run(); err != nil { //nolint:gosec // Fixed arguments.
		t.Skip("this filesystem has no ACLs")
	}
	if got, _ := mounts.OwnerOf(t.Context(), dir, 3*time.Second); !got.Extra {
		t.Errorf("a folder with an ACL: %+v", got)
	}
}

func TestSpaceOf(t *testing.T) {
	dir := t.TempDir()
	var want syscall.Statfs_t
	if err := syscall.Statfs(dir, &want); err != nil {
		t.Fatal(err)
	}
	got, state := mounts.SpaceOf(t.Context(), dir, 3*time.Second)
	if size := want.Blocks * uint64(want.Bsize); state != mounts.Live || got.Total != size || got.Free == 0 || got.Free > size || got.NoMoreFiles { //nolint:gosec // A block has a positive size.
		t.Errorf("got %+v and %s, want %d bytes and some room", got, state, size)
	}
	if _, state := mounts.SpaceOf(t.Context(), dir+"/gone", 3*time.Second); state != mounts.Missing {
		t.Errorf("a folder that isn't there: %s", state)
	}
}

// This process sees the same mounts by either name.
func TestOf(t *testing.T) {
	host, err := mounts.Host()
	if err != nil {
		t.Fatal(err)
	}
	mine, err := mounts.Of(os.Getpid())
	if err != nil || len(mine) == 0 || len(mine) != len(host) || mine[0] != host[0] || mine[0].Device == "" {
		t.Errorf("got %d mounts and %v, want the %d that Host gives", len(mine), err, len(host))
	}
	if _, err := mounts.Of(-1); err == nil {
		t.Error("got no error for a process that can't exist")
	}
}

func TestReadPart(t *testing.T) {
	dir := t.TempDir()
	film, pipe := filepath.Join(dir, "a film: part 2.mkv"), filepath.Join(dir, "pipe")
	if err := os.WriteFile(film, make([]byte, 5000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	got, state := mounts.ReadPart(t.Context(), film, 1000, 4000, 3*time.Second)
	if state != mounts.Live || got.Size != 5000 || got.First <= 0 {
		t.Errorf("got %+v, %s", got, state)
	}
	tests := []struct {
		name, path     string
		offset, length int64
		want           mounts.State
	}{
		{"past the end", film, 1001, 4000, mounts.Failed},
		{"nothing to read", film, 0, 0, mounts.Failed},
		{"a folder", dir, 0, 1, mounts.Failed},
		{"a pipe that nobody writes to", pipe, 0, 1, mounts.Failed},
		{"no file", filepath.Join(dir, "gone"), 0, 1, mounts.Missing},
	}
	for _, tt := range tests {
		if got, state := mounts.ReadPart(t.Context(), tt.path, tt.offset, tt.length, 3*time.Second); state != tt.want || got != (mounts.Part{}) {
			t.Errorf("%s: got %+v, %s, want %s", tt.name, got, state, tt.want)
		}
	}
}
