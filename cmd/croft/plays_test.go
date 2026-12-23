package main

import (
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

// Croft sees a film only while it plays, so it has to remember.
func TestPlaysAreRemembered(t *testing.T) {
	tv := engine.Play{Container: "films", App: "Player", Device: "TV", Title: "First", Way: engine.Direct}
	phone := engine.Play{Container: "films", App: "Player", Device: "Phone", Title: "Other", Way: engine.Converted}
	again := tv
	again.Title = "Second"
	for _, plays := range [][]engine.Play{{tv, phone}, {}, {again}} {
		if err := rememberPlays(t.Context(), plays); err != nil {
			t.Fatal(err)
		}
	}
	shown, err := newPages("", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := shown.Plays(t.Context())
	if err != nil || len(got) != 2 || got[0].Title != "Second" || got[1].Device != "Phone" || got[0].At.IsZero() {
		t.Errorf("got %+v, %v", got, err)
	}
}
