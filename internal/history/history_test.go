package history_test

import (
	"errors"
	"testing"

	"github.com/jackellisw/croft/internal/history"
)

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := history.Open(t.Context(), dir); !errors.Is(err, history.ErrBusy) {
		t.Errorf("a second Croft got %v, want ErrBusy", err)
	}
	first, err := log.Begin(t.Context(), "Start films", map[string]string{"id": "1f"})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(log.Did(t.Context(), first, 2), log.End(t.Context(), first, history.Worked, "Films plays again.")); err != nil {
		t.Fatal(err)
	}
	if _, err := log.Begin(t.Context(), "Start shows", nil); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}

	// The next copy of Croft finds both, and can tell that one never ended.
	log, err = history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	got, err := log.Entries(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v. Want two changes", got, err)
	}
	if e := got[0]; e.Title != "Start shows" || e.Result != history.Running || !e.Finished.IsZero() {
		t.Errorf("the one that was cut off: %+v", e)
	}
	if e := got[1]; e.Result != history.Worked || e.Step != 2 || e.Say != "Films plays again." || string(e.Plan) != `{"id":"1f"}` || e.Finished.IsZero() {
		t.Errorf("the one that worked: %+v", e)
	}
}

// The page shows the history while a change runs, and the change has the log then.
func TestReadDuringAChange(t *testing.T) {
	dir := t.TempDir()
	if entries, changing, err := history.Read(t.Context(), dir); err != nil || changing || len(entries) > 0 {
		t.Errorf("with no history yet: %+v, %t, %v", entries, changing, err)
	}
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := log.Begin(t.Context(), "Start films", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Did(t.Context(), id, 1); err != nil {
		t.Fatal(err)
	}
	if entries, changing, err := history.Read(t.Context(), dir); err != nil || !changing || len(entries) != 1 || entries[0].Step != 1 {
		t.Errorf("during the change: %+v, %t, %v", entries, changing, err)
	}
	// Croft goes away without an end.
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, changing, err := history.Read(t.Context(), dir); err != nil || changing || entries[0].Result != history.Running {
		t.Errorf("after Croft was cut off: %+v, %t, %v", entries, changing, err)
	}
	// Reading leaves the log free.
	if log, err = history.Open(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
}
