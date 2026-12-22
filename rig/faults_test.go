//go:build rig

package rig

import (
	"slices"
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
	for _, id := range []string{"rig-mount/mount", "rig-jellyfin/library-folders", "rig-jellyfin/plays-a-file"} {
		if _, asked := results[id]; !asked {
			t.Errorf("%s was never checked", id)
		}
	}
	// The film server isn't an app that Croft knows, and Croft must say so.
	if !slices.Equal(r.NotChecked, []string{"rig-webdav"}) {
		t.Errorf("not checked: %q, want only rig-webdav", r.NotChecked)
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
	if got := results["rig-jellyfin/plays-a-file"]; got.Status != "blocked" || got.BlockedBy != cause {
		t.Errorf("playback is %s by %q, want blocked by %s", got.Status, got.BlockedBy, cause)
	}
	if got := results["rig-jellyfin/answers"]; got.Status != "ok" {
		t.Errorf("Jellyfin is %s, want ok, because it still answers", got.Status)
	}
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
}
