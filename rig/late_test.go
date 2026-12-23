//go:build rig

package rig

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// Croft makes a folder in the mount of an app that has just loaded. It must never
// make one on the disk below, because the mount would hide that later.
//
// The mount here is a folder in memory. The rig can't use the sponsors' Zurg, which
// is the only app that needs this now, because its image isn't public.
func TestMakeInMount(t *testing.T) {
	s, home := building(t)
	s.vpn = noVPN
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	keeper := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.ID == "radarr" })].Run
	image := keeper.Image + ":" + keeper.Version + "@" + keeper.Digest
	s.must(t, "docker", "pull", "--quiet", image)

	streams := home + "/data/streams"
	mount := streams + "/slow"
	if err := os.MkdirAll(mount, 0o755); err != nil { //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	step := engine.Step{Do: engine.MakeInMount, Container: "croft-radarr", Image: image, InMount: &engine.MountFolder{
		App: "Slow", In: streams, Path: "slow/films", UID: os.Getuid(), GID: os.Getgid(),
	}}
	if out, err := s.command("docker", step.Docker()...); err == nil || !strings.Contains(out, "nothing is mounted there") {
		t.Errorf("without a mount: %v\n%s", err, out)
	}
	if inside, err := os.ReadDir(mount); err != nil || len(inside) != 0 {
		t.Fatalf("Croft made something on the disk: %v, %v", inside, err)
	}

	s.must(t, "sudo", "-n", "mount", "-t", "tmpfs", "-o", "mode=0777", "tmpfs", mount)
	t.Cleanup(func() { s.must(t, "sudo", "-n", "umount", "--lazy", mount) })
	for range 2 { // The second time, it is there already.
		s.must(t, "docker", step.Docker()...)
	}
	about, err := os.Stat(filepath.Join(mount, "films"))
	if err != nil {
		t.Fatal(err)
	}
	if owner := about.Sys().(*syscall.Stat_t); int(owner.Uid) != os.Getuid() || int(owner.Gid) != os.Getgid() {
		t.Errorf("the folder belongs to %d:%d", owner.Uid, owner.Gid)
	}
}
