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
		want           string
	}{
		{name: "an empty machine", apps: player},
		{name: "somebody else's container", apps: player, there: player, want: "there are containers with these names already: " + player},
		{name: "the same name in another folder", apps: player, there: player, compose: "/elsewhere", want: "there are containers with these names already: " + player},
		{name: "a container that Compose would remove", apps: player, there: "stranger", compose: "/elsewhere", want: "Croft didn't put them there: stranger"},
		{name: "its own container from the last try", apps: player, there: player, compose: "FOLDER"},
		{name: "an unrelated container", apps: player, there: "stranger"},
		{name: "another user", apps: player, uid: os.Getuid() + 1, want: "Croft can't make files for user"},
		{name: "details are missing", apps: vpn, want: "FOLDER/" + vpn + ".env, one NAME=value on each line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			in := func(text string) string { return strings.ReplaceAll(text, "FOLDER", dir) }
			if tt.uid == 0 {
				tt.uid = os.Getuid()
			}
			stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s]\n", dir, tt.uid, os.Getgid(), tt.apps), known)
			if err != nil {
				t.Fatal(err)
			}
			socket := filepath.Join(dir, "d.sock")
			l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
			if err != nil {
				t.Fatal(err)
			}
			daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case tt.there == "":
					_, _ = io.WriteString(w, "[]")
				case r.URL.Path == "/containers/json":
					_, _ = io.WriteString(w, `[{"Id":"1f"}]`)
				default:
					labels := ""
					if tt.compose != "" {
						labels = fmt.Sprintf(`"com.docker.compose.project":"croft","com.docker.compose.service":"x","com.docker.compose.project.config_files":"x","com.docker.compose.project.working_dir":%q`, in(tt.compose))
					}
					_, _ = fmt.Fprintf(w, `{"Id":"1f","Name":"/%s","Config":{"Image":"x","Labels":{%s}}}`, tt.there, labels)
				}
			}))
			_ = daemon.Listener.Close()
			daemon.Listener = l
			daemon.Start()
			defer daemon.Close()

			err = canBuild(t.Context(), engine.Config{Docker: docker.New(socket)}, stack, nil)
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
