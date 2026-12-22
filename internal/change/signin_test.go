package change_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/signin"
)

const imageToken = "ghp_made-up-image-token" //nolint:gosec // It is made up.

// signedIn returns the name and token in a settings folder for Docker, and "" if there are none.
func signedIn(folder, registry string) string {
	text, err := os.ReadFile(filepath.Join(folder, "config.json")) //nolint:gosec // The test made it.
	if err != nil {
		return ""
	}
	var settings struct {
		Auths map[string]struct{ Auth string }
	}
	_ = json.Unmarshal(text, &settings)
	login, _ := base64.StdEncoding.DecodeString(settings.Auths[registry].Auth)
	return string(login)
}

// Docker gets the sign-in through a file, and nothing that a person or a program
// can read later holds it.
func TestPrivateImage(t *testing.T) {
	const registry = "registry.example"
	for _, tt := range []struct {
		name string
		in   engine.SignIn
		// says is what Docker answers to the download.
		says          string
		result        history.Result
		say           string
		kept, touched bool
	}{
		{name: "typed for once", in: engine.SignIn{Way: engine.ByHand}, result: history.Worked, say: "Updated."},
		{name: "typed and kept", in: engine.SignIn{Way: engine.ByHand, Keep: true}, result: history.Worked, say: "Updated.", kept: true},
		{name: "the registry refuses it", in: engine.SignIn{Way: engine.ByHand, Keep: true}, says: "Error response from daemon: denied", result: history.Failed, say: "Either your access has ended, or the Example sign-in is wrong"},
		{name: "the registry says that there is no such image", in: engine.SignIn{Way: engine.ByHand}, says: "Error response from daemon: manifest unknown", result: history.Failed, say: "Either your access has ended, or the Example sign-in is wrong"},
		{name: "Docker's own sign-in doesn't open it", in: engine.SignIn{Way: engine.ByDocker}, says: "unauthorized", result: history.Failed, say: "run: docker login registry.example"},
		{name: "the network fails", in: engine.SignIn{Way: engine.ByHand}, says: "dial tcp: i/o timeout for " + imageToken, result: history.Failed, say: "i/o timeout for ***"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			own := signin.Folder(filepath.Join(t.TempDir(), "croft"))
			in := tt.in
			in.Registry, in.Name, in.Ended = registry, "Example sign-in", "your access has ended"
			if in.Way == engine.ByHand {
				in.Ask = "sign-in-example"
			}
			s := &stack{looks: []engine.Report{report(ok("films/answers"))}, own: own, typed: map[string]string{"sign-in-example.name": "me", "sign-in-example.token": imageToken}}
			u := updateOf(t.TempDir(), filepath.Join(t.TempDir(), "1", "1"))
			u.Steps[0].Image, u.Steps[0].SignIn = registry+"/films@sha256:new", &in
			s.again = func(context.Context) (change.Plan, error) { return change.Update(u, false), nil }
			pulled := false
			s.run = func(_ context.Context, args ...string) (string, error) {
				if args[0] != "image" {
					s.ran = append(s.ran, strings.Join(args, " "))
				}
				if !slices.Contains(args, "pull") {
					return "0", nil
				}
				pulled = true
				if by := args[0] == "--config"; by != (in.Way == engine.ByHand) {
					t.Errorf("Croft ran docker %q", args)
				} else if by && signedIn(args[1], registry) != "me:"+imageToken {
					t.Errorf("Docker would sign in with %q", signedIn(args[1], registry))
				}
				if tt.says != "" {
					return "", fmt.Errorf("docker said %q", tt.says)
				}
				return "", nil
			}
			out, entry, err := s.apply(t, t.Context())
			if err != nil || !pulled {
				t.Fatalf("the image wasn't downloaded: %+v, %v", out, err)
			}
			if out.Result != tt.result || !strings.Contains(out.Say, tt.say) {
				t.Errorf("got %s %q, want %s and %q", out.Result, out.Say, tt.result, tt.say)
			}
			if tt.result == history.Failed && len(s.ran) != 1 {
				t.Errorf("Croft went on without the image: %q", s.ran)
			}
			if own.Has(registry) != tt.kept {
				t.Errorf("Croft keeps the sign-in: %v, want %v", own.Has(registry), tt.kept)
			}
			if left, _ := filepath.Glob(filepath.Join(string(own), ".*")); len(left) > 0 {
				t.Errorf("%v is still there", left)
			}
			plan, _ := json.Marshal(change.Update(u, false))
			said := fmt.Sprintf("%+v %s %s %q %q %s %s", out, entry.Plan, entry.Say, s.told, s.ran, plan, u.Steps[0].Say()+u.Steps[0].Command())
			for _, secret := range []string{imageToken, base64.StdEncoding.EncodeToString([]byte("me:" + imageToken))} {
				if strings.Contains(said, secret) {
					t.Errorf("the token is in %s", said)
				}
			}
		})
	}
}

// Without the sign-in that the person typed, Croft doesn't even ask Docker.
func TestPrivateImageWithoutASignIn(t *testing.T) {
	s := &stack{looks: []engine.Report{report(ok("films/answers"))}, failAt: "pull", fail: errors.New("docker must not run")}
	u := updateOf(t.TempDir(), filepath.Join(t.TempDir(), "1", "1"))
	u.Steps[0].SignIn = &engine.SignIn{Registry: "registry.example", Name: "Example sign-in", Way: engine.ByHand, Ask: "sign-in-example"}
	s.again = func(context.Context) (change.Plan, error) { return change.Update(u, false), nil }
	out, _, err := s.apply(t, t.Context())
	if err != nil || out.Result != history.Failed || slices.ContainsFunc(s.ran, func(line string) bool { return strings.Contains(line, "pull") }) || !strings.Contains(out.Say, "doesn't have your Example sign-in any more") {
		t.Errorf("got %+v, %v after %q", out, err, s.ran)
	}
}
