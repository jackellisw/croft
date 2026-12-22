//go:build rig

package rig

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The second registry in the rig gives its images only to somebody with this name
// and token. The hash is of the token, made with bcrypt.
//
// https://distribution.github.io/distribution/about/configuration/#htpasswd
const (
	privateRegistry = "127.0.0.1:15001"
	privateImage    = privateRegistry + "/rig/radarr"
	imageToken      = "rig-only-image"                                               //nolint:gosec // It is no real secret.
	imageTokenHash  = "$2b$12$1w24rT4/HySey9XlubcRZ.eaE9qkswal7WeTtiMyCD76uF76/BldK" //nolint:gosec // The same.
)

// An app whose image isn't public gets updates too. Croft asks for the sign-in,
// and keeps it only if the person wants that. Radarr plays that app here, in a
// Croft whose pack for Radarr says so.
func TestPrivateImage(t *testing.T) {
	s := healthy(t)
	s.must(t, "go", "build", "-overlay", s.changedPack(t, "radarr", [2]string{
		`(?m)^  image: .*\n  version: .*\n  digest: .*$`,
		"  image: " + privateImage + "\n  version: latest\n" +
			"  sign_in: {name: rig sign-in, say: The rig has it., user: Rig name, token: Rig token, note: It opens only the rig., ended: the rig has ended it}",
	}), "-o", s.croft, "../cmd/croft")

	for _, folder := range []string{"config/registry", "signed-in"} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The registry runs as another user.
			t.Fatal(err)
		}
	}
	s.write(t, "config/registry/htpasswd", rigUser+":"+imageTokenHash+"\n")
	code := base64.StdEncoding.EncodeToString([]byte(rigUser + ":" + imageToken))
	s.write(t, "signed-in/config.json", fmt.Sprintf(`{"auths": {%q: {"auth": %q}}}`, privateRegistry, code))
	s.compose(t, "--profile", "registry", "up", "--detach", "private-registry")
	signedIn := []string{"--config", s.dir + "/signed-in"}
	usual := s.image(t)
	eventually(t, "the private registry to start", func() error {
		s.must(t, "docker", "tag", usual, privateImage+":latest")
		_, err := s.command("docker", append(signedIn, "push", "--quiet", privateImage+":latest")...)
		return err
	})
	if out, err := s.command("docker", "pull", privateImage+":latest"); err == nil {
		t.Fatalf("the registry gives its image to anybody:\n%s", out)
	}
	s.radarr = privateImage + ":latest"
	s.compose(t, "up", "--detach", "--no-deps", "radarr")
	s.works(t, "after the move to the private registry")
	old := s.image(t)
	s.release(t, "LABEL rig=private", signedIn...)

	// update types these lines in a terminal, and returns what Croft says after its
	// first question. What stands before that is the terminal, which repeats them.
	update := func(typed ...string) (string, error) {
		out, err := s.terminal(strings.Join(typed, "\n")+"\n", "update", "--keys", s.keys, "rig-radarr")
		if _, after, asked := strings.Cut(out, "Croft needs your rig sign-in first"); asked {
			out = after
		}
		t.Logf("croft update:\n%s", out)
		if strings.Contains(out, imageToken) || strings.Contains(out, code) {
			t.Error("Croft shows the token")
		}
		return out, err
	}

	out, err := update(rigUser, "wrong", "")
	if want := privateRegistry + " didn't give Croft the image. Either the rig has ended it, or the rig sign-in is wrong or can't open this image"; err == nil || !strings.Contains(out, want) {
		t.Errorf("with a wrong token, Croft doesn't say %q: %v", want, err)
	}
	if got := s.image(t); got != old {
		t.Errorf("Radarr runs %s after a wrong token, want %s", got, old)
	}
	s.leftBehind(t, code)

	if out, err = update(rigUser, imageToken, "", rigCroftPassword); err != nil || !strings.Contains(out, "Updated.") {
		t.Fatalf("with the right token: %v", err)
	}
	updated := s.image(t)
	if updated == old {
		t.Error("Radarr still runs the old image")
	}
	s.works(t, "after the update")
	s.leftBehind(t, code)

	// The old image is still on this machine, so nobody has to sign in for this.
	if out, err := s.terminal(rigCroftPassword+"\n", "undo", "--keys", s.keys); err != nil || !strings.Contains(out, "Undone.") {
		t.Fatalf("croft undo: %v\n%s", err, out)
	}
	if got := s.image(t); got != old {
		t.Errorf("Radarr runs %s after the undo, want %s", got, old)
	}

	if out, err = update(rigUser, imageToken, "yes", rigCroftPassword); err != nil || !strings.Contains(out, "Updated.") {
		t.Fatalf("with a token to keep: %v", err)
	}
	kept := s.dir + "/home/croft/docker/config.json"
	if about, err := os.Stat(kept); err != nil || about.Mode().Perm() != 0o600 {
		t.Errorf("the kept sign-in: %v, %v", about, err)
	}
	s.leftBehind(t, code, kept)
	s.release(t, "LABEL rig=later", signedIn...)
	if out, err = update(rigCroftPassword); err != nil || !strings.Contains(out, "Updated.") {
		t.Fatalf("with the sign-in that Croft kept: %v", err)
	}
	s.leftBehind(t, code, kept)
	s.works(t, "after the last update")
}

// leftBehind fails the test if Croft has the token in any of its files but these.
func (s *stack) leftBehind(t *testing.T, code string, but ...string) {
	t.Helper()
	// Some of the files belong to an app. grep fails if it finds nothing, and then it says nothing.
	found, _ := s.command("sudo", "-n", "grep", "--recursive", "--files-with-matches", "--fixed-strings", "-e", imageToken, "-e", code, s.dir+"/home")
	if got, want := strings.TrimSpace(found), strings.Join(but, "\n"); got != want {
		t.Errorf("the token is in %q, want %q", got, want)
	}
	if left, err := filepath.Glob(s.dir + "/home/croft/.sign-in-*"); err != nil || len(left) > 0 {
		t.Errorf("Croft left %q, %v", left, err)
	}
}
