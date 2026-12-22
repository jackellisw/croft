package api_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/api"
)

type clerk struct {
	fails error
	asked api.Ask
	given [2]string
}

func (c *clerk) Plan(_ context.Context, ask api.Ask) (api.Plan, error) {
	c.asked = ask
	return api.Plan{ID: "1f2e"}, c.fails
}
func (c *clerk) Updates(context.Context) ([]api.Update, error) { return []api.Update{}, c.fails }
func (c *clerk) Approve(plan, password string) error {
	c.given = [2]string{plan, password}
	return c.fails
}
func (c *clerk) Job() *api.Job { return nil }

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
			api.Handler(nil, c, fstest.MapFS{}).ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
			if strings.Contains(w.Body.String(), "a good one") {
				t.Error("the answer repeats the password")
			}
			if reached := c.given != [2]string{}; reached != (tt.body == yes && tt.site == "") {
				t.Errorf("the password got through: %t", reached)
			}
			if tt.name == "a plan" && c.asked != (api.Ask{Kind: "fix", Of: "films/running", Reads: true}) {
				t.Errorf("asked for %+v", c.asked)
			}
		})
	}
}
