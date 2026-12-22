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

// The page shows these texts as they are, so each has to be there and be short.
func TestShortTexts(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range all {
		if p.What == "" {
			t.Errorf("%s doesn't say what it is", p.ID)
		}
		for _, k := range p.Checks {
			texts := [][2]string{{k.Broken, k.Short.Broken}}
			if k.Empty != nil && k.Empty.Status != pack.Skipped {
				texts = append(texts, [2]string{k.Empty.Say, k.Short.Empty})
			}
			for _, text := range texts {
				long, short := text[0], text[1]
				// What an app says itself can have any length.
				if short == "" && !strings.Contains(long, "{") && len(strings.Fields(long)) > 8 {
					t.Errorf("%s/%s needs a short text for %q", p.ID, k.ID, long)
				}
			}
			if n := k.Note; n != nil && !n.Minor && k.Short.Note == "" {
				t.Errorf("%s/%s needs a short text for its notes", p.ID, k.ID)
			}
		}
		if _, ok := p.KeyedCall(); !ok && p.API != nil && p.API.Header != "" {
			t.Errorf("%s has no call that shows whether a key works", p.ID)
		}
	}
}

// An answer has the name of its question, so two packs can't use the same one.
func TestEachQuestionHasItsOwnName(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	of := map[pack.Ask]string{}
	for _, p := range all {
		if p.Run == nil {
			continue
		}
		for _, q := range p.Run.Asks {
			if of[q.Ask] != "" {
				t.Errorf("%s and %s both ask %q", of[q.Ask], p.ID, q.Ask)
			}
			of[q.Ask] = p.ID
		}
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
