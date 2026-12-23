// Package signin lets Docker download an image that not everybody can have.
//
// A person's own Docker settings stay as they are. Croft gives Docker a sign-in
// through a settings folder of its own, and never as part of a command, because
// every user of this machine can read the commands that run.
package signin

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A Login opens one registry.
type Login struct{ Registry, Name, Token string }

// Hide takes the login out of a text, in every form that Docker could repeat.
func (l Login) Hide(text string) string {
	for _, secret := range []string{l.code(), l.Token} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}

// code is how Docker writes a login in its settings.
func (l Login) code() string {
	return base64.StdEncoding.EncodeToString([]byte(l.Name + ":" + l.Token))
}

// hub is Docker's own registry, which an image without a registry comes from.
const hub = "docker.io"

// Registry returns the registry that an image comes from.
// https://github.com/distribution/reference/blob/v0.6.0/normalize.go
func Registry(image string) string {
	host, _, found := strings.Cut(image, "/")
	if !found || !strings.ContainsAny(host, ".:") && host != "localhost" {
		return hub
	}
	return host
}

// names are the names that a registry can have in Docker's settings.
func names(registry string) []string {
	if registry == hub {
		return []string{"https://index.docker.io/v1/", "index.docker.io", hub}
	}
	return []string{registry, "https://" + registry}
}

// nothing takes the place of a value that Croft doesn't want to know.
type nothing struct{}

// UnmarshalJSON implements json.Unmarshaler.
func (nothing) UnmarshalJSON([]byte) error { return nil }

// InDocker reports whether this person's Docker is signed in to a registry. It
// looks only at the names, and keeps nothing else of what it reads.
// https://docs.docker.com/reference/cli/docker/login/#credential-stores
func InDocker(registry string) bool {
	folder := os.Getenv("DOCKER_CONFIG")
	if folder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		folder = filepath.Join(home, ".docker")
	}
	return listed(filepath.Join(folder, "config.json"), registry)
}

func listed(file, registry string) bool {
	text, err := os.ReadFile(file) //nolint:gosec // It is Docker's settings file, or Croft's own.
	if err != nil {
		return false
	}
	var settings struct {
		Auths       map[string]nothing `json:"auths"`
		CredHelpers map[string]nothing `json:"credHelpers"`
	}
	if json.Unmarshal(text, &settings) != nil {
		return false
	}
	return slices.ContainsFunc(names(registry), func(name string) bool {
		_, one := settings.Auths[name]
		_, two := settings.CredHelpers[name]
		return one || two
	})
}

// A Folder is where Croft keeps its own keys. Only its owner can look inside.
type Folder string

// Kept is the folder with the settings for Docker that hold what a person chose
// to keep.
func (f Folder) Kept() string { return filepath.Join(string(f), "docker") }

// Has reports whether a person chose to keep a login for a registry.
func (f Folder) Has(registry string) bool {
	return listed(filepath.Join(f.Kept(), "config.json"), registry)
}

const once = ".sign-in-"

// Once writes settings for Docker that hold only this login, or none if it is
// empty. remove deletes them.
func (f Folder) Once(l Login) (folder string, remove func() error, err error) {
	if err := f.Sweep(); err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(string(f), 0o700); err != nil {
		return "", nil, err
	}
	if folder, err = os.MkdirTemp(string(f), once+"*"); err != nil { // Only its owner can open it.
		return "", nil, err
	}
	remove = func() error { return os.RemoveAll(folder) }
	auths := map[string]any{}
	if l != (Login{}) {
		auths[l.Registry] = map[string]string{"auth": l.code()}
	}
	if err := write(folder, auths); err != nil {
		return "", nil, errors.Join(err, remove())
	}
	return folder, remove, nil
}

// Keep saves a login for later. It replaces the one that is there for the same
// registry, and leaves the others.
func (f Folder) Keep(l Login) error {
	if err := os.MkdirAll(f.Kept(), 0o700); err != nil {
		return err
	}
	var there struct {
		Auths map[string]any `json:"auths"`
	}
	text, err := os.ReadFile(filepath.Join(f.Kept(), "config.json"))
	if err == nil {
		err = json.Unmarshal(text, &there)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New("croft can't read " + filepath.Join(f.Kept(), "config.json"))
	}
	if there.Auths == nil {
		there.Auths = map[string]any{}
	}
	there.Auths[l.Registry] = map[string]string{"auth": l.code()}
	return write(f.Kept(), there.Auths)
}

// Sweep deletes what is left from a Croft that was cut off. Docker reads its
// settings as soon as it starts, so nothing older than a few minutes is in use.
func (f Folder) Sweep() error {
	left, err := filepath.Glob(filepath.Join(string(f), once+"*"))
	if err != nil {
		return err
	}
	for _, folder := range left {
		if info, err := os.Lstat(folder); err == nil && time.Since(info.ModTime()) > 5*time.Minute {
			if err := os.RemoveAll(folder); err != nil {
				return err
			}
		}
	}
	return nil
}

// write replaces the settings in a folder at once, so a crash can't leave half of them.
func write(folder string, auths map[string]any) error {
	text, err := json.MarshalIndent(map[string]any{"auths": auths}, "", "  ")
	if err != nil {
		return err
	}
	draft, err := os.CreateTemp(folder, ".config-*") // Only its owner can open it.
	if err != nil {
		return err
	}
	_, err = draft.Write(append(text, '\n'))
	if err = errors.Join(err, draft.Close()); err == nil {
		err = os.Rename(draft.Name(), filepath.Join(folder, "config.json"))
	}
	if err != nil {
		return errors.Join(err, os.Remove(draft.Name()))
	}
	return nil
}
