package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

const oldKey = "0123456789abcdef0123456789abcdef"

// An oldOne is a made-up container that holds three apps that can move.
type oldOne struct {
	folder string
	moves  []pack.Pack
	ports  map[string]any
}

// holdsSeveral makes the folders of such a container and the apps in it.
func holdsSeveral(t *testing.T) *oldOne {
	t.Helper()
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	o := &oldOne{folder: t.TempDir(), ports: map[string]any{}}
	for _, want := range []struct {
		job    pack.Job
		source pack.Source
	}{{pack.SeriesManager, ""}, {pack.IndexerManager, ""}, {pack.DownloadClient, pack.UsenetDownloaded}} {
		i := slices.IndexFunc(known, func(p pack.Pack) bool { return p.Moves != nil && p.Job == want.job && p.Source == want.source })
		if i < 0 {
			t.Fatalf("no app with the job %s can move", want.job)
		}
		o.moves = append(o.moves, known[i])
	}
	if err := os.MkdirAll(o.folder+"/media/tv", 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range o.moves {
		at := filepath.Join(o.folder, "config", p.ID)
		if err := os.MkdirAll(at, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, file := range p.Moves.Files {
			text := "<Config><ApiKey>" + oldKey + "</ApiKey></Config>"
			if strings.HasSuffix(file, ".ini") {
				text = "[misc]\napi_key = " + oldKey + "\n"
			}
			if err := os.WriteFile(filepath.Join(at, file), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Errorf("Croft sent %s %s to the old one", r.Method, r.URL.Path)
			}
			_, _ = io.WriteString(w, saysOld(p, r))
		}))
		t.Cleanup(app.Close)
		o.ports[strconv.Itoa(p.Run.Ports[p.API.Port])+"/tcp"] = []any{map[string]string{"HostPort": strconv.Itoa(app.Listener.Addr().(*net.TCPAddr).Port)}}
	}
	return o
}

// saysOld is what one of the apps answers.
func saysOld(p pack.Pack, r *http.Request) string {
	switch path := r.URL.Path; {
	case strings.HasSuffix(path, "/status"), r.URL.Query().Get("mode") == "version":
		return `{"version":"1.0.0"}`
	case strings.HasSuffix(path, "/rootfolder"):
		return `[{"path":"/media/tv"}]`
	case strings.HasSuffix(path, "/mediamanagement"):
		return `{"recycleBin":""}`
	case strings.HasSuffix(path, "/downloadclient"):
		return `[{"id":1,"enable":true,"name":"Loads","fields":[{"name":"host","value":"localhost"},{"name":"port","value":8080}]}]`
	case r.URL.Query().Get("section") == "misc":
		return `{"config":{"misc":{"complete_dir":"/media/done","download_dir":"/media/part","dirscan_dir":"","script_dir":"","nzb_backup_dir":"","admin_dir":"admin","log_dir":"logs","host_whitelist":["media"]}}}`
	case r.URL.Query().Get("section") == "categories":
		return `{"config":{"categories":[{"name":"*","dir":""}]}}`
	default:
		return "[]"
	}
}

// said is what Docker says about the old container.
func (o *oldOne) said(running bool, policy string) string {
	text, err := json.Marshal(struct {
		ID, Name                                   string
		Names                                      []string
		State, Config, HostConfig, NetworkSettings map[string]any
		Mounts                                     []map[string]any
	}{
		"media", "/media", []string{"/media"},
		map[string]any{"Running": running, "Pid": os.Getpid()}, map[string]any{"Image": "example.org/everything"},
		map[string]any{"NetworkMode": "home", "PortBindings": o.ports, "RestartPolicy": map[string]string{"Name": policy}},
		map[string]any{"Ports": o.ports, "Networks": map[string]any{"home": map[string]any{}}},
		[]map[string]any{
			{"Type": "bind", "Source": o.folder + "/config", "Destination": "/config", "RW": true, "Propagation": "rprivate"},
			{"Type": "bind", "Source": o.folder + "/media", "Destination": "/media", "RW": true, "Propagation": "rprivate"},
		},
	})
	if err != nil {
		panic(err)
	}
	return string(text)
}

