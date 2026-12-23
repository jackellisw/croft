package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A trialHome is a machine with a stack that has one media server, or two.
type trialHome struct {
	stack    setup.Stack
	of, with pack.Pack
	keys     string
	mu       sync.Mutex
	calls    []string
}

func triable(t *testing.T) []pack.Pack {
	t.Helper()
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(known, func(p pack.Pack) bool { return !p.Triable() || p.TakesCode() })
}

// trialAt builds a stack. people is what its first media server says about who uses it.
func trialAt(t *testing.T, people string, tried bool) *trialHome {
	t.Helper()
	home(t)
	can := triable(t)
	h := &trialHome{of: can[0], with: can[1], keys: filepath.Join(t.TempDir(), "keys.json")}
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.keys, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir() + "/media"
	if h.stack, err = setup.Read(fmt.Appendf(nil, "format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s]\n", folder, os.Getuid(), os.Getgid(), h.of.ID), known); err != nil {
		t.Fatal(err)
	}
	if tried {
		if h.stack, err = h.stack.Try(h.with.ID, known); err != nil {
			t.Fatal(err)
		}
	}
	file, err := h.stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.stack.File(), file, 0o600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.calls = append(h.calls, r.Method+" "+r.URL.Path)
		_, _ = io.WriteString(w, people)
	}))
	t.Cleanup(server.Close)
	var containers []there
	for _, p := range h.stack.Apps {
		c := there{name: h.stack.Container(p), image: p.Run.Image, project: setup.Project, folder: folder, running: true}
		if p.ID == h.of.ID {
			c.port, c.inside = server.Listener.Addr().(*net.TCPAddr).Port, p.Run.Ports[p.API.Port]
		}
		containers = append(containers, c)
	}
	onMachine(t, containers...)
	return h
}

const (
	oneOwner = `{"Items": [{"Name": "Robin", "Policy": {"IsAdministrator": false}}, {"Name": "sam", "Policy": {"IsAdministrator": true, "IsDisabled": false}}]}`
	twoOwner = `{"Items": [{"Name": "Robin", "Policy": {"IsAdministrator": true}}, {"Name": "sam", "Policy": {"IsAdministrator": true}}]}`
)

func (h *trialHome) hasKey(t *testing.T) {
	t.Helper()
	if err := addKey(h.keys, h.stack.Container(h.of), "made-up-key"); err != nil {
		t.Fatal(err)
	}
}

// read fails if Croft did anything but look.
func (h *trialHome) read(t *testing.T) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, call := range h.calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Errorf("Croft sent %s to the first server", call)
		}
	}
}

