package change_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// A shelf shows its one loader as plain text, and takes the search sites of a
// finder only when somebody asks it to.
type shelf struct {
	key    string
	synced bool
	// loses means that it says yes and keeps nothing, and fails that it can't
	// reach the finder.
	loses, fails bool
	// refuses means that it can't reach the loader. It says so, and keeps the key.
	refuses bool
	calls   []string
}

func (s *shelf) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.calls = append(s.calls, r.Method+" "+r.URL.Path)
	switch r.Method + " " + r.URL.Path {
	case "GET /key":
		_, _ = fmt.Fprintf(w, "[%s]", s.key)
	case "POST /key":
		if !s.loses {
			s.key = r.FormValue("key")
		}
		if s.refuses {
			_, _ = io.WriteString(w, "No answer with "+s.key)
			return
		}
		_, _ = io.WriteString(w, "Connected to 5.2")
	case "GET /finders":
		finder := map[string]any{"id": 7, "url": "http://finder:80"}
		if s.synced {
			finder["synced"] = "today"
		}
		_ = json.NewEncoder(w).Encode([]any{map[string]any{"id": 3, "url": "http://other:80"}, finder})
	case "POST /finders/7/sync":
		if s.fails {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"finder is down"}`)
			return
		}
		s.synced = true
	default:
		http.NotFound(w, r)
	}
}

// add does one step in the shelf, and returns how it went and what is left.
func (s *shelf) add(t *testing.T, e engine.Entry, do engine.Action) (result history.Result, left string) {
	t.Helper()
	server := httptest.NewServer(s)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	out, kept := carry(t, ctx, change.Build(change.Plan{Title: "Add it.", Done: "Done.", Steps: []engine.Step{{Do: do, Container: "shelf", Entry: &e}}}), change.Changer{
		Look: inTurn(report()),
		Open: func(_ context.Context, container string) (engine.Door, error) {
			return engine.Door{URL: server.URL, Key: container + "-key"}, nil
		},
	})
	if all, _ := json.Marshal(kept); strings.Contains(string(all)+out.Say+strings.Join(out.Left, ""), "loader-key") {
		t.Errorf("Croft wrote down the key: %s", all)
	}
	return out.Result, strings.Join(out.Left, " ") + out.Say
}

// Croft knows a key that the app shows as text, reads back what it put there,
// and leaves what a person chose.
func TestKeyInPlainText(t *testing.T) {
	entry := engine.Entry{
		App: "Shelf", What: "Loader", Post: "/key", Form: true, KeyOf: "loader", One: true, Named: &pack.Test{At: ".", NotIn: []any{"[]"}},
		Body: json.RawMessage(`{"key":"{peer.key}"}`), List: "/key", Text: true, Each: ".", Same: []pack.Test{{At: ".", Is: "[{peer.key}]"}},
		Drop: &engine.Drop{Method: http.MethodPost, Path: "/key", Body: json.RawMessage(`{"key":""}`), Form: true}, Says: `\d\.\d`,
	}
	for name, tt := range map[string]struct {
		app   shelf
		do    engine.Action
		key   string
		calls int
		left  string
	}{
		"a new one":                {shelf{}, engine.Add, "loader-key", 3, ""},
		"it has it already":        {shelf{key: "loader-key"}, engine.Add, "loader-key", 1, ""},
		"a person chose another":   {shelf{key: "mine"}, engine.Add, "mine", 1, ""},
		"it keeps nothing":         {shelf{loses: true}, engine.Add, "", 3, "doesn't have Loader now"},
		"away again":               {shelf{key: "loader-key"}, engine.Remove, "", 2, ""},
		"a person's own one stays": {shelf{key: "mine"}, engine.Remove, "mine", 1, ""},
	} {
		t.Run(name, func(t *testing.T) {
			result, left := tt.app.add(t, entry, tt.do)
			if result != history.Worked || tt.app.key != tt.key || len(tt.app.calls) != tt.calls || !strings.Contains(left, tt.left) {
				t.Errorf("the key is %q after %q, and Croft says %s, %q", tt.app.key, tt.app.calls, result, left)
			}
		})
	}
}

// An app can keep what it got and still say that it doesn't work. Croft believes
// the words, and takes it out again.
func TestKeptButRefused(t *testing.T) {
	entry := engine.Entry{
		App: "Shelf", What: "Loader", Post: "/key", Form: true, KeyOf: "loader", Body: json.RawMessage(`{"key":"{peer.key}"}`), List: "/key", Text: true, Each: ".",
		Same: []pack.Test{{At: ".", Is: "[{peer.key}]"}}, Says: `\d\.\d`,
		Drop: &engine.Drop{Method: http.MethodPost, Path: "/key", Body: json.RawMessage(`{"key":""}`), Form: true},
	}
	app := shelf{refuses: true}
	result, left := app.add(t, entry, engine.Add)
	if result != history.Worked || app.key != "" || !strings.Contains(left, `couldn't add Loader to Shelf`) || !strings.Contains(left, "No answer with (hidden)") {
		t.Errorf("the key is %q, and Croft says %s, %q", app.key, result, left)
	}
}

// Some calls are about an entry that is there, such as one that makes the app
// fetch the search sites again. The rest of the stack works if that fails.
func TestCallAboutAnEntry(t *testing.T) {
	entry := engine.Entry{
		App: "Shelf", What: "the sites from Finder", Post: "/finders/{id}/sync", List: "/finders", Each: ".",
		Of: []pack.Test{{At: "url", Is: "http://finder:80"}}, Same: []pack.Test{{At: "url", Is: "http://finder:80"}, {At: "synced", Exists: true}},
	}
	anew, gone := entry, entry
	anew.Anew = true
	gone.Of = []pack.Test{{At: "url", Is: "http://nobody:80"}}
	for name, tt := range map[string]struct {
		app   shelf
		entry engine.Entry
		syncs bool
		left  string
	}{
		"the first time":      {shelf{}, entry, true, ""},
		"it did so before":    {shelf{synced: true}, entry, false, ""},
		"there is more now":   {shelf{synced: true}, anew, true, ""},
		"the other one fails": {shelf{fails: true}, entry, true, "HTTP status 502"},
		"nothing to ask":      {shelf{}, gone, false, "doesn't have"},
	} {
		t.Run(name, func(t *testing.T) {
			result, left := tt.app.add(t, tt.entry, engine.Add)
			if result != history.Worked || slices.Contains(tt.app.calls, "POST /finders/7/sync") != tt.syncs || !strings.Contains(left, tt.left) {
				t.Errorf("after %q, Croft says %s, %q", tt.app.calls, result, left)
			}
		})
	}
}

// An app that says yes and keeps nothing doesn't count as set up.
func TestReadsBackEveryEntry(t *testing.T) {
	app := several{loses: true, names: map[string]string{}}
	server := httptest.NewServer(&app)
	t.Cleanup(server.Close)
	e := engine.Entry{App: "Loader", What: "a category", Post: "/api?mode=add", Body: json.RawMessage(`{"host":"a"}`), List: "/api?mode=list", Each: "config.servers", Same: []pack.Test{{At: "host", Is: "a"}}}
	out, _ := carry(t, t.Context(), change.Build(change.Plan{Title: "Add it.", Done: "Done.", Steps: []engine.Step{{Do: engine.Add, Container: "loader", Entry: &e}}}), change.Changer{
		Look: inTurn(report()),
		Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil },
	})
	if left := strings.Join(out.Left, " "); !strings.Contains(left, "doesn't have a category now") {
		t.Errorf("Croft says %+v", out)
	}
}
