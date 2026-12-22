package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/setup"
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
	wanted := api.Wanted{
		Folder: t.TempDir() + "/media", Apps: []string{pick("", "media-server"), pick("torrents", "download-client"), vpn},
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
