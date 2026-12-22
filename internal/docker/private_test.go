package docker_test

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
)

// pretend puts a program in the place of docker. It keeps what it was asked.
func pretend(t *testing.T, script string) (asked func() string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\necho \"$*\" > '"+dir+"/asked'\n"+script), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return func() string {
		text, err := os.ReadFile(filepath.Join(dir, "asked")) //nolint:gosec // The test made it.
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(text))
	}
}

func manifest(arch, digest, config string) string {
	return `{"Ref":"x","Descriptor":{"digest":"` + digest + `","platform":{"architecture":"` + arch + `","os":"linux"}},"OCIManifest":{"config":{"digest":"` + config + `"}}}`
}

func TestPrivate(t *testing.T) {
	mine := manifest(runtime.GOARCH, "sha256:mine", "sha256:settings")
	for name, said := range map[string]string{
		"a list":    "[" + manifest("other", "sha256:other", "sha256:x") + "," + mine + "]",
		"one image": mine,
	} {
		t.Run(name, func(t *testing.T) {
			asked := pretend(t, "cat <<'E'\n"+said+"\nE\n")
			got, err := docker.Private(t.Context(), "/keys/docker", "example.org/a/b:latest")
			if err != nil || got != (docker.Remote{Digest: "sha256:mine", Config: "sha256:settings"}) {
				t.Errorf("got %+v, %v", got, err)
			}
			if want := "--config /keys/docker manifest inspect --verbose example.org/a/b:latest"; asked() != want {
				t.Errorf("ran docker %s, want %s", asked(), want)
			}
		})
	}
	t.Run("the person's own settings", func(t *testing.T) {
		asked := pretend(t, "echo '"+mine+"'\n")
		if _, err := docker.Private(t.Context(), "", "localhost:5001/a:1"); err != nil {
			t.Fatal(err)
		}
		if want := "manifest inspect --verbose --insecure localhost:5001/a:1"; asked() != want {
			t.Errorf("ran docker %s, want %s", asked(), want)
		}
	})
	for name, script := range map[string]string{
		"denied":             "echo 'denied: denied' >&2; exit 1\n",
		"processor":          "echo '[" + manifest("other", "sha256:other", "sha256:x") + "]'\n",
		"doesn't understand": "echo hello\n",
	} {
		t.Run(name, func(t *testing.T) {
			pretend(t, script)
			if _, err := docker.Private(t.Context(), "", "example.org/a:1"); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("got %v", err)
			}
		})
	}
	t.Run("not an image", func(t *testing.T) {
		asked := pretend(t, "")
		if _, err := docker.Private(t.Context(), "", "--help"); err == nil || asked() != "" {
			t.Errorf("got %v and asked %q", err, asked())
		}
	})
}

// Docker names an image by its settings, or by its digest if containerd keeps it.
func TestIs(t *testing.T) {
	const index = `"Descriptor":{"mediaType":"application/vnd.oci.image.index.v1+json"}`
	tests := map[string]struct {
		body    string
		is, bad bool
	}{
		"the same settings":        {`{"Id":"sha256:settings"}`, true, false},
		"other settings":           {`{"Id":"sha256:1f","RepoDigests":["example.org/a@sha256:list"]}`, false, false},
		"the same digest":          {`{"Id":"sha256:mine",` + index + `}`, true, false},
		"downloaded by its digest": {`{"Id":"sha256:1f","RepoDigests":["example.org/a@sha256:mine"]}`, true, false},
		"part of a list":           {`{"Id":"sha256:1f",` + index + `,"Manifests":[{"ID":"sha256:other"},{"ID":"sha256:mine"}]}`, true, false},
		"not part of the list":     {`{"Id":"sha256:1f",` + index + `,"Manifests":[{"ID":"sha256:other"}]}`, false, false},
		"a list without its parts": {`{"Id":"sha256:1f",` + index + `}`, false, true},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("GET /images/sha256:1f/json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(tt.body)) })
			is, err := docker.New(serve(t, mux)).Is(t.Context(), "sha256:1f", docker.Remote{Digest: "sha256:mine", Config: "sha256:settings"})
			if is != tt.is || (err != nil) != tt.bad {
				t.Errorf("got %v, %v", is, err)
			}
		})
	}
}
