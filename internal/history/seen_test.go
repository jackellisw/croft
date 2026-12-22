package history_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/jackellisw/croft/internal/history"
)

func TestSeen(t *testing.T) {
	dir := t.TempDir()
	if got, err := history.Seen[string](t.Context(), dir, "plays"); err != nil || len(got) != 0 {
		t.Errorf("before anything was seen: %v, %v", got, err)
	}
	see := func(kind, about, what string) {
		t.Helper()
		if err := history.See(t.Context(), dir, kind, about, what, 3); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 4 {
		see("plays", fmt.Sprint("device ", i), fmt.Sprint("film ", i))
	}
	see("speed", "one", "fast")
	see("plays", "device 2", "another film")
	got, err := history.Seen[string](t.Context(), dir, "plays")
	if err != nil || fmt.Sprint(got) != "[another film film 3 film 1]" {
		t.Errorf("got %v, %v, want the last three, one for each device", got, err)
	}
}

// Seeing something must never wait for a change, or hold one up.
func TestSeeDuringAChange(t *testing.T) {
	dir := t.TempDir()
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	var all sync.WaitGroup
	for i := range 5 {
		all.Go(func() {
			if err := history.See(t.Context(), dir, "plays", fmt.Sprint(i), i, 5); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if got, err := history.Seen[int](t.Context(), dir, "plays"); err != nil || len(got) != 5 {
		t.Errorf("got %v, %v", got, err)
	}
}
