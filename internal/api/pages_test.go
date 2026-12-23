package api_test

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

type shelf struct{ fails error }

func (s shelf) Try(context.Context) (api.Try, error) {
	return api.Try{With: &api.Server{Name: "Another Server", Told: api.Unknown}}, s.fails
}

func (s shelf) Owner(context.Context) (*api.Owner, error) {
	return &api.Owner{Name: "Films", Parts: []string{"Make it yours"}}, s.fails
}

func (s shelf) OpenOwner(context.Context) (api.OwnerVisit, error) {
	return api.OwnerVisit{Visit: "one", Page: "https://maker.example/in", State: "waiting"}, s.fails
}

func (s shelf) AskOwner(_ context.Context, visit string) (api.OwnerVisit, error) {
	return api.OwnerVisit{Visit: visit, State: "done"}, s.fails
}

func (s shelf) Connected(context.Context) ([]api.Connected, error) {
	return []api.Connected{{App: "films", To: []string{"finder"}, Missing: []string{}, Added: []string{}}}, s.fails
}

func (s shelf) Open(context.Context) (api.Opening, error) {
	return api.Opening{Apps: []api.OpenApp{{Container: "films", Name: "Films"}}, Stay: []api.OpenApp{}}, s.fails
}

func (s shelf) TryFilm(context.Context) error { return s.fails }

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

func (s shelf) Performance(context.Context) (api.Performance, error) {
	return api.Performance{Film: "Sintel"}, s.fails
}

func (s shelf) TestSpeed(context.Context) (api.Performance, error) {
	return api.Performance{Film: "Tested"}, s.fails
}

func (s shelf) Warm(context.Context) (api.Warm, error) {
	return api.Warm{Shown: true, Films: []api.WarmFilm{}}, s.fails
}

func (s shelf) SetWarm(_ context.Context, wish api.WarmWish) (api.Warm, error) {
	return api.Warm{WarmWish: wish}, s.fails
}

func (s shelf) Several(context.Context) (api.Several, error) {
	return api.Several{Container: "media", Apps: 3}, s.fails
}

func (s shelf) Move(context.Context) (api.Move, error) {
	return api.Move{Container: "media", Apps: []api.MoveApp{{Pack: "films", Name: "Films"}}}, s.fails
}

func (s shelf) TellProblem(_ context.Context, id string) (api.Handoff, error) {
	return api.Handoff{Text: "Help me with " + id}, s.fails
}

func (s shelf) TellJob(_ context.Context, job api.Job) (api.Handoff, error) {
	return api.Handoff{Text: "Help me with " + job.Title, Note: "Read it first."}, s.fails
}

// slow is a shelf whose speed test goes on until somebody ends it.
type slow struct {
	shelf
	began, end chan struct{}
}

func (s slow) TestSpeed(ctx context.Context) (api.Performance, error) {
	s.began <- struct{}{}
	select {
	case <-s.end:
		return api.Performance{}, nil
	case <-ctx.Done():
		return api.Performance{}, ctx.Err()
	}
}

