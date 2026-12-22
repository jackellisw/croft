package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

func TestCanBuild(t *testing.T) {
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	pick := func(job pack.Job) string {
		return known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == job && p.Run != nil })].ID
	}
	player, vpn := pick(pack.MediaServer), pick(pack.VPN)
	tests := []struct {
		name, apps string
		uid        int
		// there is a container's name and compose its folder, if there is one.
		there, compose string
		details        string
		want           string
	}{
		{name: "an empty machine", apps: player},
		{name: "somebody else's container", apps: player, there: player, want: "there are containers with these names already: " + player},
		{name: "the same name in another folder", apps: player, there: player, compose: "/elsewhere", want: "there are containers with these names already: " + player},
		{name: "a mistake in the details", apps: vpn, details: "A=1\nsecret/word", want: "croft can't use FOLDER/" + vpn + ".env: line 2 doesn't look like NAME=value"},
		{name: "a container that Compose would remove", apps: player, there: "stranger", compose: "/elsewhere", want: "Croft didn't put them there: stranger"},
		{name: "its own container without its file", apps: player, there: player, compose: "FOLDER", want: "but FOLDER/compose.yaml is gone: " + player},
		{name: "an unrelated container", apps: player, there: "stranger"},
		{name: "another user", apps: player, uid: os.Getuid() + 1, want: "Croft can't make files for user"},
		{name: "details are missing", apps: vpn, want: "FOLDER/" + vpn + ".env, one NAME=value on each line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			in := func(text string) string { return strings.ReplaceAll(text, "FOLDER", dir) }
			if tt.details != "" {
				if err := os.WriteFile(dir+"/"+vpn+".env", []byte(tt.details), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tt.uid == 0 {
				tt.uid = os.Getuid()
			}
			stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s]\n", dir, tt.uid, os.Getgid(), tt.apps), known)
			if err != nil {
				t.Fatal(err)
			}
			var containers []string
			if tt.there != "" {
				containers = append(containers, inspected(tt.there, in(tt.compose)))
			}
			client := serveContainers(t, containers...)

			err = canBuild(t.Context(), engine.Config{Docker: client}, stack, nil)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), in(tt.want))) {
				t.Errorf("got %v, want %q", err, in(tt.want))
			}
		})
	}
}

func TestReadBuilt(t *testing.T) {
	file := t.TempDir() + "/compose.yaml"
	if built, err := readBuilt(file); built != nil || err != nil {
		t.Errorf("no file: %v, %v", built, err)
	}
	if err := os.WriteFile(file, []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readBuilt(file); !errors.Is(err, setup.ErrNotOurs) || !strings.Contains(err.Error(), file) {
		t.Errorf("somebody else's file: %v", err)
	}
}

// inspected is what Docker says about a running container. folder is the one with its Compose file, if any.
func inspected(name, folder string) string {
	labels := ""
	if folder != "" {
		labels = fmt.Sprintf(`"com.docker.compose.project":"croft","com.docker.compose.service":"x","com.docker.compose.project.config_files":"x","com.docker.compose.project.working_dir":%q`, folder)
	}
	return fmt.Sprintf(`{"Id":%q,"Name":"/%s","State":{"Running":true},"Config":{"Image":"x","Labels":{%s}}}`, name, name, labels)
}

func serveContainers(t *testing.T, containers ...string) *docker.Client {
	t.Helper()
	return docker.New(serveSocket(t, containers...))
}

func serveSocket(t *testing.T, containers ...string) string {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			_, _ = io.WriteString(w, "["+strings.Join(containers, ",")+"]")
			return
		}
		for _, c := range containers {
			if strings.HasPrefix(c, `{"Id":"`+strings.Split(r.URL.Path, "/")[2]+`"`) {
				_, _ = io.WriteString(w, c)
			}
		}
	}))
	_ = daemon.Listener.Close()
	daemon.Listener = l
	daemon.Start()
	t.Cleanup(daemon.Close)
	return socket
}

func TestCanTakeBack(t *testing.T) {
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	player := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == pack.MediaServer && p.Run != nil })].ID
	stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: /srv\nuser: \"1000:1000\"\ntimezone: Etc/UTC\napps: [%s]\n", player), known)
	if err != nil {
		t.Fatal(err)
	}
	text, err := stack.Compose()
	if err != nil {
		t.Fatal(err)
	}
	down := engine.Step{Do: engine.ComposeDown, File: &engine.File{Old: string(text), Text: string(text)}}
	forget := engine.Step{Do: engine.Remove, Container: "keeper", Entry: &engine.Entry{What: "Loader"}}
	release := forget
	release.Do = engine.Release
	for _, tt := range []struct {
		name  string
		there []string
		steps []engine.Step
		want  string
	}{
		{"as Croft left it", []string{inspected(player, "/srv")}, []engine.Step{down}, ""},
		{"somebody added a container", []string{inspected(player, "/srv"), inspected("mine", "/srv")}, []engine.Step{down}, "Croft didn't put them there: mine"},
		{"an app that Croft has to ask is gone", []string{inspected(player, "/srv")}, []engine.Step{forget, down}, "Container keeper isn't running"},
		{"an app that Croft has to ask for new downloads is gone", []string{inspected(player, "/srv")}, []engine.Step{release, down}, "Container keeper isn't running"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := canTakeBack(t.Context(), engine.Config{Docker: serveContainers(t, tt.there...)}, change.Plan{Steps: tt.steps})
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}
