package packs_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

func TestEveryPackLoads(t *testing.T) {
	if _, err := pack.Load(packs.FS); err != nil {
		t.Fatal(err)
	}
}

// Rule 6: the engine must not know which app it is talking to.
func TestNoAppNamesOutsidePacks(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"../cmd", "../internal"} {
		err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") {
				return err
			}
			data, err := os.ReadFile(file) //nolint:gosec // The path comes from walking this repository.
			if err != nil {
				return err
			}
			code := strings.ToLower(string(data))
			for _, p := range all {
				name, _, _ := strings.Cut(strings.ToLower(p.Name), " ")
				if strings.Contains(code, name) {
					t.Errorf("%s mentions %s. Move what it knows into the pack.", file, p.Name)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