func TestWhatSomebodyCanTry(t *testing.T) {
	h := trialAt(t, oneOwner, false)
	got, err := trier{h.keys}.Try(t.Context())
	if err != nil || !got.NeedsKey || len(got.Choices) > 0 || got.Of == nil || got.Of.Name != h.of.Name {
		t.Errorf("without a key: %+v, %v", got, err)
	}
	if _, err := planTry(t.Context(), h.keys, h.with.ID); err == nil || !strings.Contains(err.Error(), "no key") {
		t.Errorf("a plan without a key: %v", err)
	}
	h.hasKey(t)
	got, err = trier{h.keys}.Try(t.Context())
	if err != nil || got.Why != "" || got.NeedsKey || got.With != nil || len(got.Choices) != 2 || got.PeopleUnknown {
		t.Fatalf("with a key: %+v, %v", got, err)
	}
	if want := (api.TryPerson{Name: "sam", Owner: true, Joined: api.Unknown}); len(got.People) != 2 || got.People[0] != want {
		t.Errorf("the people are %+v", got.People)
	}
	work, err := planTry(t.Context(), h.keys, h.with.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !work.Plan.Whole || len(work.Parts) != len(work.Plan.Steps) || len(work.Wants) != 2 || !work.Wants[1].Secret || work.Answers == nil {
		t.Errorf("the plan is %+v", work)
	}
	if len(work.Stops) > 0 {
		t.Errorf("the plan stops %q", work.Stops)
	}
	if _, err := planTry(t.Context(), h.keys, h.of.ID); err == nil {
		t.Error("somebody can try the one that they have")
	}
	if _, err := planSwitch(t.Context(), h.keys, true); err == nil {
		t.Error("somebody can switch without a trial")
	}
	if _, err := planStop(t.Context(), h.keys, true); err == nil {
		t.Error("somebody can stop what never began")
	}
	h.read(t)
}

func TestTwoOwners(t *testing.T) {
	h := trialAt(t, twoOwner, false)
	h.hasKey(t)
	if got, err := (trier{h.keys}).Try(t.Context()); err != nil || !strings.Contains(got.Why, "more than one") || got.NeedsKey || len(got.Choices) > 0 {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := planTry(t.Context(), h.keys, h.with.ID); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("a plan: %v", err)
	}
}

func TestDuringATrial(t *testing.T) {
	h := trialAt(t, oneOwner, true)
	h.hasKey(t)
	got, err := trier{h.keys}.Try(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// The other one doesn't answer here, and Croft must not call that good or bad.
	if got.With == nil || got.With.Name != h.with.Name || got.With.Titles != nil || got.With.Tested != nil || got.Copied != api.Unknown || got.Main || len(got.Choices) > 0 {
		t.Errorf("got %+v, with %+v", got, got.With)
	}
	if len(got.People) != 2 || got.People[0].Joined != api.Unknown {
		t.Errorf("the people are %+v", got.People)
	}
	if err := (trier{h.keys}).TryFilm(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err = (trier{h.keys}).Try(t.Context()); err != nil || got.With.Tested == nil || got.With.Problem == "" {
		t.Errorf("after a film that can't play: %+v, %v", got.With, err)
	}
	if _, err := planTry(t.Context(), h.keys, h.with.ID); err == nil || !strings.Contains(err.Error(), "already") {
		t.Errorf("the same again: %v", err)
	}
	work, err := planSwitch(t.Context(), h.keys, true)
	if err != nil {
		t.Fatal(err)
	}
	if steps := work.Plan.Steps; steps[0].Do != engine.TryFilm || steps[0].Container != h.stack.Container(h.with) || len(work.Parts) != len(steps) {
		t.Errorf("the switch is %+v", steps)
	}
	stop, err := planStop(t.Context(), h.keys, false)
	if err != nil {
		t.Fatal(err)
	}
	wipe, err := planStop(t.Context(), h.keys, true)
	if err != nil {
		t.Fatal(err)
	}
	wipes := func(step engine.Step) bool { return step.Do == engine.Wipe }
	if slices.ContainsFunc(stop.Plan.Steps, wipes) || !slices.ContainsFunc(wipe.Plan.Steps, wipes) || strings.Contains(wipe.Plan.Undo, "croft undo") || len(wipe.Parts) != len(wipe.Plan.Steps) {
		t.Errorf("one end is %+v, and the other %+v", stop.Plan, wipe.Plan)
	}
	h.read(t)
}

// A stack that Croft didn't build stays as it is.
func TestNobodyTriesInTheirOwnStack(t *testing.T) {
	home(t)
	can := triable(t)
	onMachine(t, there{name: "mine", image: can[0].Run.Image, project: "mine", folder: "/srv", running: true})
	if code, said := say("use", "mine"); code != 0 {
		t.Fatal(said)
	}
	got, err := trier{}.Try(t.Context())
	if err != nil || got.Why != notOurs || got.Of == nil || got.Of.Name != can[0].Name || len(got.Choices) > 0 {
		t.Errorf("got %+v, %v", got, err)
	}
	if _, err := planTry(t.Context(), "", can[1].ID); err == nil || !strings.Contains(err.Error(), "only in a stack that it built") {
		t.Errorf("a plan: %v", err)
	}
}
