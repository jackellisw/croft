package change_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

// Two kinds of app take several accounts. One replaces its whole list at once.
// The other takes a web form with the key in it, and answers with 200 whatever happens.
type several struct {
	form   bool
	hosts  []string
	names  map[string]string // By host, the app's own name for the account.
	refuse string
	// loses means that the app says yes and saves nothing.
	loses bool
	saw   []string
}

const (
	loginPassword = "correct+horse&1"
	appKey        = "0123456789abcdef"
)

func (a *several) list() any {
	entries := []any{}
	for _, host := range a.hosts {
		entries = append(entries, map[string]any{"host": host, "name": a.names[host], "password": "***"})
	}
	if a.form && len(entries) == 0 {
		return map[string]any{"config": map[string]any{}}
	}
	return map[string]any{"config": map[string]any{"servers": entries}}
}

func (a *several) add(host, name string) {
	if !a.loses && !slices.Contains(a.hosts, host) {
		a.hosts, a.names[host] = append(a.hosts, host), name
	}
}

func (a *several) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	say := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if a.form && r.URL.Query().Get("apikey") != appKey {
		say(map[string]any{"error": "API Key Incorrect"})
		return
	}
	mode := r.URL.Query().Get("mode")
	a.saw = append(a.saw, strings.TrimSpace(r.Method+" "+mode))
	switch {
	case r.Method == http.MethodGet:
		say(a.list())
	case r.Method == http.MethodPatch:
		var body struct {
			Servers []struct{ Host, Name, Password string }
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		a.hosts = nil
		for _, s := range body.Servers {
			a.add(s.Host, s.Name)
			if want := map[bool]string{true: loginPassword, false: "***"}[s.Host == "news.two.test"]; s.Password != want {
				a.saw = append(a.saw, "wrong password for "+s.Host)
			}
		}
	case mode == "test":
		ok := a.refuse == "" && r.FormValue("password") == loginPassword && r.FormValue("ssl") == "1"
		say(map[string]any{"value": map[string]any{"result": ok, "message": "Said: " + a.refuse}})
	case mode == "add":
		a.add(r.FormValue("host"), r.FormValue("keyword"))
		say(map[string]any{"status": true})
	case mode == "remove":
		a.hosts = slices.DeleteFunc(a.hosts, func(host string) bool { return a.names[host] == r.FormValue("keyword") })
		say(map[string]any{"status": true})
	}
}

func TestSeveralAccounts(t *testing.T) {
	entry := engine.Entry{
		App: "Loader", What: "your usenet provider news.two.test", Asked: true,
		List: "/servers", Each: "config.servers",
		Same: []pack.Test{{At: "host", Is: "news.two.test"}}, Ours: []pack.Test{{At: "name", Is: "croft-two"}},
	}
	replaces, form := entry, entry
	replaces.Patch = "/servers"
	replaces.Body = json.RawMessage(`{"servers":["{others}",{"host":"news.two.test","name":"croft-two","password":"{typed p.password}"}]}`)
	replaces.Drop = &engine.Drop{Method: http.MethodPatch, Path: "/servers", Body: json.RawMessage(`{"servers":["{others}"]}`)}
	form.Post, form.Form = "/api?mode=add", true
	form.Body = json.RawMessage(`{"keyword":"croft-two","host":"news.two.test","ssl":true,"password":"{typed p.password}"}`)
	form.None = &pack.Test{At: "config", Is: map[string]any{}}
	form.Drop = &engine.Drop{Method: http.MethodPost, Path: "/api?mode=remove", Body: json.RawMessage(`{"keyword":"croft-two"}`), Form: true}
	form.Try = &engine.Try{
		Post: "/api?mode=test", Form: true, Body: json.RawMessage(`{"host":"news.two.test","ssl":true,"password":"{typed p.password}"}`),
		Wrong: "value.message", Must: &pack.Test{At: "value.result", Is: true},
	}
	form.List = "/api?mode=list"

	const one, two = "news.one.test", "news.two.test"
	for name, tt := range map[string]struct {
		do    engine.Action
		app   several
		hosts []string
		say   string
	}{
		"the first one":        {engine.Add, several{form: true}, []string{two}, ""},
		"a second one":         {engine.Add, several{form: true, hosts: []string{one}}, []string{one, two}, ""},
		"beside the others":    {engine.Add, several{hosts: []string{one}}, []string{one, two}, ""},
		"a wrong password":     {engine.Add, several{form: true, refuse: "bad login " + loginPassword}, nil, "Said: bad login (hidden)"},
		"nothing is saved":     {engine.Add, several{form: true, loses: true}, nil, "doesn't have your usenet provider news.two.test now"},
		"one away with a form": {engine.Remove, several{form: true, hosts: []string{one, two}, names: map[string]string{two: "croft-two"}}, []string{one}, ""},
		"one away from a list": {engine.Remove, several{hosts: []string{one, two}, names: map[string]string{two: "croft-two"}}, []string{one}, ""},
		"not Croft's":          {engine.Remove, several{form: true, hosts: []string{two}, names: map[string]string{two: "mine"}}, []string{two}, ""},
		"not Croft's, a list":  {engine.Remove, several{hosts: []string{two}, names: map[string]string{two: "mine"}}, []string{two}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			app, e, door := tt.app, replaces, engine.Door{}
			if app.names == nil {
				app.names = map[string]string{}
			}
			if app.form {
				e, door = form, engine.Door{Param: "apikey", Value: appKey}
			}
			server := httptest.NewServer(&app)
			t.Cleanup(server.Close)
			door.URL = server.URL
			plan := change.Build(change.Plan{Title: "Build it.", Done: "Done.", Steps: []engine.Step{{Do: tt.do, Container: "loader", Entry: &e}}})
			var told []string
			out, kept := carry(t, t.Context(), plan, change.Changer{
				Look: inTurn(report()), Typed: map[string]string{"p.password": loginPassword},
				Open: func(context.Context, string) (engine.Door, error) { return door, nil },
				Tell: func(line string) { told = append(told, line) },
			})
			server.Close()
			left := strings.Join(out.Left, "\n")
			if out.Result != history.Worked || !slices.Equal(app.hosts, tt.hosts) || (left == "") != (tt.say == "") || !strings.Contains(left, tt.say) {
				t.Errorf("the app has %q, and Croft says %+v\n%q", app.hosts, out, app.saw)
			}
			all := fmt.Sprintf("%+v %+v %q %s", out, kept, told, kept[0].Plan)
			if strings.Contains(all, loginPassword) || strings.Contains(all, appKey) || strings.Contains(fmt.Sprint(app.saw), "wrong password") {
				t.Errorf("a secret went to the wrong place: %s\n%q", all, app.saw)
			}
		})
	}
}

// An address with a key in it must not get into an error, because errors are kept.
func TestKeyInAnAddress(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	entry := engine.Entry{App: "Loader", What: "your usenet provider", Post: "/api?mode=add", Asked: true, Body: json.RawMessage(`{}`), List: "/api?mode=list", Each: "."}
	out, kept := carry(t, t.Context(), change.Build(change.Plan{Done: "Done.", Steps: []engine.Step{{Do: engine.Add, Container: "loader", Entry: &entry}}}), change.Changer{
		Look: inTurn(report()),
		Open: func(context.Context, string) (engine.Door, error) {
			return engine.Door{URL: server.URL, Param: "apikey", Value: appKey}, nil
		},
	})
	if all := fmt.Sprintf("%+v %+v", out, kept); len(out.Left) != 1 || strings.Contains(all, appKey) {
		t.Errorf("got %s", all)
	}
}
