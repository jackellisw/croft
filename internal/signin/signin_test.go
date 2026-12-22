package signin_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/signin"
)

const token = "ghp_made-up-token-1234" //nolint:gosec // It is made up.

var login = signin.Login{Registry: "registry.example", Name: "me", Token: token}

func TestRegistry(t *testing.T) {
	for image, want := range map[string]string{
		"films": "docker.io", "example/films:1": "docker.io", "registry.example/a/films:latest": "registry.example",
		"127.0.0.1:5000/films@sha256:0": "127.0.0.1:5000", "localhost/films": "localhost",
	} {
		if got := signin.Registry(image); got != want {
			t.Errorf("%s comes from %s, want %s", image, got, want)
		}
	}
}

func TestInDocker(t *testing.T) {
	for _, tt := range []struct {
		name, settings, registry string
		want                     bool
	}{
		{"a login in the file", `{"auths":{"registry.example":{"auth":"c2VjcmV0"}}}`, "registry.example", true},
		{"a login in the system's key store", `{"auths":{"registry.example":{}},"credsStore":"secretservice"}`, "registry.example", true},
		{"a login that a helper has", `{"credHelpers":{"registry.example":"example"}}`, "registry.example", true},
		{"an address in place of a name", `{"auths":{"https://registry.example":{}}}`, "registry.example", true},
		{"another registry", `{"auths":{"other.example":{"auth":"c2VjcmV0"}}}`, "registry.example", false},
		{"a key store without a login", `{"credsStore":"secretservice"}`, "registry.example", false},
		{"Docker's own registry", `{"auths":{"https://index.docker.io/v1/":{}}}`, "docker.io", true},
		{"half a file", `{"auths":{"registry.example"`, "registry.example", false},
		{"no file", "", "registry.example", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			folder := t.TempDir()
			t.Setenv("DOCKER_CONFIG", folder)
			if tt.settings != "" {
				if err := os.WriteFile(filepath.Join(folder, "config.json"), []byte(tt.settings), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := signin.InDocker(tt.registry); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// private makes sure that only its owner can read a folder and the settings in it.
func private(t *testing.T, folder string) string {
	t.Helper()
	file := filepath.Join(folder, "config.json")
	for path, want := range map[string]os.FileMode{folder: 0o700, file: 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
	text, err := os.ReadFile(file) //nolint:gosec // The test made it.
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestOnce(t *testing.T) {
	own := signin.Folder(filepath.Join(t.TempDir(), "croft"))
	folder, remove, err := own.Once(login)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Auths map[string]struct{ Auth string }
	}
	if err := json.Unmarshal([]byte(private(t, folder)), &settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := base64.StdEncoding.DecodeString(settings.Auths["registry.example"].Auth); string(got) != "me:"+token {
		t.Errorf("Docker would sign in with %q", got)
	}
	if err := remove(); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(string(own)); len(left) > 0 {
		t.Errorf("%v is left", left)
	}
	if own.Has("registry.example") {
		t.Error("Croft kept a login that nobody asked it to keep")
	}
}

func TestKeep(t *testing.T) {
	own := signin.Folder(filepath.Join(t.TempDir(), "croft"))
	old := signin.Login{Registry: "registry.example", Name: "me", Token: "the-old-one"}
	other := signin.Login{Registry: "other.example", Name: "you", Token: "another"}
	for _, l := range []signin.Login{old, other, login} {
		if err := own.Keep(l); err != nil {
			t.Fatal(err)
		}
	}
	text := private(t, own.Kept())
	if !own.Has("registry.example") || !own.Has("other.example") || own.Has("third.example") {
		t.Errorf("Croft keeps the wrong logins: %s", text)
	}
	if strings.Contains(text, base64.StdEncoding.EncodeToString([]byte("me:the-old-one"))) {
		t.Error("the old login is still there")
	}
}

// A Croft that was killed can't delete anything. The next one does it.
func TestSweep(t *testing.T) {
	own := signin.Folder(t.TempDir())
	folder, _, err := own.Once(login)
	if err != nil {
		t.Fatal(err)
	}
	if err := own.Sweep(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder); err != nil {
		t.Error("Croft deleted a login that can still be in use")
	}
	before := time.Now().Add(-time.Hour)
	if err := os.Chtimes(folder, before, before); err != nil {
		t.Fatal(err)
	}
	if err := own.Sweep(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder); err == nil {
		t.Error("a login from a Croft that was cut off is still there")
	}
}

func TestHide(t *testing.T) {
	code := base64.StdEncoding.EncodeToString([]byte("me:" + token))
	got := login.Hide("denied for " + token + " and " + code + ", said the registry")
	if strings.Contains(got, token) || strings.Contains(got, code) || !strings.HasPrefix(got, "denied for ***") {
		t.Errorf("got %q", got)
	}
}
