package change_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// A copier wants to know which person of the other app it stands for. Only it can
// say who there is.
type copier struct {
	people string
	status int
	asked  string
	saved  []string
}

func (c *copier) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	switch r.Method + " " + r.URL.String() {
	case "GET /servers":
		if len(c.saved) == 0 {
			w.WriteHeader(http.StatusNoContent) // It has nothing, and says nothing.
			return
		}
		_, _ = io.WriteString(w, "["+strings.Join(c.saved, ",")+"]")
	case "POST /people":
		c.asked = string(body)
		w.WriteHeader(c.status)
		_, _ = io.WriteString(w, c.people)
	case "POST /servers":
		c.saved = append(c.saved, string(body))
		w.WriteHeader(http.StatusCreated)
	default:
		http.NotFound(w, r)
	}
}

func TestConnectForOnePerson(t *testing.T) {
	const key = "player-key"
	const ann, bob, cat = `{"id":"a1","admin":true}`, `{"id":"b2","admin":false}`, `{"id":"c3","admin":true}`
	entry := engine.Entry{
		App: "Copier", What: "Player", Post: "/servers", KeyOf: "player",
		Body: json.RawMessage(`{"url":"http://player:80","token":"{peer.key}","user":"{found id}"}`),
		List: "/servers", Blank: true, Each: ".", Same: []pack.Test{{At: "url", Is: "http://player:80"}},
		Look: &engine.Look{Post: "/people", Body: json.RawMessage(`{"url":"http://player:80","token":"{peer.key}"}`), Each: ".", Only: []pack.Test{{At: "admin", Is: true}}},
	}
	for name, tt := range map[string]struct {
		people string
		status int
		result history.Result
		why    string
	}{
		"one person fits":        {"[" + bob + "," + ann + "]", http.StatusOK, history.Worked, ""},
		"nobody fits":            {"[" + bob + "]", http.StatusOK, history.Failed, "Copier finds nobody in Player that Croft can use"},
		"two people fit":         {"[" + ann + "," + cat + "]", http.StatusOK, history.Failed, "Copier finds 2 people in Player, and Croft can't tell which one you are"},
		"the key is wrong":       {`{"error":"no entry with ` + key + `"}`, http.StatusInternalServerError, history.Failed, "HTTP status 500"},
		"the answer is no list":  {`{"people":3}`, http.StatusOK, history.Failed, "croft doesn't understand the answer from Copier"},
		"the person has no name": {`[{"admin":true}]`, http.StatusOK, history.Failed, "croft doesn't understand the answer"},
	} {
		t.Run(name, func(t *testing.T) {
			app := copier{people: tt.people, status: tt.status}
			server := httptest.NewServer(&app)
			t.Cleanup(server.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			out, kept := carry(t, ctx, change.Build(change.Plan{Title: "Connect them.", Done: "Done.", Steps: []engine.Step{{Do: engine.Add, Container: "copier", Entry: &entry}}}), change.Changer{
				Look: inTurn(report()),
				Open: func(_ context.Context, container string) (engine.Door, error) {
					return engine.Door{URL: server.URL, Key: container + "-key"}, nil
				},
			})
			server.Close()
			if out.Result != tt.result || !strings.Contains(out.Say+strings.Join(out.Left, " "), tt.why) {
				t.Errorf("got %+v", out)
			}
			if !strings.Contains(app.asked, key) {
				t.Errorf("Croft asked with %s", app.asked)
			}
			want := ""
			if tt.result == history.Worked {
				want = `{"token":"player-key","url":"http://player:80","user":"a1"}`
			}
			if got := strings.Join(app.saved, "\n"); got != want {
				t.Errorf("Copier has %q, want %q", got, want)
			}
			if all, _ := json.Marshal(kept); strings.Contains(string(all)+out.Say, key) {
				t.Errorf("Croft wrote down the key: %s", all)
			}
		})
	}
}