// onMachine makes a machine with these containers.
func (o *oldOne) onMachine(t *testing.T, containers ...string) {
	t.Helper()
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, containers...))
}

func movingHome(t *testing.T) *oldOne {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME"} {
		t.Setenv(name, home)
	}
	return holdsSeveral(t)
}

func TestFindsSeveral(t *testing.T) {
	o := movingHome(t)
	o.onMachine(t, o.said(true, "unless-stopped"))
	if found, err := (mover{}).Several(t.Context()); err != nil || found != (api.Several{Container: "media", Apps: 3}) {
		t.Errorf("got %+v, %v", found, err)
	}
	found, err := (mover{}).Move(t.Context())
	if err != nil || found.Why != "" || len(found.Apps) != 3 || found.Moved || filepath.Base(found.Folder) != "croft" || !strings.HasSuffix(found.Room, "B free") {
		t.Errorf("got %+v, %v", found, err)
	}
	o.onMachine(t, o.said(true, "always"))
	if found, err := (mover{}).Move(t.Context()); err != nil || found.Why != "Docker would start it again by itself." || found.Command == "" || found.Folder != "" {
		t.Errorf("one that Docker starts again: %+v, %v", found, err)
	}
	var refused api.Refusal
	if _, err := planMove(t.Context(), ""); !errors.As(err, &refused) || refused != "Docker would start it again by itself." {
		t.Errorf("Croft would move it: %v", err)
	}
	o.onMachine(t, inspected("films", ""))
	if found, err := (mover{}).Several(t.Context()); err != nil || found != (api.Several{}) {
		t.Errorf("without one, got %+v, %v", found, err)
	}
	if found, err := (mover{}).Move(t.Context()); err != nil || found.Container != "" || found.Apps == nil || found.Stay == nil || found.Unseen == nil {
		t.Errorf("without one, got %+v, %v", found, err)
	}
	if _, err := planMove(t.Context(), ""); !errors.As(err, &refused) {
		t.Errorf("without one, got %v", err)
	}
	if _, err := planMoveBack(t.Context(), ""); !errors.As(err, &refused) || !strings.Contains(string(refused), "no old container") {
		t.Errorf("without a move, got %v", err)
	}
}

// carriedOut makes the plan for a move, and leaves the machine as the move would.
func (o *oldOne) carriedOut(t *testing.T, result history.Result) (desk.Work, []string) {
	t.Helper()
	o.onMachine(t, o.said(true, "unless-stopped"))
	work, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindMove})
	if err != nil {
		t.Fatal(err)
	}
	log, err := openHistory(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	id, err := log.Begin(t.Context(), work.Title, work.Plan)
	for i := range work.Plan.Steps {
		err = errors.Join(err, log.Did(t.Context(), id, i+1))
	}
	if result != history.Running {
		err = errors.Join(err, log.End(t.Context(), id, result, "Done."))
	}
	folder, there := "", []string{o.said(false, "unless-stopped")}
	for _, step := range work.Plan.Steps {
		if step.Do == engine.WriteFile {
			folder = filepath.Dir(step.File.Path)
			err = errors.Join(err, os.MkdirAll(filepath.Dir(step.File.Path), 0o700), os.WriteFile(step.File.Path, []byte(step.File.Text), 0o600))
		}
	}
	for _, p := range o.moves {
		there = append(there, inspected("croft-"+p.ID, folder))
	}
	if err != nil {
		t.Fatal(err)
	}
	return work, there
}

