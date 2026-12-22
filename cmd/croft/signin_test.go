package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/signin"
	"github.com/jackellisw/croft/packs"
)

const typedToken = "made-up-image-token" //nolint:gosec // It is made up.

// private returns an app whose image isn't public.
func private(t *testing.T) pack.Pack {
	t.Helper()
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	return known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Run != nil && p.Run.SignIn != nil })]
}

// home gives a test a home folder of its own, so that what Croft keeps there is gone afterwards.
func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, dir)
	}
	t.Setenv("DOCKER_CONFIG", dir+"/docker")
	return dir
}

// answers types something for each question that an app asks.
func answers(accounts []api.Account, app api.Choice) map[string]string {
	typed := map[string]string{}
	for _, a := range accounts {
		if !a.Needed || !slices.Contains(app.Accounts, a.ID) {
			continue
		}
		for _, f := range a.Fields {
			switch {
			case f.Optional:
			case len(f.Options) > 0:
				typed[a.ID+"."+f.ID] = f.Options[0].ID
			default:
				typed[a.ID+"."+f.ID] = typedToken
			}
		}
	}
	return typed
}

func TestPlanNewWithAPrivateImage(t *testing.T) {
	dir, p := home(t), private(t)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t))
	offer := func() (api.Choices, api.Choice) {
		found, err := findChoices(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		return found, found.Apps[slices.IndexFunc(found.Apps, func(c api.Choice) bool { return c.ID == p.ID })]
	}
	found, app := offer()
	ask := engine.AskSignIn(p)
	if !slices.Contains(app.Accounts, ask) || !slices.ContainsFunc(found.Accounts, func(a api.Account) bool { return a.ID == ask }) {
		t.Fatalf("Croft doesn't ask for the sign-in: %+v", app)
	}

	wanted := api.Wanted{Folder: dir + "/media", Apps: []string{p.ID}, Typed: answers(found.Accounts, app)}
	work, err := planNew(t.Context(), "", wanted)
	if err != nil {
		t.Fatal(err)
	}
	if work.Typed[ask+".token"] != typedToken {
		t.Error("the sign-in doesn't get to the download")
	}
	text, err := json.Marshal(struct{ Plan, Review, Finish any }{work.Plan, work.Review, work.Finish})
	for _, step := range work.Plan.Steps {
		text = append(text, step.Say()+step.Command()...)
	}
	if err != nil || strings.Contains(string(text), typedToken) {
		t.Errorf("the plan shows what somebody typed: %s, %v", text, err)
	}

	delete(wanted.Typed, ask+".name")
	delete(wanted.Typed, ask+".token")
	_, err = planNew(t.Context(), "", wanted)
	if no, ok := errors.AsType[api.Refusal](err); !ok || !strings.Contains(string(no), p.Run.SignIn.Name) {
		t.Errorf("without the sign-in: %v", err)
	}

	// With Docker signed in already, there is nothing to ask.
	if err := os.MkdirAll(dir+"/docker", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/docker/config.json", fmt.Appendf(nil, `{"auths":{%q:{}}}`, signin.Registry(p.Run.Image)), 0o600); err != nil {
		t.Fatal(err)
	}
	if found, app := offer(); slices.Contains(app.Accounts, ask) || slices.ContainsFunc(found.Accounts, func(a api.Account) bool { return a.ID == ask }) {
		t.Error("Croft asks for a sign-in that Docker has already")
	}
	if _, err := planNew(t.Context(), "", wanted); err != nil {
		t.Errorf("with Docker signed in: %v", err)
	}
}

