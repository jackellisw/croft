package change_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// An asker is an app with one entry in its settings.
type asker struct {
	entry   string
	refuses string
	puts    int
}

func (a *asker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Header.Get("X-Key") != "own-key":
		w.WriteHeader(http.StatusUnauthorized)
	case !strings.HasPrefix(r.URL.Path, "/base"):
		http.Redirect(w, r, "/base/clients", http.StatusFound)
	case r.Method == http.MethodGet && r.URL.Path == "/base/clients":
		_, _ = fmt.Fprintf(w, "[%s]", a.entry)
	case r.Method == http.MethodPut && r.URL.Path == "/base/clients/3" && a.refuses != "":
		a.puts++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, a.refuses)
	case r.Method == http.MethodPut && r.URL.RequestURI() == "/base/clients/3?force=true":
		a.puts++
		body, _ := io.ReadAll(r.Body)
		a.entry = string(body)
		w.WriteHeader(http.StatusAccepted)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func TestSetting(t *testing.T) {
	const wrong = "asker/reaches@fetcher"
	step := func(s engine.Setting) engine.Step {
		s.App, s.Entry, s.Read, s.Each, s.Save, s.Which = "Asker", "Fetcher", "/clients", ".", "/clients/{id}", "3"
		s.Query = map[string]string{"force": "true"}
		return engine.Step{Do: engine.Set, Container: "asker", ID: "1f", Setting: &s}
	}
	port := step(engine.Setting{Field: "port", At: "port", From: "9", To: "80"})
	key := step(engine.Setting{Field: "API key", At: "key", KeyOf: "fetcher"})
	tests := []struct {
		name    string
		step    engine.Step
		entry   string
		refuses string
		after   engine.Report
		result  history.Result
		say     string
		entered string
		puts    int
	}{
		{
			name: "a port", step: port, entry: `{"id":3,"port":9}`, after: report(ok(wrong)),
			result: history.Worked, say: "Fixed.", entered: `{"id":3,"port":80}`, puts: 1,
		},
		{
			name: "a key", step: key, entry: `{"id":3,"key":"old"}`, after: report(ok(wrong)),
			result: history.Worked, say: "Fixed.", entered: `{"id":3,"key":"fetcher-key"}`, puts: 1,
		},
		{
			name: "it broke something, so Croft puts it back", step: port, entry: `{"id":3,"port":9}`, after: report(ok(wrong), broken("asker/answers")),
			result: history.Undone, say: "something that worked before still doesn't", entered: `{"id":3,"port":9}`, puts: 2,
		},
		{
			name: "the app refuses", step: key, entry: `{"id":3,"key":"old"}`, refuses: `[{"errorMessage":"fetcher-key is no good","attemptedValue":"old"}]`, after: report(broken(wrong)),
			result: history.Failed, say: `Asker didn't accept it, and answered with HTTP status 400 and "(hidden) is no good"`, entered: `{"id":3,"key":"old"}`, puts: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := &asker{entry: tt.entry, refuses: tt.refuses}
			server := httptest.NewServer(app)
			defer server.Close()
			before := report(ok("asker/answers"), broken(wrong, tt.step))
			s := &stack{looks: []engine.Report{before, tt.after}, open: func(_ context.Context, container string) (engine.Door, error) {
				return engine.Door{URL: server.URL, Header: "X-Key", Value: "own-key", Key: container + "-key"}, nil
			}}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || !strings.Contains(out.Say, tt.say) {
				t.Errorf("got %s %q, want %s %q", out.Result, out.Say, tt.result, tt.say)
			}
			if app.entry != tt.entered || app.puts != tt.puts {
				t.Errorf("after %d changes the app has %s, want %s after %d", app.puts, app.entry, tt.entered, tt.puts)
			}
			if saved := string(entry.Plan) + entry.Say; strings.Contains(saved, "fetcher-key") || strings.Contains(saved, "own-key") {
				t.Errorf("the history holds a key: %s", saved)
			}
		})
	}
}

func TestUndoASetting(t *testing.T) {
	const wrong = "asker/reaches@fetcher"
	set := func(s engine.Setting) change.Plan {
		s.App, s.Entry = "Asker", "Fetcher"
		p, _ := change.For(broken(wrong, engine.Step{Do: engine.Set, Container: "asker", Setting: &s}))
		return p
	}
	entry := func(p change.Plan) []history.Entry {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return []history.Entry{{ID: 7, Plan: data, Result: history.Worked, Step: 1, Started: time.Now()}}
	}
	undo, err := change.TakeBack(entry(set(engine.Setting{Field: "port", From: "9", To: "80"})), time.Now())
	if err != nil || undo.Undoes != 7 || undo.Returns != wrong || len(undo.Steps) != 1 || undo.Steps[0].Say() != "In Asker's settings for Fetcher, change the port from 80 to 9." {
		t.Errorf("got %+v, %v", undo, err)
	}
	key := set(engine.Setting{Field: "API key", KeyOf: "fetcher"})
	if !strings.HasPrefix(key.Undo, "Croft can't undo this") {
		t.Errorf("the plan for a key says %q", key.Undo)
	}
	if _, err := change.TakeBack(entry(key), time.Now()); err == nil {
		t.Error("Croft offers to undo a change of a key, but it doesn't have the old one")
	}
}
