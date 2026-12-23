package appkey_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
)

func TestSeek(t *testing.T) {
	wants := []appkey.Want{
		{ID: "shows", Names: []string{"shows", "Shows"}, Files: []string{"config.xml", "shows.db"}},
		{ID: "films", Names: []string{"films"}, Files: []string{"config/films.yaml"}},
	}
	outside := t.TempDir()
	for _, file := range []string{"config.xml", "shows.db"} {
		if err := os.WriteFile(filepath.Join(outside, file), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tt := range []struct {
		name  string
		files []string
		as    []string
		// locked is a folder that Croft can't look into, and link one that leads out of the root.
		locked, link string
		want         []appkey.Place
		part         bool
	}{
		{name: "nothing", files: []string{"other/config.xml"}},
		{name: "one of each", files: []string{"shows/config.xml", "shows/shows.db", "films/config/films.yaml"}, want: []appkey.Place{{"shows", "shows"}, {"films", "films"}}},
		{name: "another place", files: []string{"config/shows/config.xml", "config/shows/shows.db"}, want: []appkey.Place{{"shows", "config/shows"}}},
		{name: "the folder itself", files: []string{"config.xml", "shows.db"}, as: []string{"shows"}, want: []appkey.Place{{"shows", "."}}},
		{name: "files of no app in particular", files: []string{"config.xml", "shows.db"}},
		{name: "two of one app", files: []string{"shows/a/config.xml", "shows/a/shows.db", "shows/b/config.xml", "shows/b/shows.db"}, want: []appkey.Place{{"shows", "shows/a"}, {"shows", "shows/b"}}},
		{name: "only one of its files", files: []string{"shows/config.xml"}},
		{name: "a folder that is locked", files: []string{"shows/config.xml", "shows/shows.db", "films/config/films.yaml"}, locked: "shows", want: []appkey.Place{{"films", "films"}}, part: true},
		{name: "a link that leads out", link: "shows", part: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for _, file := range tt.files {
				if err := os.MkdirAll(filepath.Join(root, filepath.Dir(file)), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, file), nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.locked != "" {
				locked := filepath.Join(root, tt.locked)
				if err := os.Chmod(locked, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // A folder needs the x.
			}
			if tt.link != "" {
				if err := os.Symlink(outside, filepath.Join(root, tt.link)); err != nil {
					t.Fatal(err)
				}
			}
			found, whole := appkey.Seek(t.Context(), root, tt.as, wants, 5*time.Second)
			if !slices.Equal(found, tt.want) || whole == tt.part {
				t.Errorf("got %v, %t, want %v, %t", found, whole, tt.want, !tt.part)
			}
		})
	}
	file := filepath.Join(outside, "config.xml")
	if found, whole := appkey.Seek(t.Context(), file, nil, wants, 5*time.Second); found != nil || !whole {
		t.Errorf("in a file, got %v, %t", found, whole)
	}
	if found, whole := appkey.Seek(t.Context(), filepath.Join(outside, "gone"), nil, wants, 5*time.Second); found != nil || whole {
		t.Errorf("in a folder that is gone, got %v, %t", found, whole)
	}
}
