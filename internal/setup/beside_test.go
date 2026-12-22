package setup_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// composeFile is what a plan would write.
func composeFile(t *testing.T, steps []engine.Step) string {
	t.Helper()
	for _, step := range steps {
		if step.File != nil && !step.File.Settings {
			return step.File.Text
		}
	}
	t.Fatal("the plan writes no Compose file")
	return ""
}

// A stack that somebody made by hand has the usual names and ports.
func TestBesideAnotherStack(t *testing.T) {
	known := linked(t)
	now := setup.Now{
		Names: map[string]bool{"keeper": true, "loader": true},
		Ports: map[int]bool{7000: true, 7001: true, 8080: true},
		Used:  func(string) bool { return false },
	}
	w := planOn(t, known, nil, wanted("keeper, loader, sharer, player", ""), now)
	file := composeFile(t, w.Steps)
	for _, want := range []string{
		"container_name: croft-keeper\n", "container_name: croft-loader\n",
		`"127.0.0.1:7002:7000"`, `"127.0.0.1:8081:8080"`, `"127.0.0.1:8082:8082"`, `WEB_PORT: "8082"`, `"8096:8096"`,
	} {
		if !strings.Contains(file, want) {
			t.Errorf("%s isn't in\n%s", want, file)
		}
	}
	if want := []setup.Port{{App: "Keeper", Port: 7002}, {App: "Loader", Port: 8081}, {App: "Sharer", Port: 8082}, {App: "Player", Port: 8096}}; !slices.Equal(w.Ports, want) {
		t.Errorf("the plan says %+v, want %+v", w.Ports, want)
	}
	if len(w.Finish) != 1 || !strings.Contains(w.Finish[0], "http://localhost:7002.") {
		t.Errorf("left to do: %q", w.Finish)
	}
	// Inside the stack's own network, the apps still have their short names.
	for _, step := range w.Steps {
		if step.Entry != nil && step.Entry.What == "Loader" && (!strings.Contains(string(step.Entry.Body), "http://loader/") || step.Entry.KeyOf != "croft-loader") {
			t.Errorf("Keeper gets %s with the key of %s", step.Entry.Body, step.Entry.KeyOf)
		}
		if now.Names[step.Container] {
			t.Errorf("a step is about another stack's container: %s", step.Say())
		}
	}
}

// The names had no prefix at first. Changing such a stack must not make its
// containers again, and that is what Compose does if anything in a service differs.
func TestStackFromBeforeTheNames(t *testing.T) {
	text, err := os.ReadFile("testdata/older.yaml")
	if err != nil {
		t.Fatal(err)
	}
	known := packs(t)
	old, err := setup.Written(text, known)
	if err != nil {
		t.Fatal(err)
	}
	if got := old.Containers(); !slices.Equal(got, []string{"player", "keeper", "loader", "sharer", "tunnel", "mounter"}) {
		t.Fatalf("its containers are %q", got)
	}
	now := running(&old)
	// Its own apps listen on these.
	now.Ports = map[int]bool{8096: true, 7000: true, 8080: true, 8081: true, 8000: true}
	services := func(text string) map[string]any {
		var file struct{ Services map[string]any }
		if err := yaml.Load([]byte(text), &file); err != nil {
			t.Fatal(err)
		}
		return file.Services
	}
	before := services(string(text))
	for name, after := range map[string]string{
		"the same again": "player, keeper, loader, sharer, tunnel, mounter",
		"one more app":   "player, keeper, loader, sharer, tunnel, mounter, streamer",
	} {
		t.Run(name, func(t *testing.T) {
			w := planOn(t, known, &old, wanted(after, ""), now)
			got := services(composeFile(t, w.Steps))
			for id, service := range before {
				was, _ := yaml.Dump(service)
				if is, _ := yaml.Dump(got[id]); string(is) != string(was) {
					t.Errorf("%s was\n%s\nand would be\n%s", id, was, is)
				}
			}
			if name == "one more app" && got["streamer"].(map[string]any)["container_name"] != "croft-streamer" {
				t.Errorf("the new app is %v", got["streamer"])
			}
		})
	}
}

// Nothing of the stack is left but the file, and somebody has used its names and ports since.
func TestTakenInTheMeantime(t *testing.T) {
	text, err := os.ReadFile("testdata/older.yaml")
	if err != nil {
		t.Fatal(err)
	}
	known := packs(t)
	old, err := setup.Written(text, known)
	if err != nil {
		t.Fatal(err)
	}
	now := setup.Now{Names: map[string]bool{"keeper": true}, Ports: map[int]bool{7000: true}, Used: func(string) bool { return false }}
	file := composeFile(t, planOn(t, known, &old, wanted("player, keeper, loader, sharer, tunnel, mounter", ""), now).Steps)
	for _, want := range []string{"container_name: croft-keeper\n", `"127.0.0.1:7001:7000"`, "container_name: loader\n", `"127.0.0.1:8080:8080"`} {
		if !strings.Contains(file, want) {
			t.Errorf("%s isn't in\n%s", want, file)
		}
	}
}

// What a person hands over is for an app, and a step names a container.
func TestHanded(t *testing.T) {
	known := packs(t)
	s, err := setup.Read([]byte(wanted("sharer, tunnel", "")), known)
	if err != nil {
		t.Fatal(err)
	}
	got := s.Handed(map[string]string{"tunnel": "a file", string(pack.Login) + ".name": "sam"})
	if len(got) != 2 || got["croft-tunnel"] != "a file" || got["login.name"] != "sam" {
		t.Errorf("got %q", got)
	}
}
