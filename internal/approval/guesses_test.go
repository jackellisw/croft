package approval

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestGuesses(t *testing.T) {
	var g Guesses
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	wrong, right := func() error { return ErrWrong }, func() error { return nil }
	try := func(who Who, check func() error) error { return g.Try(As(t.Context(), who), now, check) }
	stranger := func(i int) Who { return Who{Name: fmt.Sprintf("192.168.1.%d", i), Stranger: true} }
	phone := Who{Name: "session 1"}

	for range 5 {
		if err := try(stranger(66), wrong); !errors.Is(err, ErrWrong) {
			t.Fatal(err)
		}
	}
	if err := try(stranger(66), right); !errors.Is(err, ErrTooOften) {
		t.Errorf("the sixth try of one device: %v", err)
	}
	// The owner's new phone, one that has signed in, and the machine itself.
	for _, who := range []Who{stranger(20), phone, {}} {
		if err := try(who, right); err != nil {
			t.Errorf("%+v has to wait for a stranger: %v", who, err)
		}
	}
	// One device that never stops can't use up what the others have.
	for range 1000 {
		now = now.Add(time.Second)
		_ = try(stranger(66), wrong)
	}
	if err := try(stranger(20), right); err != nil {
		t.Errorf("after 1000 seconds of guesses from one device: %v", err)
	}
	// Changing the address for each guess doesn't help for long, and still
	// doesn't touch somebody who has signed in.
	allowed := 0
	for i := range 600 {
		now = now.Add(time.Second / 10)
		if err := try(Who{Name: fmt.Sprint("fd00::", i), Stranger: true}, wrong); errors.Is(err, ErrWrong) {
			allowed++
		}
	}
	if allowed > strangers+6 {
		t.Errorf("%d guesses got through in a minute from 600 addresses", allowed)
	}
	for _, who := range []Who{phone, {}} {
		if err := try(who, right); err != nil {
			t.Errorf("%+v has to wait for strangers: %v", who, err)
		}
	}
	now = now.Add(time.Hour)
	if err := try(stranger(1), right); err != nil || len(g.by) != 0 {
		t.Errorf("an hour later: %v, and %d are remembered", err, len(g.by))
	}
	if from(context.Background()) != (Who{}) {
		t.Error("nobody is somebody")
	}
}

func TestStamp(t *testing.T) {
	file := filepath.Join(t.TempDir(), "password.json")
	if s, err := Stamp(file); s != "" || err != nil {
		t.Errorf("without a password: %q, %v", s, err)
	}
	if err := Set(file, "", "a good one"); err != nil {
		t.Fatal(err)
	}
	first, err := Stamp(file)
	if err != nil || first == "" {
		t.Fatalf("%q, %v", first, err)
	}
	if err := Set(file, "a good one", "a good one"); err != nil {
		t.Fatal(err)
	}
	if again, err := Stamp(file); again == first || err != nil {
		t.Errorf("a new password has the old stamp: %v", err)
	}
}
