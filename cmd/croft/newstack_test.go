package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

func TestChoices(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t))
	found, err := findChoices(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(found.Apps, func(c api.Choice) bool { return c.Takes != nil })
	if found.Folder == "" || !strings.HasSuffix(found.Room, "B free") || i < 0 || found.Apps[i].Job != "vpn" {
		t.Errorf("got %+v", found)
	}

	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, inspected("films", "/srv/old")))
	if found, err := findChoices(t.Context(), ""); err != nil || !strings.Contains(found.Why, "Croft built a stack in /srv/old already. To change it, edit /srv/old/croft.yaml") {
		t.Errorf("with a stack there: %q, %v", found.Why, err)
	}
}

func TestPlanNew(t *testing.T) {
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t))
	found, err := findChoices(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	// The app that shares files itself isn't the usual one, and is the one that uses the VPN.
	pick := func(source, job string) string {
		return found.Apps[slices.IndexFunc(found.Apps, func(c api.Choice) bool { return c.Job == job && c.Source == source && (c.Usual || source != "") })].ID
	}
	vpn := pick("", "vpn")
	const key = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk="
	t.Setenv("LC_ALL", "fr_FR.UTF-8")
	wanted := api.Wanted{
		Language: "de-AT",
		Folder:   t.TempDir() + "/media", Apps: []string{pick("", "media-server"), pick("torrents", "download-client"), vpn},
		Typed: map[string]string{vpn: "[Interface]\nPrivateKey = " + key + "\nAddress = 10.0.0.2/32\n[Peer]\nPublicKey = " + key + "\nEndpoint = 203.0.113.7:51820\n"},
	}
	work, err := planNew(t.Context(), "", wanted)
	if err != nil {
		t.Fatal(err)
	}
	r := work.Review
	if len(r.Apps) != 3 || len(r.Open) != 1 || len(r.Access) == 0 || len(work.Finish) != 2 || !strings.Contains(r.Compose, "services:") || work.Typed["croft-"+vpn] == "" {
		t.Errorf("got %+v, and left to do: %q", r, work.Finish)
	}
	if !strings.Contains(r.Compose, "\n  language: de\n") {
		t.Errorf("the browser's language isn't in the plan: %s", r.Compose)
	}
	if again, err := work.Again(t.Context()); err != nil || again.ID != work.Plan.ID {
		t.Errorf("the plan isn't the same a second time: %v", err)
	}
	for _, step := range work.Plan.Steps {
		if strings.Contains(step.Say()+step.Command(), key) {
			t.Errorf("the plan shows the key: %s", step.Command())
		}
	}
	if there, err := os.ReadDir(filepath.Dir(wanted.Folder)); err != nil || len(there) != 0 {
		t.Errorf("making a plan changed something: %v %v", there, err)
	}

	for want, wrong := range map[string]api.Wanted{
		"Croft doesn't know the app \"nothing\"": {Folder: wanted.Folder, Apps: []string{"nothing"}},
		"Folder must be a full path":             {Folder: "media", Apps: wanted.Apps},
		"This one doesn't":                       {Folder: wanted.Folder, Apps: wanted.Apps, Typed: map[string]string{vpn: "hello"}},
	} {
		_, err := planNew(t.Context(), "", wrong)
		if refused, ok := errors.AsType[api.Refusal](err); !ok || !strings.Contains(strings.ToLower(string(refused)), strings.ToLower(want)) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

func TestCanMake(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write everywhere")
	}
	dir := t.TempDir()
	if err := canMake(dir + "/a/b"); err != nil {
		t.Error(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil { //nolint:gosec // Its owner may look inside.
		t.Fatal(err)
	}
	if err := canMake(dir + "/a/b"); err == nil || !strings.Contains(err.Error(), "sudo install -d") {
		t.Errorf("got %v", err)
	}
	stack := setup.Stack{Folder: dir + "/a/b", UID: os.Getuid(), GID: os.Getgid()}
	if err := canBuild(t.Context(), engine.Config{Docker: serveContainers(t)}, stack, nil); err == nil || !strings.Contains(err.Error(), "you can't make") {
		t.Errorf("croft setup says %v", err)
	}
}

// builtStack writes the Compose file of a stack into a folder, as if Croft had
// set it up, and returns what Docker says about its containers.
func builtStack(t *testing.T, folder, more string, apps ...string) []string {
	t.Helper()
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	list := fmt.Sprintf("format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Asia/Tokyo\napps: [%s]\n%s", folder, os.Getuid(), os.Getgid(), strings.Join(apps, ", "), more)
	stack, err := setup.Read([]byte(list), known)
	if err != nil {
		t.Fatal(err)
	}
	file, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stack.File(), file, 0o600); err != nil {
		t.Fatal(err)
	}
	var there []string
	for _, name := range stack.Containers() {
		there = append(there, inspected(name, folder))
	}
	return there
}

// startableWith returns an app that Croft can start.
func startableWith(t *testing.T, job pack.Job, source pack.Source) string {
	t.Helper()
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(known, func(p pack.Pack) bool {
		return p.Job == job && p.Source == source && p.Starts() && p.Run.Library == nil && p.Run.Also == nil
	})
	if i < 0 {
		t.Fatalf("no app does %s", job)
	}
	return known[i].ID
}

func TestPlanRemove(t *testing.T) {
	folder := t.TempDir()
	films, sites := startableWith(t, pack.FilmManager, ""), startableWith(t, pack.IndexerManager, "")
	loader, sharer := startableWith(t, pack.DownloadClient, pack.UsenetDownloaded), startableWith(t, pack.DownloadClient, pack.Torrents)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, builtStack(t, folder, "", films, sites, loader, sharer)...))
	file := folder + "/compose.yaml"
	before, err := os.ReadFile(file) //nolint:gosec // It is in the test's own folder.
	if err != nil {
		t.Fatal(err)
	}

	first, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindRemove, Of: "croft-" + loader})
	if err != nil {
		t.Fatal(err)
	}
	if !first.CanFinish || !first.Finishes || !strings.HasPrefix(first.Title, "Send nothing new to") || len(first.Parts) != len(first.Plan.Steps) || first.GoOn != "croft setup "+folder+"/croft.yaml" {
		t.Errorf("at first, got %+v", first)
	}
	at := make([]desk.Work, 2)
	for i := range at {
		if at[i], err = makeWork(t.Context(), "", api.Ask{Kind: api.KindRemove, Of: "croft-" + loader, Now: true}); err != nil {
			t.Fatal(err)
		}
	}
	if w := at[0]; !w.CanFinish || w.Finishes || !strings.HasPrefix(w.Title, "Remove ") || w.Plan.ID != at[1].Plan.ID || w.Plan.ID == first.Plan.ID {
		t.Errorf("now, got %+v", w)
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != string(before) { //nolint:gosec // The same.
		t.Errorf("making a plan changed the stack: %v", err)
	}

	refused := func(want string, ask api.Ask) {
		t.Helper()
		_, err := makeWork(t.Context(), "", ask)
		if no, ok := errors.AsType[api.Refusal](err); !ok || !strings.Contains(string(no), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
	refused("Croft can remove only an app that it set up", api.Ask{Kind: api.KindRemove, Of: "somebody-elses"})
	if err := os.WriteFile(file, append(before, "# mine\n"...), 0o600); err != nil { //nolint:gosec // The same.
		t.Fatal(err)
	}
	refused("someone has changed it since", api.Ask{Kind: api.KindRemove, Of: "croft-" + loader})
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, there{name: "films", project: "other", folder: "/srv/other", running: true}.String()))
	refused("only from a stack that it built", api.Ask{Kind: api.KindRemove, Of: "films"})
}

// Adding an app from the catalogue sends only the apps.
func TestPlanNewKeepsTheRest(t *testing.T) {
	folder := t.TempDir()
	films, sites := startableWith(t, pack.FilmManager, ""), startableWith(t, pack.IndexerManager, "")
	loader, sharer := startableWith(t, pack.DownloadClient, pack.UsenetDownloaded), startableWith(t, pack.DownloadClient, pack.Torrents)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, builtStack(t, folder, "no_new_downloads: ["+loader+"]\nopen: ["+films+"]\n", films, sites, loader, sharer)...))
	work, err := planNew(t.Context(), "", api.Wanted{Folder: folder, Apps: []string{films, sites, loader, sharer, startableWith(t, pack.MediaServer, "")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"timezone: Asia/Tokyo", "no_new_downloads:\n    - " + loader, "open:\n    - " + films} {
		if !strings.Contains(work.Review.Compose, want) {
			t.Errorf("%q isn't in\n%s", want, work.Review.Compose)
		}
	}
}
