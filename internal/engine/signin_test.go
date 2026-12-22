package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/signin"
)

const (
	privatePack = `
format: 1
id: secretive
name: Secretive
job: subtitles
recognise: {images: ["private/app"]}
run:
  image: registry.example/private/app
  version: latest
  sign_in:
    name: Example sign-in
    say: Only members can have it.
    user: Example name
    token: Example token
    note: The token opens everything.
    ended: your membership has ended
  ports: {web: 80}
api: {port: web}
checks:
  - {id: answers, listens: true, ok: It answers., broken: It isn't answering.}
`
	privateImage = "registry.example/private/app:latest"
	typedToken   = "made-up-token" //nolint:gosec // It is made up.
)

func typedSignIn(keep string) map[string]string {
	return map[string]string{"sign-in-secretive.name": "someone", "sign-in-secretive.token": typedToken, "sign-in-secretive.keep": keep}
}

func TestSignIns(t *testing.T) {
	p := parse(t, privatePack)
	kept := signin.Folder(t.TempDir())
	if err := kept.Keep(signin.Login{Registry: "registry.example", Name: "someone", Token: typedToken}); err != nil {
		t.Fatal(err)
	}
	none := signin.Folder(t.TempDir())
	for _, tt := range []struct {
		name string
		all  engine.SignIns
		way  engine.Way
		// say is in the words for a person, and command in what Croft runs.
		say, command string
	}{
		{"typed for once", engine.SignIns{Folder: kept, Typed: typedSignIn("")}, engine.ByHand, "deletes that file right after", "docker --config 'a new folder with your Example sign-in' pull"},
		{"typed and kept", engine.SignIns{Folder: none, Typed: typedSignIn("yes")}, engine.ByHand, "keeps it for updates in " + none.Kept(), "docker --config 'a new folder with your Example sign-in' pull"},
		{"kept before", engine.SignIns{Folder: kept}, engine.ByCroft, "that it keeps in " + kept.Kept(), "docker --config " + kept.Kept() + " pull"},
		{"in Docker", engine.SignIns{Folder: none, InDocker: func(r string) bool { return r == "registry.example" }}, engine.ByDocker, "Docker on this machine is signed in to registry.example already", "docker pull"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in, err := tt.all.For(p, privateImage)
			if err != nil || in == nil || in.Way != tt.way {
				t.Fatalf("got %+v, %v", in, err)
			}
			step := engine.Step{Do: engine.Pull, Image: privateImage, SignIn: in}
			if !strings.Contains(step.Say(), tt.say) || !strings.HasPrefix(step.Command(), tt.command) {
				t.Errorf("says %q and runs %q", step.Say(), step.Command())
			}
			text, err := json.Marshal(step)
			if err != nil {
				t.Fatal(err)
			}
			if all := string(text) + step.Say() + step.Command() + strings.Join(step.Docker(), " "); strings.Contains(all, typedToken) || strings.Contains(all, "someone") {
				t.Errorf("the step holds the sign-in: %s", all)
			}
		})
	}
	t.Run("nowhere", func(t *testing.T) {
		in, err := engine.SignIns{Folder: none, InDocker: func(string) bool { return false }}.For(p, privateImage)
		var ask engine.NoSignIn
		var no engine.Refusal
		if in != nil || !errors.As(err, &ask) || ask.Pack.ID != "secretive" || !errors.As(err, &no) || !strings.Contains(err.Error(), "Croft needs your Example sign-in first") {
			t.Errorf("got %+v, %v", in, err)
		}
	})
	t.Run("another image of the same app", func(t *testing.T) {
		if in, err := (engine.SignIns{}).For(p, "example.org/copy/private/app:latest"); in != nil || err != nil {
			t.Errorf("got %+v, %v", in, err)
		}
	})
}

func TestPlanUpdateOfAPrivateImage(t *testing.T) {
	remote := docker.Remote{Digest: "sha256:second", Config: "sha256:new"}
	for _, tt := range []struct {
		name   string
		remote docker.Remote
		typed  map[string]string
		err    error
		say    string
	}{
		{"there is a new one", remote, typedSignIn(""), nil, ""},
		{"it has the newest", docker.Remote{Digest: "sha256:first", Config: "sha256:old"}, typedSignIn(""), nil, "already has the newest"},
		{"nobody is signed in", remote, nil, nil, "needs your Example sign-in"},
		{"the registry refuses it", remote, typedSignIn(""), errors.New("denied: " + typedToken), "Either your membership has ended, or the Example sign-in is wrong"},
		{"the registry hides the image", remote, typedSignIn(""), errors.New("manifest unknown"), "Either your membership has ended, or the Example sign-in is wrong"},
		{"the network fails", remote, typedSignIn(""), errors.New("i/o timeout " + typedToken), "i/o timeout ***"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := composed{containers: []object{service("streams", privateImage, nil)}}
			cfg := s.config(t)
			cfg.Packs = []pack.Pack{parse(t, privatePack)}
			cfg.SignIns = engine.SignIns{Folder: signin.Folder(t.TempDir()), Typed: tt.typed,
				Look: func(_ context.Context, image string, in engine.SignIn, typed signin.Login) (docker.Remote, error) {
					if image != privateImage || in.Way != engine.ByHand || typed.Token != typedToken || typed.Name != "someone" {
						t.Errorf("asked for %s with %+v", image, in)
					}
					return tt.remote, tt.err
				}}
			same := func(context.Context, docker.Compose) (string, error) { return "same", nil }
			u, err := engine.PlanUpdate(t.Context(), cfg, same, nil, "streams", "/state/copies/streams/1", nil)
			text, _ := json.Marshal(u)
			if err != nil {
				text = append(text, err.Error()...)
			}
			if strings.Contains(string(text), typedToken) {
				t.Errorf("Croft shows the token: %s", text)
			}
			if tt.say != "" {
				if err == nil || !strings.Contains(err.Error(), tt.say) {
					t.Errorf("got %v, want %q", err, tt.say)
				}
				return
			}
			if err != nil || u.Newest != "sha256:second" || u.Steps[0].SignIn == nil || u.Steps[0].Image != "registry.example/private/app@sha256:second" {
				t.Fatalf("got %+v, %v", u, err)
			}
			// The old image is still here, so the way back downloads nothing.
			if slices.ContainsFunc(u.Back, func(b engine.Return) bool { return b.Do == engine.Pull || b.SignIn != nil }) {
				t.Errorf("the way back needs a sign-in: %+v", u.Back)
			}
		})
	}
}
