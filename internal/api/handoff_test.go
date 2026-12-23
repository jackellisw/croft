package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/overview"
)

func TestHandoff(t *testing.T) {
	const problem, job = `{"problem":"films/running"}`, `{"job":"1f2e"}`
	failed := &api.Job{Plan: "1f2e", Title: "Update Films"}
	tests := []struct {
		name, method, body string
		job                *api.Job
		header             map[string]string
		fails              error
		status             int
		want               string
	}{
		{name: "a problem", body: problem, status: 200, want: `{"text":"Help me with films/running","note":""}`},
		{name: "a job", body: job, job: failed, status: 200, want: `{"text":"Help me with Update Films","note":"Read it first."}`},
		{name: "a job that Croft forgot", body: job, status: 409, want: "doesn't have this job"},
		{name: "another job", body: job, job: &api.Job{Plan: "3c4d"}, status: 409, want: "doesn't have this job"},
		{name: "nothing", body: `{}`, status: 409, want: "Choose one"},
		{name: "both", body: `{"problem":"films/running","job":"1f2e"}`, job: failed, status: 409, want: "Choose one"},
		{name: "a problem that is gone", body: problem, fails: api.Refusal("It is gone."), status: 409, want: "It is gone."},
		{name: "nonsense", body: `films`, status: 400, want: "didn't understand"},
		{name: "a link", method: "GET", status: 404},
		{name: "another website", body: problem, header: map[string]string{"Sec-Fetch-Site": "cross-site"}, status: 403},
		{name: "another website in an old browser", body: problem, header: map[string]string{"Origin": "https://evil.example"}, status: 403},
		{name: "a name that points here", body: problem, header: map[string]string{"Host": "evil.example"}, status: 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.method == "" {
				tt.method = "POST"
			}
			r := httptest.NewRequestWithContext(t.Context(), tt.method, "/api/handoff", strings.NewReader(tt.body))
			r.Host = "localhost:4747"
			for name, value := range tt.header {
				if name == "Host" {
					r.Host = value
				}
				r.Header.Set(name, value)
			}
			w := httptest.NewRecorder()
			api.Handler(nil, nil, &clerk{job: tt.job}, shelf{tt.fails}, nil, fstest.MapFS{}).ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
			if tt.status == 403 && strings.Contains(w.Body.String(), "Help me") {
				t.Error("somebody else got the text")
			}
		})
	}
}

// locked is a door that nobody has a key for.
type locked struct{ api.Door }

func (locked) Enter(r *http.Request) (context.Context, error) {
	return r.Context(), api.ErrSignIn
}

func TestHandoffNeedsTheSignIn(t *testing.T) {
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/handoff", strings.NewReader(`{"problem":"films/running"}`))
	w := httptest.NewRecorder()
	api.Handler(nil, nil, nil, shelf{}, locked{}, fstest.MapFS{}).ServeHTTP(w, r)
	if w.Code != 401 || strings.Contains(w.Body.String(), "Help me") {
		t.Errorf("somebody without a sign-in got %d %q", w.Code, w.Body)
	}
}

// The text takes a whole check, so it waits for one that runs already.
func TestHandoffWaitsForACheck(t *testing.T) {
	began, end := make(chan bool), make(chan bool)
	var over atomic.Bool
	h := api.Handler(nil, func(context.Context, bool) (overview.Picture, error) {
		began <- true
		<-end
		over.Store(true)
		return overview.Picture{}, nil
	}, nil, shelf{}, nil, fstest.MapFS{})
	ask := func(path, body string) {
		r := httptest.NewRequestWithContext(t.Context(), "POST", path, strings.NewReader(body))
		r.Host = "localhost"
		h.ServeHTTP(httptest.NewRecorder(), r)
	}
	go ask("/api/picture", `{}`)
	<-began
	told := make(chan bool)
	go func() {
		ask("/api/handoff", `{"problem":"films/running"}`)
		told <- over.Load()
	}()
	end <- true
	if !<-told {
		t.Error("two checks ran at once")
	}
}
