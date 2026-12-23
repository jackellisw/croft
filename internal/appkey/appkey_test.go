package appkey_test

import (
	"database/sql"
	"maps"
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
	write(filepath.Join(root, "b.xml"), `<?xml version="1.0"?><Settings Other="no"><Part Token="no"/></Settings>`, 0o600)
	write(filepath.Join(root, "c.xml"), `<?xml version="1.0"?><Settings Other="no" Token="right"/>`, 0o600)
	write(filepath.Join(root, "a.json"), `{"main":{"apiKey":"right"},"number":5}`, 0o600)
	write(filepath.Join(root, "a.ini"), "[other]\napi_key = no\n[misc]\n# api_key = no\napi_key = \"right\"\nWebUI\\Key=right\n", 0o600)
	write(filepath.Join(root, "a.txt"), "right\n", 0o600)
	write(filepath.Join(root, "b.txt"), "\n", 0o600)
	write(filepath.Join(root, "a.yaml"), "other:\n  apikey: no\nauth:\n  apikey: 1234e5\n  type: null\n  quoted: '0012'\nwords: [--one, \"2\"]\n", 0o600)
	write(filepath.Join(root, "a.env"), "# API_KEY=no\nMY_API_KEY=no\nAPI_KEY = no\nAPI_KEY=\nAPI_KEY=right\nWORDS='a = b'\nHALF=\"a\nNONE=\n", 0o600)
	write(filepath.Join(root, "bad.yaml"), "auth: [\n", 0o600)
	write(filepath.Join(root, "empty.yaml"), "", 0o600)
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
		{"xml with the key in an attribute", "c.xml", pack.KeySource{Format: "xml", At: "Settings/@Token"}, "right", appkey.Found},
		{"xml without the attribute", "b.xml", pack.KeySource{Format: "xml", At: "Settings/@Token"}, "", appkey.Missing},
		{"json", "a.json", pack.KeySource{Format: "json", At: "main.apiKey"}, "right", appkey.Found},
		{"json without the key", "a.json", pack.KeySource{Format: "json", At: "main.other.key"}, "", appkey.Missing},
		{"json with a number", "a.json", pack.KeySource{Format: "json", At: "number"}, "", appkey.Missing},
		{"ini", "a.ini", pack.KeySource{Format: "ini", At: "misc/api_key"}, "right", appkey.Found},
		{"ini with a backslash", "a.ini", pack.KeySource{Format: "ini", At: `misc/WebUI\Key`}, "right", appkey.Found},
		{"a whole file", "a.txt", pack.KeySource{Format: "text"}, "right", appkey.Found},
		{"an empty file", "b.txt", pack.KeySource{Format: "text"}, "", appkey.Missing},
		{"env", "a.env", pack.KeySource{Format: "env", At: "API_KEY"}, "right", appkey.Found},
		{"env with quotes", "a.env", pack.KeySource{Format: "env", At: "WORDS"}, "a = b", appkey.Found},
		{"env with one quote", "a.env", pack.KeySource{Format: "env", At: "HALF"}, `"a`, appkey.Found},
		{"env with nothing there", "a.env", pack.KeySource{Format: "env", At: "NONE"}, "", appkey.Missing},
		{"env without the name", "a.env", pack.KeySource{Format: "env", At: "KEY"}, "", appkey.Missing},
		{"yaml with a key that looks like a number", "a.yaml", pack.KeySource{Format: "yaml", At: "auth.apikey"}, "1234e5", appkey.Found},
		{"yaml with quotes", "a.yaml", pack.KeySource{Format: "yaml", At: "auth.quoted"}, "0012", appkey.Found},
		{"yaml with a list", "a.yaml", pack.KeySource{Format: "yaml", At: "words"}, "--one 2", appkey.Found},
		{"yaml without the key", "a.yaml", pack.KeySource{Format: "yaml", At: "auth.other.key"}, "", appkey.Missing},
		{"yaml with nothing there", "a.yaml", pack.KeySource{Format: "yaml", At: "auth.type"}, "", appkey.Missing},
		{"yaml with more than a text", "a.yaml", pack.KeySource{Format: "yaml", At: "auth"}, "", appkey.Missing},
		{"half a yaml file", "bad.yaml", pack.KeySource{Format: "yaml", At: "auth.apikey"}, "", appkey.Failed},
		{"an empty yaml file", "empty.yaml", pack.KeySource{Format: "yaml", At: "auth.apikey"}, "", appkey.Missing},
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

// An app can keep its newest values in a second file, and leave them there for
// as long as it runs. Reading them must leave nothing behind either.
func TestReadSQLiteInUse(t *testing.T) {
	root := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(root, "db.sqlite")+"?_pragma=journal_mode(wal)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	set := func(statement string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	source := pack.KeySource{Format: "sqlite", Table: "config", Where: map[string]string{"name": "login"}, At: "value", Inside: "api.key"}
	expect := func(when, want string, wantState appkey.State) {
		t.Helper()
		before := contents(t, root)
		key, state := appkey.Read(t.Context(), root, "db.sqlite", source, 3*time.Second)
		if key != want || state != wantState {
			t.Errorf("%s: got %q, %s, want %q, %s", when, key, state, want, wantState)
		}
		if after := contents(t, root); !maps.Equal(before, after) {
			t.Errorf("%s: reading changed the files beside the database", when)
		}
	}

	set("CREATE TABLE config (name TEXT, value TEXT)")
	expect("no row", "", appkey.Missing)
	set(`INSERT INTO config VALUES ('login', '{"api":{"key":"right"}}')`)
	expect("the app has just written it", "right", appkey.Found)
	set(`UPDATE config SET value = '{"api":{"key":"new"}}'`)
	expect("the app has changed it", "new", appkey.Found)
	set("PRAGMA wal_checkpoint(TRUNCATE)")
	expect("the second file is empty", "new", appkey.Found)
	set(`UPDATE config SET value = '{"other":1}'`)
	expect("no such name inside", "", appkey.Missing)
	set("UPDATE config SET value = 'half'")
	expect("not JSON", "", appkey.Failed)
	set(`UPDATE config SET value = '{"api":{"key":"last"}}'`)

	// A database that was copied, or whose app was killed, has no third file.
	for _, name := range []string{"db.sqlite", "db.sqlite-wal"} {
		data, err := os.ReadFile(filepath.Join(root, name)) //nolint:gosec // The test made this file.
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "copy-"+name), data, 0o600); err != nil { //nolint:gosec // The test chooses the name.
			t.Fatal(err)
		}
	}
	if key, state := appkey.Read(t.Context(), root, "copy-db.sqlite", source, 3*time.Second); key != "new" || state != appkey.Found {
		t.Errorf("without the third file: got %q, %s, want what is in the database itself", key, state)
	}
}

func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	all := map[string]string{}
	for _, name := range names(t, dir) {
		data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // The test made this folder.
		if err != nil {
			t.Fatal(err)
		}
		all[name] = string(data)
	}
	return all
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
