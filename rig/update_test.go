//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// The rig's registry holds one tag, and each test step gives it another image.
const rigImage = "127.0.0.1:15000/rig/radarr:latest"

// An update that breaks the app must leave no trace. One that works must stay,
// and must still be possible to undo later.
func TestUpdate(t *testing.T) {
	s := healthy(t)
	s.compose(t, "--profile", "registry", "up", "--detach", "registry")
	usual := s.image(t)
	eventually(t, "the registry to start", func() error {
		s.must(t, "docker", "tag", usual, rigImage)
		_, err := s.command("docker", "push", "--quiet", rigImage)
		return err
	})
	s.radarr = rigImage
	s.compose(t, "up", "--detach", "--no-deps", "radarr")
	s.works(t, "after the move to the rig's registry")
	old := s.image(t)

	// This version ruins Radarr's database and stops.
	s.release(t, `ENTRYPOINT ["sh", "-c", "echo ruined > /config/radarr.db; exit 1"]`)
	out, err := s.terminal(rigCroftPassword+"\n", "update", "--keys", s.keys, "rig-radarr")
	t.Logf("the broken update:\n%s", out)
	if err == nil || !strings.Contains(out, "Croft put back how it was.") {
		t.Fatalf("the broken update ended with %v", err)
	}
	if got := s.image(t); got != old {
		t.Errorf("Radarr runs %s, want the old image %s", got, old)
	}
	s.works(t, "after the broken update") // Radarr's folders and links are in its database.

	s.release(t, "LABEL rig=new")
	out, err = s.terminal(rigCroftPassword+"\n", "update", "--keys", s.keys, "rig-radarr")
	t.Logf("the good update:\n%s", out)
	if err != nil || !strings.Contains(out, "Updated.") {
		t.Fatalf("the good update ended with %v", err)
	}
	updated := s.image(t)
	if updated == old {
		t.Error("Radarr still runs the old image")
	}
	s.works(t, "after the good update")
	if out, err := s.terminal("", "update", "--keys", s.keys, "rig-radarr"); err != nil || !strings.Contains(out, "nothing newer") {
		t.Errorf("a second update: %v\n%s", err, out)
	}

	// What Radarr learns after the update goes away with it, as Croft says.
	radarr.must(t, "POST", "/tag", object{"label": "after"}, nil)
	out, err = s.terminal(rigCroftPassword+"\n", "undo", "--keys", s.keys)
	t.Logf("the undo:\n%s", out)
	if err != nil || !strings.Contains(out, "Undone.") {
		t.Fatalf("the undo ended with %v", err)
	}
	if got := s.image(t); got != old {
		t.Errorf("Radarr runs %s, want the old image %s", got, old)
	}
	s.works(t, "after the undo")
	var tags []object
	radarr.must(t, "GET", "/tag", nil, &tags)
	if len(tags) != 0 {
		t.Errorf("Radarr still has what it learned after the update: %v", tags)
	}

	// The same, there and back, on the page.
	p := s.opens(t)
	p.offers(t, "rig-radarr")
	p.does(t, "update", "rig-radarr")
	if got := s.image(t); got != updated {
		t.Errorf("Radarr runs %s after the page's update, want %s", got, updated)
	}
	p.does(t, "undo", "")
	if got := s.image(t); got != old {
		t.Errorf("Radarr runs %s after the page's undo, want %s", got, old)
	}
	s.works(t, "after the page's undo")
}

// offers fails the test if the page doesn't offer to update a container, and say what runs now.
// The rig's new version has the same number as the old one, so nothing names it.
func (p page) offers(t *testing.T, container string) {
	t.Helper()
	code, text := p.ask(t, "POST", "/api/updates", p.address, `{}`)
	var updates []struct {
		Container, From, To, Why string
		Newer                    bool
	}
	if err := json.Unmarshal([]byte(text), &updates); err != nil || code != 200 {
		t.Fatalf("the page's updates: %d %s", code, text)
	}
	for _, u := range updates {
		if u.Container == container && u.Newer && u.From != "" && u.To == "" && u.Why == "" {
			return
		}
	}
	t.Errorf("the page doesn't offer to update %s: %s", container, text)
}

// release puts a new version of Radarr behind the tag, and leaves the old one on this machine.
// flags are for the docker program that sends it to the registry.
func (s *stack) release(t *testing.T, change string, flags ...string) {
	t.Helper()
	old := s.image(t)
	cmd := exec.Command("docker", "build", "--quiet", "--tag", s.radarr, "-") //nolint:gosec,noctx // Only the tests choose the arguments.
	cmd.Stdin = strings.NewReader("FROM " + s.radarr + "\n" + change + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("docker build: %v\n%s", err, out)
	}
	s.must(t, "docker", append(flags, "push", "--quiet", s.radarr)...)
	s.must(t, "docker", "tag", old, s.radarr)
}

// image returns the ID of the image that Radarr's container runs.
func (s *stack) image(t *testing.T) string {
	t.Helper()
	out, err := s.command("docker", "inspect", "--format", "{{.Image}}", "rig-radarr")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

func (s *stack) works(t *testing.T, when string) {
	t.Helper()
	eventually(t, "everything to work "+when, func() error {
		if _, r, code := s.check(t); code != 0 || !strings.HasPrefix(r.says(), "Everything") {
			return errors.New(r.says())
		}
		return nil
	})
}
