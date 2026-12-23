package engine_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Croft can ask for hours, so it asks the one app, and nothing about a film.
func TestReady(t *testing.T) {
	const own = "  ready: {call: accounts, must: {at: total, not_in: [0]}, until: fill its list}\n"
	for name, tt := range map[string]struct {
		pack   string
		status int
		answer string
		want   bool
	}{
		"it loads":                {loadingPack, http.StatusServiceUnavailable, ``, false},
		"it has loaded":           {loadingPack, http.StatusOK, `{"state":"good"}`, true},
		"it has a fault":          {loadingPack, http.StatusInternalServerError, ``, false},
		"another answer":          {loadingPack, http.StatusOK, `{}`, false},
		"its list is empty":       {senderPack, http.StatusOK, `{"total":0}`, false},
		"its list has something":  {senderPack, http.StatusOK, `{"total":3}`, true},
		"it doesn't say how many": {senderPack, http.StatusOK, `{}`, false},
		"its list has a fault":    {senderPack, http.StatusBadGateway, ``, false},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = append(asked, r.Method+" "+r.URL.Path)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			}))
			t.Cleanup(app.Close)
			text := strings.NewReplacer("LOADING", "status: 503", "PORT", strconv.Itoa(app.Listener.Addr().(*net.TCPAddr).Port)).Replace(tt.pack)
			if tt.pack == senderPack {
				text = strings.Replace(text, "  folders: {config: /config}\n", "  folders: {config: /config}\n"+own, 1)
			}
			s := mountsItself()
			got, err := engine.Ready(t.Context(), s.config(t, parse(t, providerPack), parse(t, text)), "sender")
			if err != nil || got != tt.want {
				t.Errorf("ready: %t, %v", got, err)
			}
			if !slices.Equal(asked, []string{"GET /accounts"}) || len(s.calls) > 0 {
				t.Errorf("Croft asked %q, and %q of another app", asked, s.calls)
			}
		})
	}
	s := mountsItself()
	if ready, err := engine.Ready(t.Context(), s.config(t), "sender"); ready || err == nil {
		t.Errorf("without the app: %t, %v", ready, err)
	}
}

func inMount(in, folder string) engine.Step {
	return engine.Step{Do: engine.MakeInMount, Container: "keeper", Image: "example.org/keeper:1", InMount: &engine.MountFolder{App: "Fountain", In: in, Path: folder, UID: 1000, GID: 1001}}
}

func TestLateStepsSayWhatTheyDo(t *testing.T) {
	entry := &engine.Entry{App: "Finder", What: "Digger", Put: "/indexers/{id}", On: "enable"}
	for want, step := range map[string]engine.Step{
		"Wait for Fountain to load its library. This can take over an hour. New films can't come in before that.\nGET /ready to container fountain, every 60 seconds and for at most 6 hours. This changes nothing.": {
			Do: engine.WaitFor, Container: "fountain", Wait: &engine.Wait{App: "Fountain", Until: "load its library", Holds: "New films can't come in before that.", Call: "/ready"},
		},
		"Switch Digger on in Finder. Finder tests it with one search first.\nPUT /indexers/{id} to container finder. This sends the whole entry back, with only \"enable\" changed to true. Croft skips this if it is on already.": {
			Do: engine.SwitchOn, Container: "finder", Entry: entry,
		},
	} {
		if got := step.Say() + "\n" + step.Command(); got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	}
	made := inMount("/srv/media/data/streams", "fountain/films")
	if say := made.Say(); !strings.HasPrefix(say, "Make the folder /srv/media/data/streams/fountain/films in the mount of Fountain.") {
		t.Errorf("it says %q", say)
	}
	// It is the stack's user, and sees nothing else.
	for _, want := range []string{"--network none --user 1000:1001 --cap-drop ALL --mount type=bind,source=/srv/media/data/streams,target=/croft --entrypoint sh example.org/keeper:1"} {
		if !strings.Contains(made.Command(), want) {
			t.Errorf("%q isn't in %s", want, made.Command())
		}
	}
}

