package engine_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func answerOf(t *testing.T, text string) (answer any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

// Croft starts a copy only if the app says about each other server that it
// doesn't write there.
func TestRoundIsSafe(t *testing.T) {
	r := engine.Round{App: "Copier", About: "New", Each: ".", Same: []pack.Test{{At: "id", Is: "new"}}, Others: []pack.Test{{At: "writes", Is: false}}, Name: "id"}
	for answer, want := range map[string]string{
		`[{"id": "old", "writes": false}, {"id": "new", "writes": true}]`: "",
		`[{"id": "new", "writes": true}]`:                                 "",
		`[{"id": "old", "writes": true}, {"id": "new"}]`:                  `may also write to "old"`,
		`[{"id": "old"}, {"id": "new"}]`:                                  `may also write to "old"`,
		`[{"id": "new"}, {"id": "old\n\u001b[31m", "writes": "no"}]`:      `may also write to "old\n\x1b[31m"`,
		`{"error": "busy"}`: "doesn't understand",
		`null`:              "doesn't understand",
	} {
		err := r.Safe(answerOf(t, answer))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", answer, err, want)
		}
	}
	if _, err := r.Entry(answerOf(t, `[{"id": "old"}]`)); err == nil || !strings.Contains(err.Error(), "Copier has nothing for New") {
		t.Errorf("a server that isn't there: %v", err)
	}
	r.Done = []pack.Test{{At: "last", Exists: true}}
	if r.Finished(answerOf(t, `{"last": null}`)) || !r.Finished(answerOf(t, `{"last": "today"}`)) {
		t.Error("a round is finished before the app has a date for it, or never")
	}
}

// Some media servers keep the folders of a library in a list of objects.
func TestFindGoesThroughLists(t *testing.T) {
	e := engine.Entry{Each: "all", Same: []pack.Test{{At: "places.path", Is: "/films"}}}
	for answer, there := range map[string]bool{
		`{"all": [{"places": [{"path": "/tv"}]}, {"places": [{"path": "/kids"}, {"path": "/films"}]}]}`: true,
		`{"all": [{"places": [{"path": "/films/kids"}]}]}`:                                              false,
		`{"all": [{"places": []}, {}]}`:                                                                 false,
		`{"all": [{"places": {"path": "/films"}}]}`:                                                     true,
	} {
		item, err := e.Find(answerOf(t, answer))
		if err != nil || (item != nil) != there {
			t.Errorf("%s: got %v, %v", answer, item, err)
		}
	}
}
