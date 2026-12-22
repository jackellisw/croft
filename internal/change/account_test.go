package change_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// provider is an app that takes one account through its settings.
type provider struct {
	accounts []map[string]any
	// refuses is what it says about a login that doesn't work, when it tries one or when it saves one.
	refuses, refusesToSave string
	// late counts the tries before it answers, and stale those before it accepts the revision.
	late, stale int
	tries       int
	sent        string
}

func (p *provider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if p.late > 0 {
		p.late--
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	body, _ := io.ReadAll(r.Body)
	switch r.Method + " " + r.URL.Path {
	case "GET /settings":
		_ = json.NewEncoder(w).Encode(map[string]any{"revision": "r7", "settings": map[string]any{"providers": append([]map[string]any{}, p.accounts...)}})
	case "POST /check":
		p.tries++
		_ = json.NewEncoder(w).Encode(map[string]any{"error": p.refuses})
	case "PATCH /settings":
		if p.stale > 0 {
			p.stale--
			w.WriteHeader(http.StatusConflict)
			return
		}
		p.sent = string(body)
		if p.refusesToSave != "" {
			p.tries++
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": p.refusesToSave})
			return
		}
		p.accounts = append(p.accounts, map[string]any{"host": "news.example.test"})
	}
}

func TestAccount(t *testing.T) {
	entry := engine.Entry{
		App: "Loader", What: "your usenet provider", Patch: "/settings", Asked: true,
		Body: json.RawMessage(`{"revision":"{answer revision}","providers":[{"host":"news.example.test","password":"{typed provider.password}"}]}`),
		List: "/settings", Each: "settings.providers",
		Try: &engine.Try{Post: "/check", Body: json.RawMessage(`{"host":"news.example.test","password":"{typed provider.password}"}`), Wrong: "error"},
	}
	const password = `a "secret"`
	typed := map[string]string{"provider.password": password}
	for name, tt := range map[string]struct {
		app   provider
		typed map[string]string
		// left is what Croft says that the person still has to do.
		left  string
		saved int
		tries int
	}{
		"it works":                  {provider{}, typed, "", 1, 1},
		"the app starts slowly":     {provider{late: 3}, typed, "", 1, 1},
		"the settings changed":      {provider{stale: 2}, typed, "", 1, 3},
		"there is an account":       {provider{accounts: []map[string]any{{"host": "other"}}}, typed, "", 1, 0},
		"the password is wrong":     {provider{refuses: "wrong password " + password}, typed, `Loader didn't accept your usenet provider, and said "wrong password (hidden)"`, 0, 1},
		"the app refuses to save":   {provider{refusesToSave: "no such host"}, typed, `and "no such host"`, 0, 2},
		"Croft lost what was typed": {provider{}, nil, "Croft doesn't have your usenet provider any more", 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			app := tt.app
			server := httptest.NewServer(&app)
			t.Cleanup(server.Close)
			plan := change.Build(change.Plan{Title: "Build it.", Done: "Your apps are running.", Steps: []engine.Step{{Do: engine.Add, Container: "loader", Entry: &entry}}})
			out, kept := carry(t, t.Context(), plan, change.Changer{
				Look: inTurn(report()), Typed: tt.typed,
				Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil },
			})
			server.Close()
			// A wrong password must not undo a stack that works.
			if out.Result != history.Worked || out.Say != "Your apps are running." {
				t.Errorf("got %+v", out)
			}
			left := strings.Join(out.Left, "\n")
			if (left == "") != (tt.left == "") || !strings.Contains(left, tt.left) {
				t.Errorf("Croft says %q", left)
			}
			if len(app.accounts) != tt.saved {
				t.Errorf("the app has %d accounts", len(app.accounts))
			}
			// Trying a wrong password again and again can lock an account.
			if app.tries != tt.tries {
				t.Errorf("the app tried the login %d times", app.tries)
			}
			if app.sent != "" && !strings.Contains(app.sent, `"password":"a \"secret\""`) || app.sent != "" && !strings.Contains(app.sent, `"revision":"r7"`) {
				t.Errorf("Croft sent %s", app.sent)
			}
			if strings.Contains(string(kept[0].Plan)+left, "secret") {
				t.Errorf("Croft wrote down the password: %s", left)
			}
		})
	}
}

// An app that never answers is no reason to take the others away.
func TestAccountTakesTooLong(t *testing.T) {
	app := provider{late: 1 << 30}
	server := httptest.NewServer(&app)
	t.Cleanup(server.Close)
	entry := engine.Entry{App: "Loader", What: "your login", Post: "/login", Asked: true, Body: json.RawMessage(`{}`), List: "/settings", Each: ".", Same: []pack.Test{{At: "account", Is: true}}}
	out, _ := carry(t, t.Context(), change.Build(change.Plan{Done: "Done.", Steps: []engine.Step{{Do: engine.Add, Container: "loader", Entry: &entry}}}), change.Changer{
		Look: inTurn(report()),
		Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil },
	})
	server.Close()
	if out.Result != history.Worked || len(out.Left) != 1 || !strings.Contains(out.Left[0], "Loader answered with HTTP status 503") {
		t.Errorf("got %+v", out)
	}
}
