package api_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/overview"
)

func TestHandler(t *testing.T) {
	page := fstest.MapFS{"index.html": {Data: []byte("the page")}}
	tests := []struct {
		name, method, path, body string
		header                   map[string]string
		status                   int
		want                     string
		checks                   string
	}{
		{name: "the page", method: "GET", path: "/", status: 200, want: "the page"},
		{name: "a check", method: "POST", path: "/api/check", body: `{}`, status: 200, want: `"headline":["All good."]`, checks: "free"},
		{name: "a check that reads media", method: "POST", path: "/api/check", body: `{"read_media":true}`, status: 200, want: "All good", checks: "media"},
		{name: "a check from Croft's page", method: "POST", path: "/api/check", body: `{}`, header: map[string]string{"Sec-Fetch-Site": "same-origin"}, status: 200, checks: "free"},
		{name: "a check from another website", method: "POST", path: "/api/check", body: `{"read_media":true}`, header: map[string]string{"Sec-Fetch-Site": "cross-site"}, status: 403},
		{name: "a check from another website in an old browser", method: "POST", path: "/api/check", body: `{}`, header: map[string]string{"Origin": "https://evil.example"}, status: 403},
		{name: "a website whose name points here", method: "GET", path: "/", header: map[string]string{"Host": "evil.example:4747"}, status: 403},
		{name: "a check through a name that points here", method: "POST", path: "/api/check", body: `{}`, header: map[string]string{"Host": "evil.example"}, status: 403},
		{name: "a check by GET, such as an image tag", method: "GET", path: "/api/check", status: 404},
		{name: "a picture", method: "POST", path: "/api/picture", body: `{}`, status: 200, want: `"headline":"Everything works"`, checks: "picture"},
		{name: "a picture that reads media", method: "POST", path: "/api/picture", body: `{"read_media":true}`, status: 200, checks: "picture with media"},
		{name: "a picture from another website", method: "POST", path: "/api/picture", body: `{"read_media":true}`, header: map[string]string{"Sec-Fetch-Site": "cross-site"}, status: 403},
		{name: "nonsense", method: "POST", path: "/api/check", body: `nonsense`, status: 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checks := ""
			handler := api.Handler(func(_ context.Context, readMedia bool) (overview.Overview, error) {
				checks += map[bool]string{false: "free", true: "media"}[readMedia]
				return overview.Overview{Headline: []string{"All good."}}, nil
			}, func(_ context.Context, readMedia bool) (overview.Picture, error) {
				checks += map[bool]string{false: "picture", true: "picture with media"}[readMedia]
				return overview.Picture{Headline: "Everything works"}, nil
			}, nil, nil, nil, page)
			r := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, strings.NewReader(tt.body))
			r.Host = "localhost:4747"
			for name, value := range tt.header {
				if name == "Host" {
					r.Host = value
					continue
				}
				r.Header.Set(name, value)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
			if checks != tt.checks {
				t.Errorf("checks run: %q, want %q", checks, tt.checks)
			}
			if w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Error("another website may read this")
			}
		})
	}
}

// Before a person has chosen a stack, there is nothing that Croft may check.
func TestHandlerRefusesACheck(t *testing.T) {
	no := fmt.Errorf("no: %w", api.Refusal("Choose a stack first."))
	handler := api.Handler(func(context.Context, bool) (overview.Overview, error) {
		return overview.Overview{}, no
	}, func(context.Context, bool) (overview.Picture, error) {
		return overview.Picture{}, no
	}, nil, shelf{no}, nil, fstest.MapFS{})
	for _, call := range []string{"POST /api/check", "POST /api/picture", "GET /api/storage", "GET /api/requests", "POST /api/request", "GET /api/settings"} {
		method, path, _ := strings.Cut(call, " ")
		r := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(`{}`))
		r.Host = "127.0.0.1:4747"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"Choose a stack first."`) {
			t.Errorf("%s: got %d %q", call, w.Code, w.Body)
		}
	}
}

func TestHandlerReportsAFailedCheck(t *testing.T) {
	handler := api.Handler(func(context.Context, bool) (overview.Overview, error) {
		return overview.Overview{}, errors.New("can't reach Docker")
	}, func(context.Context, bool) (overview.Picture, error) {
		return overview.Picture{}, errors.New("can't reach Docker")
	}, nil, nil, nil, fstest.MapFS{})
	for _, path := range []string{"/api/check", "/api/picture"} {
		r := httptest.NewRequestWithContext(t.Context(), "POST", path, strings.NewReader(`{}`))
		r.Host = "127.0.0.1:4747"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusInternalServerError || !strings.Contains(w.Body.String(), "can't reach Docker") {
			t.Errorf("%s: got %d %q", path, w.Code, w.Body)
		}
	}
}
