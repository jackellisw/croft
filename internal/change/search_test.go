package change_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

func seek() engine.Step {
	return engine.Step{Do: engine.Seek, Container: "finder", Search: &engine.Search{
		App: "Finder", Item: "A Film (1999)", Text: "Ask Finder to search again.",
		Read: "/films/4", Same: []pack.Test{{At: "id", Is: 4}, {At: "number", Is: 44}},
		Path: "/jobs", Body: map[string]any{"name": "Find", "ids": []any{4}}, Took: pack.Test{At: "state", Is: "queued"}, Refusal: "error",
	}}
}

func TestSearch(t *testing.T) {
	const film, search = `{"id":4,"number":44}`, `POST /jobs {"ids":[4],"name":"Find"} own-key`
	says := func(status int, text string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, text)
		}
	}
	for _, tt := range []struct {
		name        string
		item, start http.HandlerFunc
		down        bool
		result      history.Result
		say         string
		// sent is how often the app was asked to search, and never more than once.
		sent, step int
	}{
		{name: "it worked", item: says(200, film), start: says(201, `{"state":"queued"}`), result: history.Worked, say: "Finder took the search. Croft doesn't know yet whether it finds anything.", sent: 1, step: 1},
		{name: "the app refuses", item: says(200, film), start: says(400, `{"message":"own-key can't search"}`), result: history.Failed, say: `Finder didn't accept it, and answered with HTTP status 400 and "(hidden) can't search"`, sent: 1},
		{name: "the app refuses with a polite answer", item: says(200, film), start: says(200, `{"state":"no","error":"Searches are off, own-key"}`), result: history.Failed, say: `Finder didn't take the search. It says "Searches are off, (hidden)"`, sent: 1},
		{name: "an answer without a sign of a search", item: says(200, film), start: says(200, `{}`), result: history.Failed, say: "Finder didn't take the search", sent: 1},
		{name: "an answer that isn't JSON", item: says(200, film), start: says(200, `<html>`), result: history.Failed, say: "may have started the search", sent: 1},
		{name: "the app breaks", item: says(200, film), start: says(500, ``), result: history.Failed, say: "may have started the search", sent: 1},
		{name: "no answer", item: says(200, film), start: func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, result: history.Failed, say: "may have started the search", sent: 1},
		{name: "another page", item: says(200, film), start: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/in/jobs", http.StatusTemporaryRedirect)
		}, result: history.Failed, say: "HTTP status 307", sent: 1},
		{name: "the item is gone", item: says(404, ``), result: history.Failed, say: "Finder doesn't have A Film (1999) any more"},
		{name: "the number is of another item", item: says(200, `{"id":4,"number":45}`), result: history.Failed, say: "Finder doesn't have A Film (1999) any more"},
		{name: "the app can't look it up", item: says(503, ``), result: history.Failed, say: "HTTP status 503"},
		{name: "the app is down", down: true, result: history.Failed, say: "didn't answer"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var sent []string
			var mu sync.Mutex // An answer that never comes doesn't say that the server is done.
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet && r.URL.Path == "/films/4" {
					tt.item(w, r)
					return
				}
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				sent = append(sent, r.Method+" "+r.URL.Path+" "+string(body)+" "+r.Header.Get("X-Key"))
				mu.Unlock()
				tt.start(w, r)
			}))
			defer server.Close()
			if tt.down {
				server.Close()
			}
			s := &stack{
				looks: []engine.Report{report()},
				open: func(context.Context, string) (engine.Door, error) {
					return engine.Door{URL: server.URL, Header: "X-Key", Value: "own-key", Key: "own-key"}, nil
				},
				again: func(context.Context) (change.Plan, error) { return change.Search(seek()), nil },
			}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || !strings.Contains(out.Say, tt.say) || entry.Step != tt.step {
				t.Errorf("got %s %q after %d steps, want %s %q", out.Result, out.Say, entry.Step, tt.result, tt.say)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(sent) != tt.sent || slices.ContainsFunc(sent, func(s string) bool { return s != search }) {
				t.Errorf("sent %q, want %d times %q", sent, tt.sent, search)
			}
			if s.ran != nil {
				t.Errorf("ran %q", s.ran)
			}
		})
	}
}

func TestSearchPlan(t *testing.T) {
	p := change.Search(seek())
	if p.Title != "Search again for A Film (1999)." || !strings.Contains(p.Say, "daily limit") || !strings.Contains(p.Say, "start a download") || !strings.HasPrefix(p.Undo, "Can't be undone.") || len(p.Back) != 0 {
		t.Errorf("got %+v", p)
	}
	other := seek()
	other.Search.Same[1].Is = 45
	if change.Search(other).ID == p.ID {
		t.Error("a yes for one film would do for another one")
	}
}

// When the person approves, Croft looks the item up again. If it can't make the
// plan any more, or makes another one, it sends nothing.
func TestSearchNeedsTheSameItem(t *testing.T) {
	other := seek()
	other.Search.Item = "Another Film (1999)"
	for name, now := range map[string]func() (change.Plan, error){
		"it is gone":            func() (change.Plan, error) { return change.Plan{}, engine.Refusal("Finder doesn't have it any more") },
		"it means another film": func() (change.Plan, error) { return change.Search(other), nil },
	} {
		asked := false
		s := &stack{looks: []engine.Report{report()}, open: func(context.Context, string) (engine.Door, error) {
			t.Errorf("%s: Croft went to the app", name)
			return engine.Door{}, errors.New("closed")
		}}
		s.again = func(context.Context) (change.Plan, error) {
			if !asked {
				asked = true
				return change.Search(seek()), nil
			}
			return now()
		}
		if _, entry, err := s.apply(t, t.Context()); err == nil || entry.ID != 0 {
			t.Errorf("%s: got %v and %+v", name, err, entry)
		}
	}
}