func TestLookUp(t *testing.T) {
	dir, own := home(t), signin.Folder(t.TempDir())
	// This docker program answers only if its settings have the right sign-in.
	right := base64.StdEncoding.EncodeToString([]byte("someone:" + typedToken))
	script := "#!/bin/sh\necho \"$*\" >> '" + dir + "/asked'\ngrep -q '" + right + "' \"$2/config.json\" || { echo 'denied: denied' >&2; exit 1; }\n" +
		`echo '{"Descriptor":{"digest":"sha256:1f"},"OCIManifest":{"config":{"digest":"sha256:2f"}}}'` + "\n"
	if err := os.WriteFile(dir+"/docker", []byte(script), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	in := engine.SignIn{Registry: "registry.example", Way: engine.ByHand}
	found, err := lookUp(t.Context(), own, "registry.example/a:1", in, signin.Login{Registry: in.Registry, Name: "someone", Token: typedToken})
	if err != nil || found.Digest != "sha256:1f" {
		t.Errorf("got %+v, %v", found, err)
	}
	if _, err := lookUp(t.Context(), own, "registry.example/a:1", in, signin.Login{Registry: in.Registry, Name: "someone", Token: "wrong"}); !engine.Refuses(err) {
		t.Errorf("a wrong one: %v", err)
	}
	if left, err := os.ReadDir(string(own)); err != nil || len(left) != 0 {
		t.Errorf("Croft left %v, %v", left, err)
	}
	if asked, err := os.ReadFile(dir + "/asked"); err != nil || strings.Contains(string(asked), typedToken) || strings.Contains(string(asked), right) { //nolint:gosec // The test made it.
		t.Errorf("others can read the token: %s, %v", asked, err)
	}
}

func TestFindUpdatesNeedsASignIn(t *testing.T) {
	dir, p := home(t), private(t)
	if err := os.WriteFile(dir+"/docker", []byte("#!/bin/sh\necho films same\n"), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	body, err := json.Marshal(map[string]any{
		"ID": "films", "Name": "/films", "Names": []string{"/films"}, "State": map[string]any{"Running": true},
		"Config": map[string]any{"Image": p.Run.Image + ":" + p.Run.Version, "Labels": map[string]string{
			"com.docker.compose.project": "media", "com.docker.compose.service": "films", "com.docker.compose.config-hash": "same",
			"com.docker.compose.project.config_files": "/srv/compose.yaml", "com.docker.compose.project.working_dir": "/srv",
		}},
		"HostConfig": map[string]any{"NetworkMode": "none"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(stackEnv, "all containers")
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, strings.Replace(string(body), `{"Config"`, `{"ID":"films","Config"`, 1)))
	cfg, err := configure("", false)
	if err != nil {
		t.Fatal(err)
	}
	list, err := findUpdates(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].SignIn == nil || list[0].SignIn.ID != engine.AskSignIn(p) || !strings.HasSuffix(list[0].Why, "To type it, run: croft update films") {
		t.Errorf("got %+v", list)
	}
}

// pty opens a terminal. What a person types goes in the first, and Croft reads the second.
func pty(t *testing.T) (person, croft *os.File) {
	t.Helper()
	person, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(person.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(person.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	croft, err = os.OpenFile(filepath.Join("/dev/pts", fmt.Sprint(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = croft.Close(), person.Close() })
	return person, croft
}

// A typist answers each question as soon as it is there.
type typist struct {
	bytes.Buffer
	to      io.Writer
	answers [][2]string
}

func (w *typist) Write(text []byte) (int, error) {
	n, err := w.Buffer.Write(text)
	if len(w.answers) > 0 && strings.HasSuffix(string(text), w.answers[0][0]) {
		_, _ = io.WriteString(w.to, w.answers[0][1]+"\n")
		w.answers = w.answers[1:]
	}
	return n, err
}

func TestAskAll(t *testing.T) {
	person, croft := pty(t)
	questions := []pack.Question{
		{Ask: "service", Name: "Your service", Say: "Choose one.", Fields: []pack.Field{
			{ID: "kind", Name: "Service", Options: []pack.Option{{ID: "one", Name: "First"}, {ID: "two", Name: "Second"}}}, {ID: "token", Name: "API token", Secret: true},
		}},
		{Ask: "extra", Name: "An extra key", Say: "It helps.", Optional: true, Fields: []pack.Field{{ID: "key", Name: "Extra key", Secret: true}}},
		{Ask: "sign-in-x", Name: "Sign-in", Say: "Ask for access.", Fields: []pack.Field{
			{ID: "name", Name: "Your name"}, {ID: "keep", Name: "Keep it", Optional: true, Options: []pack.Option{{ID: "yes", Name: "Yes"}}},
		}},
	}
	out := &typist{to: person, answers: [][2]string{{"Service: ", "2"}, {"API token: ", typedToken}, {"Extra key: ", ""}, {"Your name: ", "sam"}, {"Enter for no: ", "yes"}}}
	typed, err := askAll(croft, out, questions)
	want := map[string]string{"service.kind": "two", "service.token": typedToken, "sign-in-x.name": "sam", "sign-in-x.keep": "yes"}
	if err != nil || fmt.Sprint(typed) != fmt.Sprint(want) {
		t.Errorf("got %v, %v\n%s", typed, err, out)
	}
	if strings.Contains(out.String(), typedToken) || !strings.Contains(out.String(), "To skip it, press Enter.") {
		t.Errorf("Croft shows\n%s", out)
	}
}

func TestAskAllWithoutATerminal(t *testing.T) {
	in, _, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := askAll(in, io.Discard, nil); err == nil || !strings.Contains(err.Error(), "Run the command in a terminal") {
		t.Errorf("got %v", err)
	}
}