// The script runs here as it is, on ordinary folders. A folder in memory takes
// the place of the mount, because it is another filesystem too.
func TestMakeInMountNeedsTheMount(t *testing.T) {
	disk := t.TempDir()
	memory, err := os.MkdirTemp("/dev/shm", "croft-test-")
	if err != nil {
		t.Skip("no folder in memory here: ", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(memory) })
	run := func(parent, folder string) (string, error) {
		args := inMount("/srv", "mount/films").Docker()
		at := slices.Index(args, "-c")
		cmd := exec.CommandContext(t.Context(), "sh", "-c", args[at+1], "sh", disk, parent, folder) //nolint:gosec // The script is Croft's own.
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	there := func(folder string) bool { _, err := os.Stat(folder); return err == nil }
	plain := filepath.Join(disk, "mount")
	if out, err := run(plain, plain+"/films"); err == nil || there(plain) {
		t.Errorf("without a mount folder: %v, %s", err, out)
	}
	if err := os.Mkdir(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, err := run(plain, plain+"/films"); err == nil || !strings.Contains(out, "nothing is mounted there") || there(plain+"/films") {
		t.Errorf("nothing is mounted: %v, %s", err, out)
	}
	for range 2 { // The second time, it is there already.
		if out, err := run(memory, memory+"/films"); err != nil || !there(memory+"/films") {
			t.Errorf("with a mount: %v, %s", err, out)
		}
	}
}

// A mount can hang for ever, and then every call to it does.
func TestMakeInMountGivesUp(t *testing.T) {
	args := inMount("/srv", "mount/films").Docker()
	script := strings.Replace(args[slices.Index(args, "-c")+1], "sleep 60", "sleep 0.2", 1)
	hangs := t.TempDir()
	if err := os.WriteFile(hangs+"/stat", []byte("#!/bin/sh\nexec sleep 5\n"), 0o700); err != nil { //nolint:gosec // The test runs it.
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", "-c", script, "sh", "/a", "/b", "/b/c") //nolint:gosec // The script is Croft's own.
	cmd.Env = []string{"PATH=" + hangs + ":" + os.Getenv("PATH")}
	var said bytes.Buffer
	cmd.Stderr, cmd.WaitDelay = &said, 100*time.Millisecond
	start := time.Now()
	if err := cmd.Run(); err == nil || !strings.Contains(said.String(), "the mount does not answer") || time.Since(start) > 3*time.Second {
		t.Errorf("after %s: %v, %s", time.Since(start), err, said.String())
	}
}

func TestInstructions(t *testing.T) {
	wait := engine.Step{Do: engine.WaitFor, Wait: &engine.Wait{App: "Fountain", Until: "load its library"}}
	add := engine.Step{Do: engine.Add, Entry: &engine.Entry{App: "Keeper", What: "its library folder", Same: []pack.Test{{At: "path", Is: "/data/streams/fountain/films"}}}}
	on := engine.Step{Do: engine.SwitchOn, Entry: &engine.Entry{App: "Finder", What: "Digger"}}
	folder := inMount("/srv/media/data/streams", "fountain/films")
	got := engine.Instructions([]engine.Step{wait, folder, add, folder, add, wait, on})
	want := []string{
		"Wait for Fountain to load its library. Then make this folder on this machine: /srv/media/data/streams/fountain/films. In Keeper, add /data/streams/fountain/films as its library folder.",
		"Make this folder on this machine: /srv/media/data/streams/fountain/films. In Keeper, add /data/streams/fountain/films as its library folder.",
		"Wait for Fountain to load its library. Then in Finder, switch Digger on.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	// The folder is there, and only the app didn't take it.
	if got := engine.Instructions([]engine.Step{add}); !slices.Equal(got, []string{"In Keeper, add /data/streams/fountain/films as its library folder."}) {
		t.Errorf("got %q", got)
	}
}

func TestSwitchedOn(t *testing.T) {
	entry := engine.Entry{App: "Finder", What: "Digger", Put: "/indexers/{id}", On: "enable", Each: ".", Same: []pack.Test{{At: "name", Is: "Digger"}}}
	for name, tt := range map[string]struct{ item, path, body string }{
		"off":     {`{"id":7,"name":"Digger","enable":false,"key":"****"}`, "/indexers/7", `{"enable":true,"id":7,"key":"****","name":"Digger"}`},
		"on":      {`{"id":7,"name":"Digger","enable":true}`, "", ""},
		"unknown": {`{"id":7,"name":"Digger"}`, "error", ""},
	} {
		var item any
		if err := json.Unmarshal([]byte(tt.item), &item); err != nil {
			t.Fatal(err)
		}
		path, body, err := entry.SwitchedOn(item)
		if tt.path == "error" && err == nil || tt.path != "error" && (err != nil || path != tt.path || string(body) != tt.body) {
			t.Errorf("%s: %q, %s, %v", name, path, body, err)
		}
	}
}
