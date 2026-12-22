//go:build rig

package rig

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Fault 1: nothing is broken. A false alarm is a bug.
func TestNothingBroken(t *testing.T) {
	s := healthy(t)
	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	for _, id := range []string{"rig-mount/mount", "rig-jellyfin/library-folders", "rig-jellyfin/plays-a-file", "rig-jellyfin/plays-a-file@rig-mount"} {
		if _, asked := results[id]; !asked {
			t.Errorf("%s was never checked", id)
		}
	}
	for id, film := range map[string]string{"rig-jellyfin/plays-a-file": "Disk Film", "rig-jellyfin/plays-a-file@rig-mount": "Test Film"} {
		if !strings.Contains(results[id].Say, film) {
			t.Errorf("%s tested the wrong film: %s", id, results[id].Say)
		}
	}
	// The film server isn't an app that Croft knows, and Croft must say so.
	if !slices.Equal(r.NotChecked, []string{"rig-webdav"}) {
		t.Errorf("not checked: %q, want only rig-webdav", r.NotChecked)
	}
	if got := r.says(); got != "Everything Croft checked is working. That includes reading part of a real film from each source." {
		t.Errorf("Croft says %q", got)
	}
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
}

// Fault 2: the mount's process is killed. That is one problem.
func TestMountKilled(t *testing.T) {
	s := healthy(t)
	s.compose(t, "kill", "--signal", "SIGKILL", "mount")
	results, r, code := s.check(t)

	const cause = "rig-mount/running"
	for _, one := range r.Results {
		if one.Status == "broken" && one.ID != cause {
			t.Errorf("%s is a second problem: %s", one.ID, one.Say)
		}
	}
	if got := results[cause]; got.Status != "broken" || got.Say != "The mount died because rclone stopped." {
		t.Errorf("%s is %s: %q", cause, got.Status, got.Say)
	}
	if got := results["rig-jellyfin/plays-a-file@rig-mount"]; got.Status != "blocked" || got.BlockedBy != cause {
		t.Errorf("playback is %s by %q, want blocked by %s", got.Status, got.BlockedBy, cause)
	}
	if got := results["rig-jellyfin/plays-a-file"]; got.Status != "ok" {
		t.Errorf("playback from disk is %s (%s), want ok, because it doesn't need the mount", got.Status, got.Say)
	}
	if got := results["rig-jellyfin/answers"]; got.Status != "ok" {
		t.Errorf("Jellyfin is %s, want ok, because it still answers", got.Status)
	}
	if got := r.says(); got != "Streamed films won't play. The mount is down. Films on disk still play." {
		t.Errorf("Croft says %q", got)
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}

	// Croft's advice has to work. The rig pastes it into a shell, word for word.
	advice := results[cause].Fix.Command
	if advice == "" {
		t.Fatal("Croft gave no advice")
	}
	s.must(t, "sh", "-c", advice)
	eventually(t, "everything to work after following the advice", func() error {
		if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
			return errors.New(r.says())
		}
		return nil
	})
}
