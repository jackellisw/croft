package api_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/pack"
)

type shelf struct{ fails error }

func (s shelf) Activity(context.Context) ([]api.Event, error) {
	return []api.Event{{ID: 7, Steps: []api.EventStep{}}}, s.fails
}

func (s shelf) Catalog(context.Context) ([]api.CatalogApp, error) {
	return []api.CatalogApp{{Pack: "films", Support: api.ChecksOnly}}, s.fails
}

func (s shelf) Storage(context.Context) (api.Storage, error) {
	return api.Storage{Disks: []api.Disk{{Path: "/srv", Used: 1, Free: 2}}}, s.fails
}

func (s shelf) Settings(context.Context) (api.Settings, error) {
	return api.Settings{Password: true, Keys: []api.AppKey{{App: "films", State: "saved"}}}, s.fails
}

func (s shelf) Requests(context.Context) (api.Requests, error) {
	return api.Requests{Kinds: []pack.Kind{pack.Film}, Items: []api.Request{{Kind: pack.Film, Title: "Sintel", Year: 2010, Health: api.OK}}}, s.fails
}

func (s shelf) Request(_ context.Context, kind pack.Kind, title string) (api.Journey, error) {
	return api.Journey{Kind: kind, Title: title + " (2010)"}, s.fails
}

func TestPages(t *testing.T) {
	tests := []struct {
		name, method, path, body, site string
		fails                          error
		status                         int
		want                           string
	}{
		{name: "the history", method: "GET", path: "/api/activity", status: 200, want: `[{"id":7,`},
		{name: "the catalogue", method: "GET", path: "/api/catalog", status: 200, want: `[{"pack":"films",`},
		{name: "the disks", method: "GET", path: "/api/storage", status: 200, want: `{"disks":[{"path":"/srv","used":1,"free":2}]`},
		{name: "the settings", method: "GET", path: "/api/settings", status: 200, want: `{"password":true,"keys":[{"app":"films",`},
		{name: "the requests", method: "GET", path: "/api/requests", status: 200, want: `{"why":"","kinds":["film"],"items":[{"kind":"film","title":"Sintel","year":2010,"health":"ok",`},
		{name: "one film", method: "POST", path: "/api/request", body: `{"kind":"film","title":"Sintel"}`, status: 200, want: `{"kind":"film","title":"Sintel (2010)",`},
		{name: "no title", method: "POST", path: "/api/request", body: `{}`, fails: api.Refusal("Type a title."), status: 409, want: "Type a title."},
		{name: "nonsense", method: "POST", path: "/api/request", body: `Sintel`, status: 400, want: "didn't understand"},
		{name: "the old list of films", method: "GET", path: "/api/films", status: 404},
		{name: "one film for another website", method: "POST", path: "/api/request", body: `{"title":"Sintel"}`, site: "cross-site", status: 403},
		{name: "a fault", method: "GET", path: "/api/activity", fails: errors.New("the disk is broken"), status: 500, want: `"error":"the disk is broken"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, strings.NewReader(tt.body))
			r.Host = "localhost:4747"
			if tt.site != "" {
				r.Header.Set("Sec-Fetch-Site", tt.site)
			}
			w := httptest.NewRecorder()
			api.Handler(nil, nil, nil, shelf{tt.fails}, fstest.MapFS{}).ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
		})
	}
}
