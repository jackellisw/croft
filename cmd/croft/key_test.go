package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestKey(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	give := func(typed string, args ...string) (int, string) {
		in := filepath.Join(t.TempDir(), "in")
		if err := os.WriteFile(in, []byte(typed), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(in) //nolint:gosec // The test wrote it.
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		var out bytes.Buffer
		code := saveKey(args, f, &out, &out)
		return code, out.String()
	}
	for _, step := range []struct {
		typed, name string
		code        int
	}{
		{"hunter1\n", "films", 0}, {"hunter2", "shows", 0}, {" hunter3 \n", "films", 0},
		{"\n", "films", 2}, {"hunter4\n", "a b", 2}, {"hunter4\n", "$(reboot)", 2},
	} {
		code, said := give(step.typed, step.name)
		if code != step.code {
			t.Errorf("%q for %q: code %d, want %d", step.typed, step.name, code, step.code)
		}
		if strings.Contains(said, "hunter") {
			t.Errorf("it shows the key: %q", said)
		}
	}
	// loadKeys also checks that other users can't open the file.
	keys, err := loadKeys("")
	if want := map[string]string{"films": "hunter3", "shows": "hunter2"}; err != nil || !reflect.DeepEqual(keys, want) {
		t.Errorf("saved %v, %v, want %v", keys, err, want)
	}
	other := filepath.Join(t.TempDir(), "other.json")
	if code, said := give("hunter5\n", "--keys", other, "films"); code != 0 {
		t.Errorf("another file: %s", said)
	}
	if keys, err := loadKeys(other); err != nil || keys["films"] != "hunter5" {
		t.Errorf("another file: %v, %v", keys, err)
	}
}
