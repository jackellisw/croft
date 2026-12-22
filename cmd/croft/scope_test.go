package main

import (
	"bytes"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
)

func say(args ...string) (int, string) {
	var out bytes.Buffer
	code := run(args, &out, &out)
	return code, out.String()
}

// Until a person chooses, Croft calls no app.
func TestCroftAsksBeforeItLooks(t *testing.T) {
	var calls atomic.Int32
	app := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(app.Close)
	p := player(t)
	image := p.Recognise.Images[0]
	onMachine(t,
		there{name: "films", image: image, project: "media", folder: "/opt/media", running: true, inside: p.Run.Ports[p.API.Port], port: app.Listener.Addr().(*net.TCPAddr).Port},
		there{name: "lonely", image: image},
	)
	for _, args := range [][]string{{"check"}, {"fix"}, {"trace", "film"}, {"update", "films"}} {
		code, said := say(args...)
		if code != 2 || !strings.Contains(said, "croft use media") || !strings.Contains(said, "croft use --all") || !strings.Contains(said, "croft setup CROFT.YAML") {
			t.Errorf("%v: %d %s", args, code, said)
		}
	}
	if code, said := say("use"); code != 0 || !strings.Contains(said, "You haven't chosen a stack yet") || !strings.Contains(said, "media (1 app from /opt/media)") {
		t.Errorf("croft use: %d %s", code, said)
	}
	if _, err := look(t.Context(), "", false); err == nil {
		t.Error("it looked")
	} else if _, refused := errors.AsType[api.Refusal](err); !refused {
		t.Errorf("the page can't tell that a person has to choose: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("Croft called an app %d times", calls.Load())
	}

	if code, said := say("use", "media"); code != 0 || !strings.Contains(said, "Croft looks after media, and looks into nothing else.") {
		t.Errorf("croft use media: %d %s", code, said)
	}
	report, err := look(t.Context(), "", false)
	if err != nil || calls.Load() == 0 {
		t.Fatalf("after the choice: %v, and %d calls", err, calls.Load())
	}
	for _, a := range report.Apps {
		if a.Container != "films" {
			t.Errorf("Croft looked into %s", a.Container)
		}
	}
	if err := inStack("films"); err != nil {
		t.Error(err)
	}
	if err := inStack("lonely"); err == nil || !strings.Contains(err.Error(), "no container called lonely in the stack") {
		t.Errorf("a key for another stack: %v", err)
	}
}

func TestChosen(t *testing.T) {
	image := player(t).Recognise.Images[0]
	media := there{name: "films", image: image, project: "media", folder: "/opt/media"}
	loose := there{name: "lonely", image: image}
	built := there{name: "croft-films", image: image, project: "croft", folder: "/srv/media"}
	for _, tt := range []struct {
		name string
		has  []there
		// before is what a person chose earlier, and env is for a script.
		before, env string
		// want is what Croft sees. Without it, refuses is part of what Croft says.
		want    []string
		refuses string
	}{
		{name: "nothing is there", want: []string{}},
		{name: "nothing that Croft knows", has: []there{{name: "x"}}, want: []string{"x"}},
		{name: "nobody chose", has: []there{media}, refuses: "croft use media"},
		{name: "chosen", has: []there{media, loose}, before: "media", want: []string{"films"}},
		{name: "all", has: []there{media, loose}, before: everything, want: []string{"films", "lonely"}},
		{name: "a new one, and it isn't there yet", has: []there{media}, before: "croft", want: []string{}},
		{name: "chosen, and gone", has: []there{loose}, before: "media", refuses: "croft use --all"},
		{name: "Croft built one", has: []there{media, built}, want: []string{"croft-films"}},
		{name: "Croft built one later", has: []there{media, built}, before: "media", want: []string{"croft-films"}},
		{name: "a script", has: []there{media, built}, env: "media", want: []string{"films"}},
		{name: "a script that wants all", has: []there{media, built, loose}, env: everything, want: []string{"films", "lonely"}},
		{name: "a script with a wrong name", has: []there{media}, env: "nope", refuses: `CROFT_STACK is "nope"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			onMachine(t, tt.has...)
			t.Setenv(stackEnv, tt.env)
			if tt.before != "" {
				file, err := choiceFile()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := writeKeys(file, map[string]string{"stack": tt.before}); err != nil {
					t.Fatal(err)
				}
			}
			cfg, err := configure("", false)
			if err != nil {
				t.Fatal(err)
			}
			got, err := cfg.Docker.Containers(t.Context())
			if tt.refuses != "" {
				if err == nil || !strings.Contains(err.Error(), tt.refuses) {
					t.Errorf("got %v, want %q", err, tt.refuses)
				}
				return
			}
			names := []string{}
			for _, c := range got {
				names = append(names, c.Name)
			}
			if err != nil || !reflect.DeepEqual(names, tt.want) {
				t.Errorf("Croft sees %v, %v, want %v", names, err, tt.want)
			}
		})
	}
}

func TestUseStack(t *testing.T) {
	image := player(t).Recognise.Images[0]
	media := there{name: "films", image: image, project: "media", folder: "/opt/media"}
	odd := there{name: "odd", image: image, project: "x; reboot", folder: "/"}
	onMachine(t, media, odd)
	found, err := findScope(t.Context())
	want := api.Scope{Stacks: []api.Stack{{Name: "media", Apps: 1, Folder: "/opt/media"}, {Name: everything, Apps: 2}}}
	if err != nil || !reflect.DeepEqual(found, want) {
		t.Errorf("got %+v, %v, want %+v", found, err, want)
	}
	for _, name := range []string{"nope", "x; reboot"} {
		if code, said := say("use", name); code != 2 || !strings.Contains(said, "There is no stack called") {
			t.Errorf("croft use %s: %d %s", name, code, said)
		}
	}
	if code, _ := say("use", "--all", "media"); code != 2 {
		t.Error("it took two choices")
	}
	if code, said := say("use", "--all"); code != 0 || !strings.Contains(said, "Croft looks after all containers") {
		t.Errorf("croft use --all: %d %s", code, said)
	}
	t.Setenv(stackEnv, "media")
	if code, said := say("use", "--all"); code != 2 || !strings.Contains(said, stackEnv+" is set") {
		t.Errorf("with %s: %d %s", stackEnv, code, said)
	}
	t.Setenv(stackEnv, "")

	onMachine(t, media, there{name: "croft-films", image: image, project: "croft", folder: "/srv/media"})
	if code, said := say("use", "media"); code != 2 || !strings.Contains(said, "Croft built a stack here") {
		t.Errorf("beside Croft's own stack: %d %s", code, said)
	}
	if code, said := say("use"); code != 0 || !strings.Contains(said, "looks after croft") || strings.Contains(said, "croft use media") {
		t.Errorf("croft use beside Croft's own stack: %d %s", code, said)
	}
}

// While a plan runs, the last container of a stack can go. Croft must not turn
// to another stack then.
func TestAPlanStaysInItsStack(t *testing.T) {
	image := player(t).Recognise.Images[0]
	media := there{name: "films", image: image, project: "media", folder: "/opt/media"}
	sees := func(plan change.Plan, before, after []there) []string {
		t.Helper()
		onMachine(t, before...)
		connect, err := staysIn(t.Context(), "", plan)
		if err != nil {
			t.Fatal(err)
		}
		onMachine(t, after...)
		cfg, err := connect(false)
		if err != nil {
			t.Fatal(err)
		}
		containers, err := cfg.Docker.Containers(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		names := []string{}
		for _, c := range containers {
			names = append(names, c.Name)
		}
		return names
	}
	built := there{name: "croft-films", image: image, project: "croft", folder: "/srv/media"}
	if got := sees(change.Plan{New: true}, []there{media}, []there{media, built}); !slices.Equal(got, []string{"croft-films"}) {
		t.Errorf("while a new stack comes: %v", got)
	}
	if got := sees(change.Plan{New: true}, []there{media, built}, []there{media}); len(got) != 0 {
		t.Errorf("while a stack goes: %v", got)
	}
	if got := sees(change.Plan{}, []there{media, built}, []there{media}); len(got) != 0 {
		t.Errorf("while a fix runs: %v", got)
	}
}

// The last change can be from before a person chose another stack.
func TestUndoStaysInTheStack(t *testing.T) {
	onMachine(t, there{name: "films", project: "media"}, there{name: "lonely"})
	cfg := engine.Config{Docker: docker.New(strings.TrimPrefix(os.Getenv("DOCKER_HOST"), "unix://")).Only(docker.Scope{Project: "media"})}
	plan := func(container string) change.Plan {
		return change.Plan{Steps: []engine.Step{{Do: engine.Start, Container: container}}}
	}
	if err := isOurs(t.Context(), cfg, plan("films")); err != nil {
		t.Error(err)
	}
	if err := isOurs(t.Context(), cfg, plan("lonely")); err == nil || !strings.Contains(err.Error(), "Croft doesn't look after that one") {
		t.Errorf("got %v", err)
	}
}
