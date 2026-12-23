package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// halfDone puts a stack in a folder that Croft built, apart from the steps that
// wait for the last app. It returns its list, its containers and that app's name.
func halfDone(t *testing.T, state, folder string) (list string, containers []string, slow string) {
	t.Helper()
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	pick := func(ok func(pack.Pack) bool) pack.Pack { return known[slices.IndexFunc(known, ok)] }
	waits := pick(func(p pack.Pack) bool { return p.Job == pack.Scraper && p.Run != nil && p.Run.Ready != nil })
	asks := pick(func(p pack.Pack) bool { return p.Job == pack.IndexerManager && p.Run != nil })
	text := fmt.Sprintf("format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s, %s]\n", folder, os.Getuid(), os.Getgid(), asks.ID, waits.ID)
	stack, err := setup.Read([]byte(text), known)
	if err != nil {
		t.Fatal(err)
	}
	file, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{stack.File(): string(file), stack.List(): text} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []pack.Pack{asks, waits} {
		containers = append(containers, there{name: "croft-" + p.ID, image: p.Run.Image, project: setup.Project, folder: folder, running: true}.String())
	}
	log, err := history.Open(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	id, err := log.Begin(t.Context(), "Build a new stack.", change.Build(change.Plan{Steps: []engine.Step{
		{Do: engine.WriteFile, File: &engine.File{Path: stack.File(), Text: string(file)}}, {Do: engine.ComposeAll},
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if err := log.End(t.Context(), id, history.Unfinished, "Your apps are running."); err != nil {
		t.Fatal(err)
	}
	return stack.List(), containers, waits.Name
}

// Ctrl+C during the wait leaves the stack as it is, and Croft says how to go on.
func TestCtrlCDuringTheWait(t *testing.T) {
	dir := t.TempDir()
	list, containers, slow := halfDone(t, filepath.Join(dir, "croft"), dir+"/media")
	tty, said, done := terminal(t, dir, `exec "$DIR/real-croft" setup `+list, "#!/bin/sh\necho \"$@\" >> \"$DIR/ran\"\n", serveSocket(t, containers...))
	waitFor(t, "the question", func() bool { return strings.Contains(said(), "password: ") })
	if plan := said(); !strings.Contains(plan, "Finish the setup of the stack in "+dir+"/media.") || !strings.Contains(plan, "1. Wait for "+slow) || !strings.Contains(plan, "2. Let "+slow+" look for something now") || !strings.Contains(plan, "3. Switch "+slow+" on") || strings.Contains(plan, "\n4. ") {
		t.Errorf("the plan is\n%s", plan)
	}
	time.Sleep(200 * time.Millisecond)
	_, _ = tty.Write([]byte("a good one\n"))
	waitFor(t, "the wait", func() bool { return strings.Contains(said(), "press Ctrl+C") })
	_, _ = tty.Write([]byte{3})
	select {
	case code := <-done:
		if code != 1 {
			t.Errorf("it stopped with %d", code)
		}
	case <-time.After(20 * time.Second):
		t.Fatalf("Croft still waits:\n%s", said())
	}
	waitFor(t, "what is left", func() bool { return strings.Contains(said(), "switch "+slow+" on") })
	for _, want := range []string{"Your apps are running. You stopped Croft before the last steps.", "This is left for you to do:", "To let Croft do the rest, run: croft setup " + list} {
		if !strings.Contains(said(), want) {
			t.Errorf("Croft doesn't say %q:\n%s", want, said())
		}
	}
	if ran, err := os.ReadFile(filepath.Join(dir, "ran")); err == nil { //nolint:gosec // The test made this folder.
		t.Errorf("Croft ran docker %s", ran)
	}
	entries, _, err := history.Read(t.Context(), filepath.Join(dir, "croft"))
	if err != nil || len(entries) != 2 || entries[0].Result != history.Unfinished {
		t.Errorf("the history is %+v, %v", entries, err)
	}
}

func TestPlanNewForgets(t *testing.T) {
	home(t)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t))
	found, err := findChoices(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	p := private(t)
	wanted := api.Wanted{Folder: t.TempDir() + "/media", Apps: []string{p.ID}, Typed: answers(found.Accounts, found.Apps[slices.IndexFunc(found.Apps, func(c api.Choice) bool { return c.ID == p.ID })])}
	work, err := planNew(t.Context(), "", wanted)
	if err != nil {
		t.Fatal(err)
	}
	if work.GoOn != "croft setup "+wanted.Folder+"/croft.yaml" || len(work.Typed) == 0 {
		t.Errorf("to go on, run %q, with %d typed values", work.GoOn, len(work.Typed))
	}
	work.Drop()
	if len(work.Typed)+len(wanted.Typed) != 0 {
		t.Errorf("Croft still has %v and %v", work.Typed, wanted.Typed)
	}
}
