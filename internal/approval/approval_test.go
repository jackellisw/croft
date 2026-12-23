package approval

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestApproval(t *testing.T) {
	file := filepath.Join(t.TempDir(), "croft", "password.json")
	if _, err := Give(file, "", "plan"); !errors.Is(err, ErrNoPassword) {
		t.Errorf("with no password set: %v", err)
	}
	if err := Set(file, "", "short"); err == nil {
		t.Error("a short password was accepted")
	}
	if err := Set(file, "", "a good one"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v. Want a file that only its owner can open", info.Mode(), err)
	}
	if data, _ := os.ReadFile(file); strings.Contains(string(data), "good") { //nolint:gosec // The test made it.
		t.Error("the file holds the password")
	}
	if err := Set(file, "a guess", "another one"); !errors.Is(err, ErrWrong) {
		t.Errorf("changed without the current password: %v", err)
	}
	if _, err := Give(file, "a guess", "plan"); !errors.Is(err, ErrWrong) {
		t.Errorf("approved with a guess: %v", err)
	}

	yes, err := Give(file, "a good one", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if err := yes.Use("another plan"); !errors.Is(err, ErrNotForThis) {
		t.Errorf("used for another plan: %v", err)
	}
	if err := yes.Use("plan"); err != nil {
		t.Errorf("the right plan: %v", err)
	}
	if err := yes.Use("plan"); !errors.Is(err, ErrUsed) {
		t.Errorf("used twice: %v", err)
	}
	old := &Approval{plan: "plan", until: time.Now().Add(-time.Second)}
	if err := old.Use("plan"); !errors.Is(err, ErrExpired) {
		t.Errorf("used late: %v", err)
	}
	// Any package can write these down. Neither is a yes.
	for _, forged := range []*Approval{nil, {}} {
		if err := forged.Use(""); err == nil {
			t.Error("a forged approval worked")
		}
	}
}

func TestFor(t *testing.T) {
	file := filepath.Join(t.TempDir(), "password.json")
	if err := Set(file, "", "a good one"); err != nil {
		t.Fatal(err)
	}
	yes, err := Give(file, "a good one", "whole")
	if err != nil {
		t.Fatal(err)
	}
	if yes.For("whole", "part") != nil {
		t.Error("a yes that nobody used yet was passed on")
	}
	if err := yes.Use("whole"); err != nil {
		t.Fatal(err)
	}
	if yes.For("another", "part") != nil || (*Approval)(nil).For("whole", "part") != nil {
		t.Error("a yes for another plan was passed on")
	}
	part := yes.For("whole", "part")
	if err := part.Use("another"); !errors.Is(err, ErrNotForThis) {
		t.Errorf("used for another part: %v", err)
	}
	if err := part.Use("part"); err != nil {
		t.Errorf("the right part: %v", err)
	}
	if err := part.Use("part"); err == nil {
		t.Error("used twice")
	}
}
