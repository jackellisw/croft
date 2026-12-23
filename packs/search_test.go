package packs_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// These answers follow the apps' source code at the versions in the packs.
// Nobody has tried a search on the real apps yet.

func jsonOf(t *testing.T, text string) any {
	t.Helper()
	var doc any
	if err := json.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// searchable is an app with one item that it has found nothing for.
type searchable struct {
	app, item string
	// one is the path of the item, all the path of the list, and queue that of the downloads.
	one, all, queue string
	// around is what the app writes around a list of items, and around its queue.
	around, aroundQueue string
	// of is what a download calls the item.
	of                    string
	kind                  pack.Kind
	title, id, say, sends string
	took, refused         string
}

func (s searchable) stack(item, queue string) *finderStack {
	put := func(around, list string) string { return strings.Replace(around, "LIST", list, 1) }
	over := map[string]string{s.one: item, s.all: put(s.around, item), s.queue: put(s.aroundQueue, queue)}
	return &finderStack{answers: map[string]map[string]string{s.app: map[string]func() map[string]string{
		"radarr":   func() map[string]string { return arr("Radarr", over) },
		"sonarr":   func() map[string]string { return arr("Sonarr", over) },
		"lidarr":   func() map[string]string { return lidarr(over) },
		"chaptarr": func() map[string]string { return chaptarr(over) },
		"bindery":  func() map[string]string { return bindery(over) },
	}[s.app]()}}
}

func searchables() []searchable {
	const (
		took    = `{"id":12,"name":"X","commandName":"X","status":"queued","queued":"2026-12-22T10:00:00Z","trigger":"manual"}`
		refused = `{"id":12,"name":"X","status":"aborted"}`
		list    = "[LIST]"
	)
	seven := func(s searchable) searchable {
		s.around, s.aroundQueue, s.id, s.took, s.refused = list, list, "7", took, refused
		return s
	}
	series := seven(searchable{app: "sonarr", item: pioneer(6, 4), one: "/api/v3/series/3", all: "/api/v3/series", queue: "/api/v3/queue/details", of: `"episodeHasFile":false,"seriesId"`, kind: pack.TV,
		title: "Pioneer One (2010)", say: "Ask Sonarr to search for the missing episodes.", sends: `POST /api/v3/command to container sonarr, with {"name":"MissingEpisodeSearch","seriesId":3}`})
	series.id = "3"
	return []searchable{
		seven(searchable{app: "radarr", item: sintel + "}", one: "/api/v3/movie/7", all: "/api/v3/movie", queue: "/api/v3/queue/details", of: `"movieId"`, kind: pack.Film,
			title: "Sintel (2010)", say: "Ask Radarr to search again.", sends: `POST /api/v3/command to container radarr, with {"movieIds":[7],"name":"MoviesSearch"}`}),
		series,
		seven(searchable{app: "lidarr", item: album(7, ghosts, "Nine Inch Nails", "2008-03-02T00:00:00Z", true, 36, 0), one: "/api/v1/album/7", all: "/api/v1/album", queue: "/api/v1/queue/details", of: `"albumId"`, kind: pack.Album,
			title: "Ghosts I-IV (2008)", say: "Ask Lidarr to search again.", sends: `POST /api/v1/command to container lidarr, with {"albumIds":[7],"name":"AlbumSearch"}`}),
		seven(searchable{app: "chaptarr", item: chapBook(7, 70, "Frankenstein", "ebook", "1818-01-01T00:00:00Z", true, false), one: "/api/v1/book/7", all: "/api/v1/book", queue: "/api/v1/queue/details", of: `"bookId"`, kind: pack.Book,
			title: "Frankenstein (1818)", say: "Ask Chaptarr to search again.", sends: `POST /api/v1/command to container chaptarr, with {"bookIds":[7],"name":"BookSearch"}`}),
		{
			app: "bindery", item: binBook(7, "Frankenstein", `"1818-01-01T00:00:00Z"`, "wanted", "ebook", ","+nothingFor), one: "/api/v1/book/7", all: "/api/v1/book", queue: "/api/queue", of: `"bookId"`, kind: pack.Book,
			around: `{"items":[LIST],"total":1}`, aroundQueue: `{"records":[LIST]}`, id: "7",
			title: "Frankenstein (1818)", say: "Ask Bindery to search again.", sends: `POST /api/v1/book/bulk to container bindery, with {"action":"search","ids":[7]}`,
			took: `{"results":{"7":{"ok":true,"queued":true,"runId":"a"}}}`, refused: `{"results":{"7":{"ok":false,"error":"Automatic grabbing is off","code":"auto_grab_disabled"}}}`,
		},
	}
}

func TestSearchAgainWithRealPacks(t *testing.T) {
	for _, s := range searchables() {
		t.Run(s.app, func(t *testing.T) {
			stack := s.stack(s.item, "")
			found := stack.follow(t, s.kind, s.title)
			if found.Search != s.app+"/"+s.id {
				t.Fatalf("the page can search for %q: %+v", found.Search, found)
			}
			step, err := engine.SearchFor(t.Context(), stack.config(t), found.Search)
			if err != nil {
				t.Fatal(err)
			}
			if step.Say() != s.say || step.Search.Item != s.title || !strings.HasPrefix(step.Command(), s.sends+".") {
				t.Errorf("got %q and %q", step.Say(), step.Command())
			}
			// One entry is enough here, and some of these lists are long.
			for call := range stack.asked.times {
				if path, _, _ := strings.Cut(strings.TrimPrefix(call, s.app+" "), "?"); path == s.all {
					t.Errorf("Croft asked for the whole list: %s", call)
				}
			}
			if ok, _ := step.Search.Accepted(jsonOf(t, s.took)); !ok {
				t.Error("the app took it")
			}
			if ok, _ := step.Search.Accepted(jsonOf(t, s.refused)); ok {
				t.Error("the app didn't take it")
			}
			if !step.Search.Still(jsonOf(t, s.item)) || len(step.Search.Same) < 2 {
				t.Errorf("Croft doesn't know the item again by %+v", step.Search.Same)
			}
			unwanted := s.stack(strings.Replace(s.item, `"monitored":true`, `"monitored":false`, 1), "")
			if _, err := engine.SearchFor(t.Context(), unwanted.config(t), found.Search); !isRefusal(err) {
				t.Errorf("nobody wants it, and Croft would search: %v", err)
			}
		})
	}
}

// After a failure, most of these apps search again by themselves. A new search
// helps only in the one that waits.
func TestTryAgainAfterADownload(t *testing.T) {
	for _, s := range searchables() {
		for name, rest := range map[string]string{
			"failed":      `"status":"failed","trackedDownloadStatus":"error","size":100,"sizeleft":0`,
			"downloading": moving,
			"stuck":       `"status":"importBlocked","trackedDownloadStatus":"warning","size":100,"sizeleft":0`,
		} {
			stack := s.stack(s.item, `{"id":1,`+s.of+`:`+s.id+`,`+rest+`}`)
			if s.app == "sonarr" {
				// The whole series is one download here, so nothing is left to search for.
				stack = s.stack(pioneer(1, 0), `{"id":1,`+s.of+`:`+s.id+`,"episodeId":102,`+rest+`}`)
			}
			want := ""
			if s.app == "bindery" && name == "failed" {
				want = "bindery/7"
			}
			if got := stack.follow(t, s.kind, s.title).Search; got != want {
				t.Errorf("%s, %s: got %q, want %q", s.app, name, got, want)
			}
		}
	}
}

// From the plan to the app, with the real pack: one yes is one search.
func TestSearchReachesTheApp(t *testing.T) {
	for _, s := range searchables() {
		t.Run(s.app, func(t *testing.T) {
			stack := s.stack(s.item, "")
			cfg := stack.config(t)
			post := "/" + strings.SplitN(strings.Fields(s.sends)[1], "/", 2)[1]
			stack.answers[s.app][post] = s.took
			again := func(ctx context.Context) (change.Plan, error) {
				step, err := engine.SearchFor(ctx, cfg, s.app+"/"+s.id)
				if err != nil {
					return change.Plan{}, err
				}
				return change.Search(step), nil
			}
			plan, err := again(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			password := filepath.Join(dir, "password.json")
			approvaltest.Save(t, password, "a good one")
			yes, err := approval.Give(password, "a good one", plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			log, err := history.Open(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = log.Close() }()
			out, err := change.Changer{
				Look: func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
				Open: func(ctx context.Context, container string) (engine.Door, error) {
					return engine.Open(ctx, cfg, container)
				},
				Log: log, Tell: func(string) {}, Settle: time.Second, Pause: time.Millisecond, Down: time.Second,
			}.Apply(t.Context(), plan.ID, again, yes)
			if err != nil || out.Result != history.Worked {
				t.Fatalf("got %+v, %v", out, err)
			}
			if times := stack.asked.times[s.app+" "+post]; times != 1 {
				t.Errorf("Croft asked for %d searches: %v", times, stack.asked.times)
			}
		})
	}
}

func isRefusal(err error) bool {
	_, ok := errors.AsType[engine.Refusal](err)
	return ok
}

// A pack that finds things says how to search again, or why it can't is in the list here.
func TestEveryFinderCanSearch(t *testing.T) {
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	var without []string
	for _, p := range all {
		if p.Job.Finds() && !slices.ContainsFunc(p.Follow, func(f pack.Follow) bool { return f.Search != nil }) {
			without = append(without, p.ID)
		}
	}
	// It takes its key only in the address, so Croft follows nothing through it.
	if !slices.Equal(without, []string{"lazylibrarian"}) {
		t.Errorf("no search in %q", without)
	}
}
