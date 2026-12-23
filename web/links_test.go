package web_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A link to an app is dead on a phone if the app answers only on the server. One place
// knows which ones work, and every page has to ask it. See docs/decisions/0047-one-login.md.
func TestOnePlaceMakesLinksToApps(t *testing.T) {
	const rule, asks = "src/lib/router.ts", "src/lib/store.tsx"
	// An address with a part to fill in, this machine's name with a port, or the rule itself.
	makes := regexp.MustCompile("http://\\$\\{|http://[\"'`] ?\\+|location\\.host(name)?\\}?:|//\\$\\{location|\\bpageOf\\b")
	found := map[string]bool{}
	err := fs.WalkDir(os.DirFS("."), "src", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasPrefix(filepath.Ext(path), ".ts") {
			return err
		}
		text, err := os.ReadFile(path) //nolint:gosec // The test names the folder.
		if err != nil {
			return err
		}
		if one := makes.Find(text); one != nil {
			if found[path] = true; path != rule && path != asks {
				t.Errorf("%s has %q. Ask usePage() for the address of an app", path, one)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !found[rule] || !found[asks] {
		t.Errorf("the rule has moved, and this test looks for it in %s and %s", rule, asks)
	}
}
