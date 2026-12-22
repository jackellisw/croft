package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Two images of one app can keep its settings in different places. Croft copies
// the right one before an update.
func TestAnImageWithItsSettingsElsewhere(t *testing.T) {
	text := strings.Replace(playerPack, `images: ["*/player"]`, `images: ["*/player"], moved: {images: ["test/player"], folders: {config: /player/config}}`, 1)
	known := parse(t, strings.ReplaceAll(text, "PORT", "80"))
	films := func(inside string) composed {
		c := service("films", player, object{"Mounts": []object{{"Type": "bind", "Source": "/srv/films", "Destination": inside}}})
		return composed{newest: "sha256:second", containers: []object{c}, packs: []pack.Pack{known}}
	}
	u, err := films("/player/config").plan(t, "films")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(u.Steps, func(s engine.Step) bool { return s.Do == engine.Copy && s.From.Path == "/srv/films" }) {
		t.Errorf("Croft doesn't copy the settings: %+v", u.Steps)
	}
	if _, err := films("/config").plan(t, "films"); err == nil || !strings.Contains(err.Error(), "inside its container at /player/config") {
		t.Errorf("Croft would lose the settings: %v", err)
	}
	if !slices.Equal(known.Backup.Include, []string{"/config"}) {
		t.Errorf("the pack itself changed: %+v", known.Backup)
	}
}
