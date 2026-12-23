package api_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/api"
)

type clerk struct {
	fails error
	asked api.Ask
	given [2]string
	chose string
	job   *api.Job
}

func (c *clerk) Plan(_ context.Context, ask api.Ask) (api.Plan, error) {
	c.asked = ask
	return api.Plan{ID: "1f2e"}, c.fails
}
func (c *clerk) Updates(context.Context) ([]api.Update, error) { return []api.Update{}, c.fails }
func (c *clerk) Approve(_ context.Context, plan, password string, _ map[string]string) error {
	c.given = [2]string{plan, password}
	return c.fails
}
func (c *clerk) SetPassword(_ context.Context, current, next string) error {
	c.given = [2]string{current, next}
	return c.fails
}
func (c *clerk) SaveKey(_ context.Context, container, key string) error {
	c.given = [2]string{container, key}
	return c.fails
}
func (c *clerk) Job() *api.Job { return c.job }
func (c *clerk) Scope(context.Context) (api.Scope, error) {
	return api.Scope{Chosen: c.chose, Stacks: []api.Stack{{Name: "media", Apps: 2, Folder: "/srv/media"}}}, nil
}
func (c *clerk) Choose(_ context.Context, name string) error {
	if c.fails == nil {
		c.chose = name
	}
	return c.fails
}
func (c *clerk) Choices(context.Context) (api.Choices, error) {
	return api.Choices{Folder: "/srv/media"}, c.fails
}

// Neither the password nor a key may come back, and no website may send one.
func TestSecrets(t *testing.T) {
	const password, key = `{"current":"the old one","next":"a good one"}`, `{"app":"films","key":"a good one"}`
	tests := []struct {
		name, path, body, site string
		fails                  error
		status                 int
		want                   string
		reached                bool
	}{
		{name: "a new password", path: "/api/password", body: password, status: 200, want: "null", reached: true},
		{name: "a wrong password", path: "/api/password", body: password, fails: api.ErrWrongPassword, status: 403, want: "Nothing has changed", reached: true},
		{name: "a password from another website", path: "/api/password", body: password, site: "cross-site", status: 403},
		{name: "a password from another app on this machine", path: "/api/password", body: password, site: "same-site", status: 403},
		{name: "a new key", path: "/api/key", body: key, status: 200, want: "null", reached: true},
		{name: "a wrong key", path: "/api/key", body: key, fails: api.Refusal("Films doesn't accept that key."), status: 409, want: "doesn't accept", reached: true},
		{name: "a key from another website", path: "/api/key", body: key, site: "cross-site", status: 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &clerk{fails: tt.fails}
			r := httptest.NewRequestWithContext(t.Context(), "POST", tt.path, strings.NewReader(tt.body))
			r.Host = "localhost:4747"
			if tt.site != "" {
				r.Header.Set("Sec-Fetch-Site", tt.site)
			}
			w := httptest.NewRecorder()
			api.Handler(nil, nil, c, nil, nil, fstest.MapFS{}).ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) || strings.Contains(w.Body.String(), " one") {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
			if reached := c.given[1] == "a good one"; reached != tt.reached {
				t.Errorf("it got through: %t", reached)
			}
		})
	}
}

func TestWork(t *testing.T) {
	const yes = `{"plan":"1f2e","password":"a good one"}`
	tests := []struct {
		name, method, path, body, site string
		fails                          error
		status                         int
		want                           string
	}{
		{name: "a plan", method: "POST", path: "/api/plan", body: `{"kind":"fix","of":"films/running","reads":true}`, status: 200, want: `"id":"1f2e"`},
		{name: "a reason not to", method: "POST", path: "/api/plan", body: `{}`, fails: api.Refusal("It is fixed."), status: 409, want: "It is fixed."},
		{name: "a fault", method: "POST", path: "/api/updates", fails: errors.New("no Docker"), status: 500, want: "no Docker"},
		{name: "a yes", method: "POST", path: "/api/approve", body: yes, status: 200, want: "null"},
		{name: "a wrong password", method: "POST", path: "/api/approve", body: yes, fails: api.ErrWrongPassword, status: 403, want: "Nothing has changed"},
		{name: "a yes from another website", method: "POST", path: "/api/approve", body: yes, site: "cross-site", status: 403},
		{name: "a yes in an address", method: "GET", path: "/api/approve?plan=1f2e&password=a", status: 404},
		{name: "what a new stack can have", method: "GET", path: "/api/setup", status: 200, want: `"folder":"/srv/media"`},
		{name: "a new stack", method: "POST", path: "/api/plan", body: `{"kind":"setup","setup":{"folder":"/srv/media","apps":["films"],"typed":{"tunnel":"` + strings.Repeat("x", 9000) + `"}}}`, status: 200, want: `"id":"1f2e"`},
		{name: "a file that is far too big", method: "POST", path: "/api/plan", body: `{"kind":"` + strings.Repeat("x", 70000) + `"}`, status: 400},
		{name: "which stack", method: "GET", path: "/api/scope", status: 200, want: `{"chosen":"","built":false,"stacks":[{"name":"media","apps":2,"folder":"/srv/media"}]}`},
		{name: "a choice", method: "POST", path: "/api/scope", body: `{"name":"media"}`, status: 200, want: `{"chosen":"media",`},
		{name: "a choice that isn't there", method: "POST", path: "/api/scope", body: `{"name":"x"}`, fails: api.Refusal("There is no such stack."), status: 409, want: "There is no such stack."},
		{name: "a choice from another website", method: "POST", path: "/api/scope", body: `{"name":"media"}`, site: "cross-site", status: 403},
		{name: "no job", method: "GET", path: "/api/job", status: 200, want: "null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &clerk{fails: tt.fails}
			r := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, strings.NewReader(tt.body))
			r.Host = "localhost:4747"
			if tt.site != "" {
				r.Header.Set("Sec-Fetch-Site", tt.site)
			}
			w := httptest.NewRecorder()
			api.Handler(nil, nil, c, nil, nil, fstest.MapFS{}).ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
			if strings.Contains(w.Body.String(), "a good one") {
				t.Error("the answer repeats the password")
			}
			if reached := c.given != [2]string{}; reached != (tt.body == yes && tt.site == "") {
				t.Errorf("the password got through: %t", reached)
			}
			if tt.name == "a plan" && !reflect.DeepEqual(c.asked, api.Ask{Kind: "fix", Of: "films/running", Reads: true}) {
				t.Errorf("asked for %+v", c.asked)
			}
			if s := c.asked.Setup; tt.name == "a new stack" && (s == nil || s.Folder != "/srv/media" || s.Apps[0] != "films" || len(s.Typed["tunnel"]) != 9000) {
				t.Errorf("asked for %+v", s)
			}
		})
	}
}