func TestOneSpeedTestAtATime(t *testing.T) {
	s := slow{began: make(chan struct{}, 1), end: make(chan struct{})}
	looked := make(chan bool, 1)
	h := api.Handler(nil, func(_ context.Context, readMedia bool) (overview.Picture, error) {
		looked <- readMedia
		return overview.Picture{}, nil
	}, nil, s, nil, fstest.MapFS{})
	ask := func(ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
		r.Host = "localhost"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	running := func() bool {
		return strings.Contains(ask(t.Context(), "GET", "/api/performance", "").Body.String(), `"running":true`)
	}
	const yes = `{"read_media":true}`
	ctx, leave := context.WithCancel(t.Context())
	first := make(chan int)
	go func() { first <- ask(ctx, "POST", "/api/speed", yes).Code }()
	<-s.began
	if !running() {
		t.Error("nothing says that a test runs")
	}
	if w := ask(t.Context(), "POST", "/api/speed", yes); w.Code != 409 {
		t.Errorf("a second test got %d", w.Code)
	}
	// An ordinary check doesn't read a film, so it needn't wait.
	if ask(t.Context(), "POST", "/api/picture", `{}`); <-looked {
		t.Error("the check read a film")
	}
	leave() // The person closes the page.
	if code := <-first; code != 409 {
		t.Errorf("the test that was left got %d", code)
	}
	if running() {
		t.Error("the test goes on for nobody")
	}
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
		{name: "the speed", method: "GET", path: "/api/performance", status: 200, want: `"film":"Sintel","running":false`},
		{name: "a speed test", method: "POST", path: "/api/speed", body: `{"read_media":true}`, status: 200, want: `"film":"Tested"`},
		{name: "a speed test that nobody allowed", method: "POST", path: "/api/speed", body: `{}`, status: 409, want: "Allow that first"},
		{name: "a speed test through a link", method: "GET", path: "/api/speed", status: 404},
		{name: "a speed test for another website", method: "POST", path: "/api/speed", body: `{"read_media":true}`, site: "cross-site", status: 403},
		{name: "a container with several apps", method: "GET", path: "/api/several", status: 200, want: `{"container":"media","apps":3,"moved":false,"unsure":false}`},
		{name: "what can move out of it", method: "GET", path: "/api/move", status: 200, want: `"apps":[{"pack":"films","name":"Films","what":""}]`},
		{name: "a move by looking", method: "POST", path: "/api/move", status: 405},
		{name: "the warm up", method: "GET", path: "/api/warm", status: 200, want: `{"shown":true,"can":false,"line":"","on":false,"limit":0,"used":"","films":[]}`},
		{name: "switching the warm up on", method: "POST", path: "/api/warm", body: `{"on":true,"limit":5}`, status: 200, want: `"on":true,"limit":5`},
		{name: "a warm up that can't help", method: "POST", path: "/api/warm", body: `{"on":true}`, fails: api.Refusal("It keeps nothing."), status: 409, want: "It keeps nothing."},
		{name: "the warm up for another website", method: "POST", path: "/api/warm", body: `{"on":true}`, site: "cross-site", status: 403},
		{name: "another media server", method: "GET", path: "/api/try", status: 200, want: `"with":{"pack":"","name":"Another Server","container":"","port":0,"titles":null,"told":"unknown","tested":null}`},
		{name: "a film to test it", method: "POST", path: "/api/try/film", body: `{"read_media":true}`, status: 200, want: `"with":{`},
		{name: "a film that nobody allowed", method: "POST", path: "/api/try/film", body: `{}`, status: 409, want: "Allow that first"},
		{name: "a film that doesn't start", method: "POST", path: "/api/try/film", body: `{"read_media":true}`, fails: api.Refusal("It can't read it."), status: 409, want: "It can't read it."},
		{name: "a film through a link", method: "GET", path: "/api/try/film", status: 404},
		{name: "a film for another website", method: "POST", path: "/api/try/film", body: `{"read_media":true}`, site: "cross-site", status: 403},
		{name: "who has to sign in", method: "GET", path: "/api/owner", status: 200, want: `"parts":["Make it yours"],"signed":false`},
		{name: "a sign-in", method: "POST", path: "/api/owner/open", body: `{}`, status: 200, want: `{"visit":"one","page":"https://maker.example/in","state":"waiting"}`},
		{name: "how a sign-in goes", method: "POST", path: "/api/owner/ask", body: `{"visit":"one"}`, status: 200, want: `{"visit":"one","state":"done"}`},
		{name: "a sign-in that nothing waits for", method: "POST", path: "/api/owner/open", body: `{}`, fails: api.Refusal("Nothing waits."), status: 409, want: "Nothing waits."},
		{name: "a sign-in for another website", method: "POST", path: "/api/owner/open", body: `{}`, site: "cross-site", status: 403},
		{name: "a sign-in through a link", method: "GET", path: "/api/owner/open", status: 404},
		{name: "the connections", method: "GET", path: "/api/connected", status: 200, want: `{"app":"films","to":["finder"],"missing":[],"added":[],"shortcut":null}`},
		{name: "who can open the apps", method: "GET", path: "/api/open", status: 200, want: `{"why":"","apps":[{"container":"films","pack":"","name":"Films"}],"stay":[]}`},
		{name: "a trial by looking", method: "POST", path: "/api/try", status: 405},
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
			api.Handler(nil, nil, nil, shelf{tt.fails}, nil, fstest.MapFS{}).ServeHTTP(w, r)
			if w.Code != tt.status || !strings.Contains(w.Body.String(), tt.want) {
				t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, tt.status, tt.want)
			}
		})
	}
}
