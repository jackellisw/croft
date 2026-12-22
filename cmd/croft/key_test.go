package main

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const lockedPack = `
format: 1
id: locked
name: Locked
job: media-server
recognise: {images: [test/locked]}
run: {ports: {web: PORT}}
api: {port: web, header: X-Key, value: "{key}", ask: Copy the key.}
calls:
  films: {get: /films, effect: none}
checks:
  - {id: answers, call: films, must: {at: id, exists: true}, ok: It answers., broken: It doesn't.}
`

// The page saves a key in the same place as the command, but only if the app takes it.
func TestKeyFromThePage(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != "hunter1" {
			w.WriteHeader(http.StatusUnauthorized)
		}
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(app.Close)
	_, port, _ := net.SplitHostPort(app.Listener.Addr().String())
	locked, err := pack.Parse([]byte(strings.Replace(lockedPack, "PORT", port, 1)))
	if err != nil {
		t.Fatal(err)
	}
	const container = `{"Id":"films","Name":"/films","State":{"Running":true},"Config":{"Image":"test/locked"},"NetworkSettings":{"Networks":{"media":{"IPAddress":"127.0.0.1"}}}}`
	cfg := engine.Config{Packs: []pack.Pack{locked}, Docker: serveContainers(t, container), HostMounts: func() ([]mounts.Entry, error) { return nil, nil }}

	file := filepath.Join(t.TempDir(), "croft", "keys.json")
	if err := keepKey(t.Context(), cfg, file, "films", "hunter2"); err == nil || strings.Contains(err.Error(), "hunter") {
		t.Errorf("a wrong key: %v", err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Error("it saved a wrong key")
	}
	if err := keepKey(t.Context(), cfg, file, "films", "hunter1"); err != nil {
		t.Fatal(err)
	}
	if keys, err := loadKeys(file); err != nil || keys["films"] != "hunter1" {
		t.Errorf("saved %v, %v", keys, err)
	}
}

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
