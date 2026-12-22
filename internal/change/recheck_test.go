package change_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const lookerPack = `
format: 1
id: looker
name: Looker
job: film-manager
recognise: {images: [looker]}
run: {image: example.org/looker, version: "1", digest: "sha256:0000000000000000000000000000000000000000000000000000000000000000", ports: {web: 80}}
api: {port: web}
calls:
  health: {get: /health, effect: none}
  again: {post: /jobs, body: {name: Look}, effect: refresh, why: It looks at itself., done: {call: job, must: {at: state, is: over}}}
  job: {get: "/jobs/{id}", effect: none}
checks:
  - {id: answers, call: health, refresh: again, must: {at: fine, is: true}, ok: It works., broken: It doesn't work.}
  - {id: more, call: health, refresh: again, must: {at: fine, is: true}, ok: It works., broken: It doesn't work.}
`

// The app answers in a folder below its address, and needs a while.
func TestRecheck(t *testing.T) {
	known, err := pack.Parse([]byte(lookerPack))
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "d.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/containers/json" {
			_, _ = io.WriteString(w, `[{"Id":"1"},{"Id":"2"}]`)
			return
		}
		state := `{}`
		if r.URL.Path == "/containers/1/json" {
			state = `{"Running":true}`
		}
		_, _ = io.WriteString(w, `{"Id":"1","Name":"/looker","Config":{"Image":"example.org/looker"},"State":`+state+`}`)
	}))
	_ = daemon.Listener.Close()
	daemon.Listener = l
	daemon.Start()
	defer daemon.Close()
	list, err := engine.Rechecks(t.Context(), engine.Config{Packs: []pack.Pack{known}, Docker: docker.New(socket)})
	if err != nil || len(list) != 1 {
		t.Fatalf("got %+v, %v. Want one call for the app that runs", list, err)
	}

	var asked []string
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/base/") {
			http.Redirect(w, r, "/base/health", http.StatusFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+string(body)))
		switch {
		case r.Header.Get("X-Key") != "own-key":
			w.WriteHeader(http.StatusUnauthorized)
		case len(asked) == 4:
			_, _ = io.WriteString(w, `{"id":12345678,"state":"over"}`)
		default:
			_, _ = io.WriteString(w, `{"id":12345678,"state":"waiting"}`)
		}
	}))
	defer app.Close()
	open := func(context.Context, string) (engine.Door, error) {
		return engine.Door{URL: app.URL, Header: "X-Key", Value: "own-key"}, nil
	}
	if err := change.Recheck(t.Context(), open, list[0], time.Millisecond); err != nil {
		t.Fatal(err)
	}
	want := `GET /base/health, POST /base/jobs {"name":"Look"}, GET /base/jobs/12345678, GET /base/jobs/12345678`
	if got := strings.Join(asked, ", "); got != want {
		t.Errorf("Croft sent\n%s\nwant\n%s", got, want)
	}

	ctx, stop := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer stop()
	if err := change.Recheck(ctx, open, list[0], time.Millisecond); err == nil {
		t.Error("the app never finished, and Croft says that it did")
	}
	shut := func(context.Context, string) (engine.Door, error) {
		return engine.Door{}, errors.New("it isn't running")
	}
	if err := change.Recheck(t.Context(), shut, list[0], time.Millisecond); err == nil {
		t.Error("Croft couldn't reach the app, and doesn't say so")
	}
}
