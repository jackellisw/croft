package engine_test

import (
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestSharingProgress(t *testing.T) {
	t.Parallel()
	part := engine.SharingPart{At: "sync.profiles", New: pack.Test{At: "count", Is: 0}}
	s := engine.Sharing{
		State: engine.Among{Each: "apps"}, Busy: pack.Test{At: "status", In: []any{"pending", "running"}},
		Failed: pack.Test{At: "status", Is: "failed"}, Done: pack.Test{At: "last", Exists: true},
	}
	for name, tt := range map[string]struct {
		about string
		want  engine.Progress
		bad   bool
	}{
		"new":            {`{"count":0,"status":"idle","last":null}`, engine.Progress{New: true}, false},
		"busy":           {`{"count":3,"status":"pending","last":null}`, engine.Progress{Busy: true}, false},
		"failed later":   {`{"count":3,"status":"failed","last":"2026"}`, engine.Progress{Failed: true, Done: true}, false},
		"done":           {`{"count":3,"status":"idle","last":"2026"}`, engine.Progress{Done: true}, false},
		"without a list": {`{"status":"idle"}`, engine.Progress{}, true}, // It must not count as new, or Croft would write over it.
	} {
		answer := decoded(t, `{"apps":[{"id":1,"sync":{"profiles":{"count":9}}},{"id":2,"sync":{"profiles":`+tt.about+`}}]}`)
		if got, err := s.Progress(answer, "2", part); got != tt.want || (err != nil) != tt.bad {
			t.Errorf("%s: got %+v and %v", name, got, err)
		}
	}
	if _, err := s.Progress(decoded(t, `{"apps":[]}`), "2", part); err == nil {
		t.Error("Croft knows how far an app is that isn't there")
	}
}

func TestSharingLacksAndDelay(t *testing.T) {
	t.Parallel()
	s := engine.Sharing{Has: engine.Among{Each: "."}, Name: "name", Waits: &engine.Among{Each: ".", Only: []pack.Test{{At: "id", Is: 1}}}, Zero: []string{"usenet", "torrent"}}
	has := decoded(t, `[{"name":"A"},{"name":"B"}]`)
	for _, tt := range []struct {
		want  []string
		lacks string
	}{{[]string{"A", "B"}, ""}, {[]string{"A", "C"}, "C"}} {
		if got, err := s.Lacks(has, tt.want); got != tt.lacks || err != nil {
			t.Errorf("got %q and %v", got, err)
		}
	}
	if _, err := s.Lacks(decoded(t, `{}`), nil); err == nil {
		t.Error("an answer without a list is no list")
	}
	for text, want := range map[string]string{
		`[{"id":2,"usenet":9,"torrent":9},{"id":1,"usenet":0,"torrent":0}]`: "", `[{"id":1,"usenet":0,"torrent":600}]`: "600", `[]`: "",
	} {
		if got, err := s.Delay(decoded(t, text)); got != want || err != nil {
			t.Errorf("%s: got %q and %v", text, got, err)
		}
	}
	if _, err := s.Delay(decoded(t, `[{"id":1}]`)); err == nil {
		t.Error("Croft can't know that there is no delay")
	}
}

func TestPickTheSecondChoice(t *testing.T) {
	t.Parallel()
	e := engine.Entry{App: "Asker", Look: &engine.Look{Each: "profiles", OrFirst: true, Only: []pack.Test{{At: "name", Is: "Best"}}, Or: []pack.Test{{At: "name", Is: "Good"}}}}
	for text, want := range map[string]string{
		`[{"name":"Any"},{"name":"Good"},{"name":"Best"}]`: "Best",
		`[{"name":"Any"},{"name":"Good"}]`:                 "Good",
		`[{"name":"Any"},{"name":"Other"}]`:                "Any",
	} {
		item, err := e.Pick(decoded(t, `{"profiles":`+text+`}`))
		if err != nil || item.(map[string]any)["name"] != want {
			t.Errorf("%s: got %v and %v, want %s", text, item, err, want)
		}
	}
}
