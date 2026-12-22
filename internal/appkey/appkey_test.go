package appkey_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/helper"
	"github.com/jackellisw/croft/internal/pack"
)

// The test program stands in for Croft when Read starts a second copy of it.
func TestMain(m *testing.M) {
	if helped, err := helper.Serve(os.Args[1:], os.Stdout, appkey.Commands); err != nil {
		os.Exit(1)
	} else if helped {
		return
	}
	os.Exit(m.Run())
}

func TestRead(t *testing.T) {
	outside := t.TempDir()
	root := t.TempDir()
	write := func(path, text string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(outside, "secret.json"), `{"key":"stolen"}`, 0o600)
	write(filepath.Join(root, "a.xml"), "\xef\xbb\xbf<Config>\n  <Other><ApiKey>no</ApiKey></Other>\n  <ApiKey>right</ApiKey>\n</Config>", 0o600)
	write(filepath.Join(root, "a.json"), `{"main":{"apiKey":"right"},"number":5}`, 0o600)
	write(filepath.Join(root, "a.ini"), "[other]\napi_key = no\n[misc]\n# api_key = no\napi_key = \"right\"\nWebUI\\Key=right\n", 0o600)
	write(filepath.Join(root, "bad.json"), `{"main":`, 0o600)
	write(filepath.Join(root, "locked.json"), `{"main":{"apiKey":"right"}}`, 0)
	write(filepath.Join(root, "lines.json"), `{"main":{"apiKey":"right\nX-Other: header"}}`, 0o600)
	if err := os.Symlink(filepath.Join(outside, "secret.json"), filepath.Join(root, "link.json")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(root, "pipe.json"), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, file string
		source     pack.KeySource
		want       string
		state      appkey.State
	}{
		{"xml", "a.xml", pack.KeySource{Format: "xml", At: "Config/ApiKey"}, "right", appkey.Found},
		{"xml without the key", "a.xml", pack.KeySource{Format: "xml", At: "Config/Key"}, "", appkey.Missing},
		{"json", "a.json", pack.KeySource{Format: "json", At: "main.apiKey"}, "right", appkey.Found},
		{"json without the key", "a.json", pack.KeySource{Format: "json", At: "main.other.key"}, "", appkey.Missing},
		{"json with a number", "a.json", pack.KeySource{Format: "json", At: "number"}, "", appkey.Missing},
		{"ini", "a.ini", pack.KeySource{Format: "ini", At: "misc/api_key"}, "right", appkey.Found},
		{"ini with a backslash", "a.ini", pack.KeySource{Format: "ini", At: `misc/WebUI\Key`}, "right", appkey.Found},
		{"half a file", "bad.json", pack.KeySource{Format: "json", At: "main.apiKey"}, "", appkey.Failed},
		{"no file", "gone.json", pack.KeySource{Format: "json", At: "main.apiKey"}, "", appkey.Missing},
		{"a file Croft may not read", "locked.json", pack.KeySource{Format: "json", At: "main.apiKey"}, "", appkey.Denied},
		{"a key that would add a header", "lines.json", pack.KeySource{Format: "json", At: "main.apiKey"}, "", appkey.Failed},
		{"a link out of the folder", "link.json", pack.KeySource{Format: "json", At: "key"}, "", appkey.Failed},
		{"a path out of the folder", "../" + filepath.Base(outside) + "/secret.json", pack.KeySource{Format: "json", At: "key"}, "", appkey.Failed},
		{"a file that never answers", "pipe.json", pack.KeySource{Format: "json", At: "key"}, "", appkey.Failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.state == appkey.Denied && os.Getuid() == 0 {
				t.Skip("nothing is locked for root")
			}
			key, state := appkey.Read(t.Context(), root, tt.file, tt.source, 3*time.Second)
			if key != tt.want || state != tt.state {
				t.Errorf("got %q, %s, want %q, %s", key, state, tt.want, tt.state)
			}
		})
	}
}

// The app has its database open, and reading it must leave nothing behind.
func TestReadSQLiteLeavesNoTrace(t *testing.T) {
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE "Config Items" (Name TEXT, Value TEXT);
		INSERT INTO "Config Items" VALUES ('other', 'no'), ('api.key', 'right')`); err != nil {
		t.Fatal(err)
	}
	before := names(t, root)
	source := pack.KeySource{Format: "sqlite", Table: "Config Items", Where: map[string]string{"Name": "api.key"}, At: "Value"}
	if key, state := appkey.Read(t.Context(), root, "db.sqlite", source, 3*time.Second); key != "right" || state != appkey.Found {
		t.Errorf("got %q, %s", key, state)
	}
	source.Where["Name"] = "gone"
	if _, state := appkey.Read(t.Context(), root, "db.sqlite", source, 3*time.Second); state != appkey.Missing {
		t.Errorf("a missing row gives %s", state)
	}
	source.Table = `x" UNION SELECT 1 --`
	if _, state := appkey.Read(t.Context(), root, "db.sqlite", source, 3*time.Second); state != appkey.Failed {
		t.Errorf("a missing table gives %s", state)
	}
	if after := names(t, root); !slices.Equal(before, after) {
		t.Errorf("files were %q, and now they are %q", before, after)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, e := range entries {
		found = append(found, e.Name())
	}
	return found
}