func TestPlanMove(t *testing.T) {
	o := movingHome(t)
	before := tree(t, o.folder)
	work, there := o.carriedOut(t, history.Worked)
	if len(work.Parts) != len(work.Plan.Steps) || work.Plan.Moves != "media" || len(work.Plan.Ports) != 3 {
		t.Errorf("got %+v", work)
	}
	text, err := json.Marshal(work.Plan)
	if err != nil || strings.Contains(string(text), oldKey) {
		t.Errorf("a key is in the plan: %v", err)
	}
	if after := tree(t, o.folder); after != before {
		t.Errorf("the old folder went from\n%s\nto\n%s", before, after)
	}

	o.onMachine(t, there...)
	if found, err := (mover{}).Several(t.Context()); err != nil || found != (api.Several{Container: "media", Apps: 3, Moved: true}) {
		t.Errorf("got %+v, %v", found, err)
	}
	found, err := (mover{}).Move(t.Context())
	if err != nil || !found.Moved || found.Gone || len(found.Apps) != 3 || found.Apps[0].Container == "" {
		t.Errorf("got %+v, %v", found, err)
	}
	back, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindMoveBack})
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Plan.Steps) != 2 || back.Plan.Steps[0].Do != engine.ComposeDown || back.Plan.Steps[1].Do != engine.StartOld || len(back.Parts) != 2 {
		t.Errorf("got %+v", back.Plan.Steps)
	}
	if again, err := back.Again(t.Context()); err != nil || again.ID != back.Plan.ID {
		t.Errorf("the plan isn't the same a second time: %v", err)
	}

	// Somebody deleted the old container.
	o.onMachine(t, there[1:]...)
	if found, err := (mover{}).Several(t.Context()); err != nil || found != (api.Several{}) {
		t.Errorf("got %+v, %v", found, err)
	}
	if found, err := (mover{}).Move(t.Context()); err != nil || !found.Moved || !found.Gone {
		t.Errorf("got %+v, %v", found, err)
	}
	if _, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindMoveBack}); err == nil || !strings.Contains(err.Error(), "isn't there any more") {
		t.Errorf("Croft would go back to nothing: %v", err)
	}
}

// tree lists what is in a folder, with when each part changed.
func tree(t *testing.T, folder string) string {
	t.Helper()
	var list strings.Builder
	err := filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err == nil {
			_, _ = fmt.Fprintln(&list, path, info.Mode(), info.Size(), info.ModTime())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return list.String()
}

// A Croft that was cut off in a move leaves both stopped, or the wrong one running.
func TestFinishMove(t *testing.T) {
	o := movingHome(t)
	if finish, err := finishMove(t.Context(), ""); err != nil || finish != nil {
		t.Errorf("without a history, there is something to finish: %v", err)
	}
	o.carriedOut(t, history.Running)
	o.onMachine(t, o.said(true, "unless-stopped"))
	dir := t.TempDir()
	program := "#!/bin/sh\necho \"$@\" >> " + dir + "/ran\ncase \"$*\" in *State*) echo true false;; *inspect*) echo media;; esac\n"
	if err := os.WriteFile(dir+"/docker", []byte(program), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	finish, err := finishMove(t.Context(), "")
	if err != nil || finish == nil {
		t.Fatalf("there is nothing to finish: %v", err)
	}
	if other, err := finishMove(t.Context(), ""); err != nil || other != nil {
		t.Errorf("two would finish the same move: %v", err)
	}
	finish()
	ran, err := os.ReadFile(dir + "/ran") //nolint:gosec // It is in the test's own folder.
	if err != nil {
		t.Fatal(err)
	}
	down, start := strings.Index(string(ran), " down"), strings.Index(string(ran), "start media")
	if down < 0 || start < down {
		t.Errorf("docker ran\n%s", ran)
	}
	entries, err := readHistory(t.Context())
	if err != nil || len(entries) != 1 || entries[0].Result == history.Running {
		t.Errorf("the history says %+v, %v", entries, err)
	}
	if finish, err := finishMove(t.Context(), ""); err != nil || finish != nil {
		t.Errorf("there is still something to finish: %v", err)
	}
}

// Croft writes over nothing that an earlier try left.
func TestFolderFor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(home+"/croft/config", 0o700); err != nil {
		t.Fatal(err)
	}
	first := folderFor(nil)
	if first != home+"/croft-2" && filepath.Dir(first) != "/srv" {
		t.Errorf("got %s", first)
	}
	taken := docker.Container{Name: "x", Mounts: []docker.Mount{{Source: first, Destination: "/x"}}}
	if next := folderFor([]docker.Container{taken}); next == first {
		t.Errorf("another container uses %s", first)
	}
}
