package packs_test

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// These answers follow the apps' source code at the versions in the packs. The
// rig checks the calls against the real apps.

// album is an entry in Lidarr's list. Rest goes at the end.
func album(id int, title, artist, out string, monitored bool, wanted, here int) string {
	return fmt.Sprintf(`{"id":%d,"title":%q,"foreignAlbumId":"release-group-%d","artistId":1,"monitored":%t,"releaseDate":%q,"albumType":"Album",
		"artist":{"id":1,"artistName":%q,"monitored":true,"added":"2026-12-01T10:00:00Z"},"releases":[{"id":9,"title":"Another edition"}],
		"statistics":{"trackFileCount":%d,"trackCount":%d,"totalTrackCount":36,"sizeOnDisk":0,"percentOfTracks":0}}`, id, title, id, monitored, out, artist, here, wanted)
}

// chapBook is an entry in Chaptarr's list. A book to read and one to hear have the same number.
func chapBook(id, number int, title, form, out string, monitored, here bool) string {
	return fmt.Sprintf(`{"id":%d,"title":%q,"foreignBookId":"hc:%d","mediaType":%q,"monitored":%t,"hasFiles":%t,"releaseDate":%q,"added":"2026-12-02T10:00:00Z",
		"author":{"authorName":"Mary Shelley","monitored":true,"ebookMonitored":true}}`, id, title, number, form, monitored, here, out)
}

// binBook is an entry in both of Bindery's lists. More goes in at the end.
func binBook(id int, title, out, status, form, more string) string {
	return fmt.Sprintf(`{"id":%d,"foreignBookId":"OL%dW","title":%q,"originalTitle":"","releaseDate":%s,"monitored":true,"status":%q,"mediaType":%q,
		"createdAt":"2026-12-03T10:00:00Z","author":{"id":1,"authorName":"Mary Shelley","monitored":false}%s}`, id, id, title, out, status, form, more)
}

const (
	ghosts     = "Ghosts I-IV"
	moving     = `"status":"downloading","trackedDownloadStatus":"ok","trackedDownloadState":"downloading","statusMessages":[],"size":100,"sizeleft":60`
	nothingFor = `"ebookFilePath":"","audiobookFilePath":""`
)

// A finderStack is a stack with the apps in answers, by their pack. asked counts the calls.
type finderStack struct {
	answers map[string]map[string]string
	asked   *calls
}

// Each app that these tests know, with its address and how it gets its key.
var finders = map[string]struct{ image, ip, env string }{
	"lidarr":   {lidarrImage, "127.14.1.1", "LIDARR__AUTH__APIKEY=k"},
	"chaptarr": {chaptarrImage, "127.14.1.2", "CHAPTARR__AUTH__APIKEY=k"},
	"bindery":  {binderyImage, "127.14.1.3", ""},
	"radarr":   {radarrImage, "127.14.1.4", "RADARR__AUTH__APIKEY=k"},
	"sonarr":   {sonarrImage, "127.14.1.5", "SONARR__AUTH__APIKEY=k"},
}

func (s *finderStack) config(t *testing.T, others ...m) engine.Config {
	t.Helper()
	s.asked = &calls{times: map[string]int{}}
	w := world{ports: map[string]int{}, files: map[string]string{"bindery": "k"}, boxes: others}
	for _, id := range slices.Sorted(maps.Keys(s.answers)) {
		app := finders[id]
		reply := answers("k", s.answers[id])
		if id == "bindery" {
			reply = opens("/api/v1/health", `{"status":"ok"}`, reply)
		}
		w.ports[id] = fake(t, app.ip, 0, false, func(rw http.ResponseWriter, r *http.Request) {
			s.asked.Lock()
			s.asked.times[id+" "+r.URL.RequestURI()]++
			s.asked.Unlock()
			reply(rw, r)
		})
		w.boxes = append(w.boxes, box(id, app.image, "media", app.ip, app.env))
	}
	cfg := w.config(t)
	cfg.Probe = func(context.Context, string) mounts.State { return mounts.Live }
	cfg.FirstLink = func(context.Context, string) (mounts.Link, mounts.State) { return mounts.Link{}, mounts.Live }
	return cfg
}

// listed returns a line for each item on the page, and every list that Croft asked for.
func (s *finderStack) listed(t *testing.T) (lines, lists []string) {
	t.Helper()
	found, err := engine.Requests(t.Context(), s.config(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Why) > 0 {
		t.Errorf("Croft couldn't ask: %q", found.Why)
	}
	for _, one := range found.Items {
		lines = append(lines, fmt.Sprintf("%s %s (%d): %s, %s", one.Kind, one.Title, one.Year, one.State, one.Say))
	}
	for call, times := range s.asked.times {
		lists = append(lists, call)
		if times != 1 {
			t.Errorf("Croft made the call %q %d times", call, times)
		}
	}
	slices.Sort(lists)
	return lines, lists
}

func (s *finderStack) follow(t *testing.T, kind pack.Kind, title string) engine.Journey {
	t.Helper()
	found, err := engine.Trace(t.Context(), s.config(t), kind, title)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// A stage is how far one item got, on the page and when somebody follows it.
type stage struct {
	name, item, queue string
	line, say         string // Without a line, it isn't on the page.
}

func (s stage) check(t *testing.T, stack *finderStack, kind pack.Kind, title string, lists []string) {
	t.Helper()
	lines, asked := stack.listed(t)
	want := []string{string(kind) + " " + title + ": " + s.line}
	if s.line == "" {
		want = nil
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the page has %q, want %q", lines, want)
	}
	if !slices.Equal(asked, lists) {
		t.Errorf("Croft asked for %q, want %q", asked, lists)
	}
	found := stack.follow(t, kind, title)
	if found.Say != s.say {
		t.Errorf("got %q, want %q: %+v", found.Say, s.say, found.Steps)
	}
	if saved := strings.HasPrefix(s.say, "Croft can't follow"); found.Status != map[bool]pack.Status{true: pack.Unknown, false: engine.Stopped}[saved] {
		t.Errorf("the status is %q", found.Status)
	}
}

func TestFollowAnAlbum(t *testing.T) {
	const out, never = "2008-03-02T00:00:00Z", "2999-01-01T00:00:00Z"
	queued := func(rest string) string {
		return `{"id":1,"albumId":7,"artistId":1,"title":"x","downloadClient":"qBittorrent",` + rest + `},{"id":2,"albumId":8,"status":"failed","trackedDownloadStatus":"ok"}`
	}
	stuck := `"status":"completed","trackedDownloadStatus":"warning","trackedDownloadState":"importPending","statusMessages":[{"title":"x","messages":["Not all tracks"]}]`
	wanted := album(7, ghosts, "Nine Inch Nails", out, true, 36, 0)
	unwanted := strings.Replace(wanted, `Nails","monitored":true`, `Nails","monitored":false`, 1)
	for _, tt := range []stage{
		{name: "nothing found", item: wanted, line: "stuck, Nothing found yet", say: "Lidarr is looking for Ghosts I-IV (2008), but hasn't found a download yet."},
		{name: "a delay", item: wanted, queue: queued(`"status":"delay"`), line: "waiting, Found, waiting to download", say: "Lidarr found Ghosts I-IV (2008), and waits before it downloads it, as its delay profile says."},
		{name: "downloading", item: wanted, queue: queued(moving), line: "waiting, Downloading, 40%", say: "Ghosts I-IV (2008) is downloading now."},
		{name: "stuck", item: wanted, queue: queued(stuck), line: "stuck, Stuck in Lidarr", say: "The download of Ghosts I-IV (2008) is stuck in Lidarr."},
		{name: "some tracks are missing", item: album(7, ghosts, "Nine Inch Nails", out, true, 36, 34), line: "stuck, 2 tracks missing", say: "2 of 36 tracks of Ghosts I-IV (2008) are missing. Lidarr is looking for Ghosts I-IV (2008), but hasn't found a download yet."},
		{name: "all of it is here", item: album(7, ghosts, "Nine Inch Nails", out, true, 36, 36), line: "unsure, In the library", say: "Croft can't follow Ghosts I-IV (2008) any further, because it doesn't know the app that would show it here."},
		{name: "nobody wants it", item: album(7, ghosts, "Nine Inch Nails", out, false, 36, 0), say: "Lidarr has Ghosts I-IV (2008) in its list, but isn't looking for it, because it isn't monitored."},
		{name: "nobody wants the artist", item: unwanted, say: "Lidarr isn't looking for Ghosts I-IV (2008), because its artist isn't monitored."},
		{name: "somebody picked it by hand", item: unwanted, queue: queued(moving), line: "waiting, Downloading, 40%", say: "Ghosts I-IV (2008) is downloading now."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stack := &finderStack{answers: map[string]map[string]string{"lidarr": lidarr(map[string]string{"/api/v1/album": "[" + tt.item + "]", "/api/v1/queue/details": "[" + tt.queue + "]"})}}
			tt.check(t, stack, pack.Album, "Ghosts I-IV (2008)", []string{"lidarr /api/v1/album", "lidarr /api/v1/queue/details?includeAlbum=false&includeArtist=false"})
		})
	}
	t.Run("it isn't out", func(t *testing.T) {
		stack := &finderStack{answers: map[string]map[string]string{"lidarr": lidarr(map[string]string{"/api/v1/album": "[" + album(7, ghosts, "x", never, true, 0, 0) + "]", "/api/v1/queue/details": "[]"})}}
		if lines, _ := stack.listed(t); !slices.Equal(lines, []string{"music Ghosts I-IV (2999): waiting, Not out yet"}) {
			t.Errorf("the page has %q", lines)
		}
	})
}

func TestFollowABookInChaptarr(t *testing.T) {
	const out = "1818-01-01T00:00:00Z"
	read := chapBook(7, 70, "Frankenstein", "ebook", out, true, false)
	hear := chapBook(8, 70, "Frankenstein", "audiobook", out, true, false)
	followed := strings.Replace(hear, `"ebookMonitored"`, `"audiobookMonitored":true,"ebookMonitored"`, 1)
	saved := chapBook(7, 70, "Frankenstein", "ebook", out, true, true)
	const noClient = " The likely cause: Chaptarr has no download client."
	const noAuthor = "Chaptarr isn't looking for Frankenstein (1818), because its author isn't monitored."
	const kept = "Croft can't follow Frankenstein (1818) any further, because it doesn't know the app that would show it here."
	for _, tt := range []stage{
		{name: "nothing found", item: read, line: "stuck, Nothing found yet", say: "Chaptarr is looking for Frankenstein (1818), but hasn't found a download yet." + noClient},
		{name: "downloading", item: read, queue: `{"id":1,"bookId":7,` + moving + `}`, line: "waiting, Downloading, 40%", say: "Frankenstein (1818) is downloading now."},
		{name: "failed", item: read, queue: `{"id":1,"bookId":7,"status":"failed","trackedDownloadStatus":"ok","errorMessage":"x"}`, line: "failed, Download failed", say: "The download of Frankenstein (1818) has a problem." + noClient},
		{name: "it is here", item: saved, line: "unsure, In the library", say: kept},
		{name: "it is here to read, and wanted to hear", item: saved + "," + followed, line: "stuck, No audiobook found yet", say: "Chaptarr is looking for the audiobook of Frankenstein (1818), but hasn't found a download yet." + noClient},
		{name: "it is here to read, and nobody wants to hear it", item: chapBook(8, 70, "Frankenstein", "audiobook", out, false, false) + "," + saved, line: "unsure, In the library", say: kept},
		{name: "nobody wants audiobooks of the author", item: hear, line: "stuck, Chaptarr isn't looking for it", say: noAuthor},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stack := &finderStack{answers: map[string]map[string]string{"chaptarr": chaptarr(map[string]string{"/api/v1/book": "[" + tt.item + "]", "/api/v1/queue/details": "[" + tt.queue + "]"})}}
			tt.check(t, stack, pack.Book, "Frankenstein (1818)", []string{"chaptarr /api/v1/book?include=author&monitored=true", "chaptarr /api/v1/queue/details?includeAuthor=false&includeBook=false"})
		})
	}
}

func TestFollowABookInBindery(t *testing.T) {
	const out = `"1818-01-01T00:00:00Z"`
	book := func(form, more string) string { return binBook(7, "Frankenstein", out, "wanted", form, ","+more) }
	queued := func(status, health string) string {
		return fmt.Sprintf(`{"id":1,"bookId":7,"title":"x","status":%q,"trackedDownloadStatus":%q,"size":100,"sizeleft":%d,"downloadClient":"SABnzbd"}`, status, health, map[bool]int{true: 60}[status == "downloading"])
	}
	const kept = "Croft can't follow Frankenstein (1818) any further, because it doesn't know the app that would show it here."
	const noClient = " The likely cause: Bindery has no download client."
	const failed = "The download of Frankenstein (1818) failed." + noClient
	for _, tt := range []stage{
		{name: "nothing found", item: book("ebook", nothingFor), line: "stuck, Nothing found yet", say: "Bindery hasn't found a download for Frankenstein (1818) yet. It searches by itself only if the author is monitored." + noClient},
		{name: "downloading", item: book("ebook", nothingFor), queue: queued("downloading", "ok"), line: "waiting, Downloading, 40%", say: "Frankenstein (1818) is downloading now."},
		{name: "Bindery is sorting it", item: book("ebook", nothingFor), queue: queued("importing", "ok"), line: "waiting, Downloaded", say: "Frankenstein (1818) has finished downloading, but Bindery hasn't put it in the library yet."},
		{name: "failed", item: book("ebook", nothingFor), queue: queued("failed", "error"), line: "failed, Download failed", say: failed},
		{name: "failed, and now it tries another one", item: book("ebook", nothingFor), queue: queued("failed", "error") + "," + queued("downloading", "ok"), line: "waiting, Downloading, 40%", say: "Frankenstein (1818) is downloading now."},
		{name: "stuck", item: book("ebook", nothingFor), queue: queued("importBlocked", "error"), line: "stuck, Stuck in Bindery", say: "The download of Frankenstein (1818) is stuck in Bindery." + noClient},
		{name: "the client reports an error", item: book("ebook", nothingFor), queue: queued("downloading", "error"), line: "stuck, Stuck in Bindery", say: "The download of Frankenstein (1818) is stuck in Bindery." + noClient},
		{name: "one form is here", item: book("both", `"filePath":"/b/f.epub","ebookFilePath":"/b/f.epub","audiobookFilePath":""`), line: "stuck, No audiobook found yet", say: "Bindery has Frankenstein (1818) to read, but hasn't found the audiobook yet." + noClient},
		{name: "the other form is here", item: book("both", `"filePath":"/b/f","ebookFilePath":"","audiobookFilePath":"/b/f"`), line: "stuck, Nothing to read found yet", say: "Bindery has the audiobook of Frankenstein (1818), but hasn't found one to read yet." + noClient},
		{name: "it is here", item: binBook(7, "Frankenstein", out, "imported", "ebook", ""), say: kept},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inPage := tt.item
			if tt.line == "" {
				inPage = "" // Its list of what is missing has only that.
			}
			stack := &finderStack{answers: map[string]map[string]string{"bindery": bindery(map[string]string{
				"/api/v1/wanted/missing": `{"items":[` + inPage + `],"total":1,"limit":500,"offset":0}`, "/api/v1/book": `{"items":[` + tt.item + `],"total":1,"limit":500,"offset":0}`,
				"/api/queue": `{"totalRecords":1,"records":[` + tt.queue + `]}`,
			})}}
			tt.check(t, stack, pack.Book, "Frankenstein (1818)", []string{"bindery /api/queue", "bindery /api/v1/wanted/missing?limit=500&sort=added-new"})
			if stack.asked.times["bindery /api/v1/book?limit=500&search=Frankenstein"] != 1 {
				t.Errorf("Croft asked %v", stack.asked.times)
			}
		})
	}
	t.Run("what only the page knows", func(t *testing.T) {
		stack := &finderStack{answers: map[string]map[string]string{"bindery": bindery(map[string]string{"/api/queue": `{"totalRecords":0,"records":[]}`, "/api/v1/wanted/missing": `{"items":[` +
			binBook(1, "No date", "null", "wanted", "ebook", "") + "," + binBook(2, "Not out", `"2999-01-01T00:00:00Z"`, "wanted", "ebook", "") + "," + binBook(3, "No author", "null", "wanted", "ebook", `,"authorUnmonitored":true`) + `]}`})}}
		want := []string{"book No date (0): stuck, Nothing found yet", "book Not out (2999): waiting, Not out yet", "book No author (0): stuck, Bindery isn't looking for it"}
		if lines, _ := stack.listed(t); !slices.Equal(lines, want) {
			t.Errorf("the page has %q, want %q", lines, want)
		}
	})
}

// everyKind has a film, a series, an album and two copies of a book with the same title and year.
func everyKind() *finderStack {
	return &finderStack{answers: map[string]map[string]string{
		"radarr":   arr("Radarr", map[string]string{"/api/v3/movie": `[{"id":7,"title":"Dune","year":1984,"hasFile":false,"monitored":true,"isAvailable":true,"tmdbId":7}]`, "/api/v3/queue/details": `[{"movieId":7,` + moving + `}]`}),
		"sonarr":   arr("Sonarr", map[string]string{"/api/v3/series": `[{"id":7,"title":"Dune","year":1984,"monitored":true,"tvdbId":7,"statistics":{"episodeFileCount":0,"episodeCount":3}}]`, "/api/v3/episode": "[]", "/api/v3/queue/details": "[]"}),
		"lidarr":   lidarr(map[string]string{"/api/v1/album": "[" + album(7, "Dune", "Toto", "1984-11-01T00:00:00Z", true, 17, 17) + "]", "/api/v1/queue/details": "[]"}),
		"chaptarr": chaptarr(map[string]string{"/api/v1/book": "[" + chapBook(7, 7, "Dune", "ebook", "1984-01-01T00:00:00Z", true, false) + "]", "/api/v1/queue/details": "[]"}),
		"bindery": bindery(map[string]string{"/api/v1/wanted/missing": `{"items":[]}`, "/api/queue": `{"records":[{"bookId":7,"status":"failed","trackedDownloadStatus":"error"}]}`,
			"/api/v1/book": `{"items":[` + binBook(7, "Dune", `"1984-01-01T00:00:00Z"`, "wanted", "ebook", "") + `]}`}),
	}}
}

// Every app here has something with the same title, year and number. None of them is another.
func TestSameTitleInEveryKind(t *testing.T) {
	lines, _ := everyKind().listed(t)
	want := []string{
		"tv Dune (1984): stuck, Nothing found yet", "film Dune (1984): waiting, Downloading, 40%",
		"music Dune (1984): unsure, In the library", "book Dune (1984): stuck, Nothing found yet",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the page has %q, want %q", lines, want)
	}
	found := everyKind().follow(t, "", "dune")
	var choices []string
	for _, c := range found.Choices {
		choices = append(choices, string(c.Kind)+" "+c.Title)
	}
	if kinds := []string{"tv Dune (1984)", "film Dune (1984)", "music Dune (1984)", "book Dune (1984)"}; !slices.Equal(choices, kinds) || found.Say != "“dune” can mean 4 titles. Say which one, and of which kind." {
		t.Errorf("got %q and %q", found.Say, choices)
	}
	for kind, app := range map[pack.Kind][]string{pack.TV: {"sonarr"}, pack.Film: {"radarr"}, pack.Album: {"lidarr"}, pack.Book: {"bindery", "chaptarr"}} {
		found := everyKind().follow(t, kind, "Dune (1984)")
		var steps []string
		for _, s := range found.Steps {
			steps = append(steps, s.Container)
		}
		slices.Sort(steps)
		if found.Kind != kind || !slices.Equal(steps, app) {
			t.Errorf("%s goes through %q, want %q", kind, steps, app)
		}
	}
}

// Many artists have an album with the same name.
func TestTwoAlbumsWithOneName(t *testing.T) {
	const out = "1992-01-01T00:00:00Z"
	stack := &finderStack{answers: map[string]map[string]string{"lidarr": lidarr(map[string]string{"/api/v1/queue/details": "[]", "/api/v1/album": "[" +
		album(1, "Greatest Hits", "Queen", out, true, 17, 17) + "," + album(2, "Greatest Hits", "ZZ Top", out, true, 18, 0) + "]"})}}
	lines, _ := stack.listed(t)
	if want := []string{"music Greatest Hits, ZZ Top (1992): stuck, Nothing found yet", "music Greatest Hits, Queen (1992): unsure, In the library"}; !slices.Equal(lines, want) {
		t.Errorf("the page has %q, want %q", lines, want)
	}
	if found := stack.follow(t, pack.Album, "Greatest Hits, ZZ Top (1992)"); found.Say != "Lidarr is looking for Greatest Hits (1992), but hasn't found a download yet." {
		t.Errorf("got %q", found.Say)
	}
}

// Croft says where it can't look, and not that the album is missing there.
func TestSavedWhereCroftCantLook(t *testing.T) {
	stack := &finderStack{answers: map[string]map[string]string{"lidarr": lidarr(map[string]string{"/api/v1/queue/details": "[]", "/api/v1/album": "[" + album(7, ghosts, "Nine Inch Nails", "2008-03-02T00:00:00Z", true, 36, 36) + "]"})}}
	cfg := stack.config(t, box("navidrome", "deluan/navidrome:latest", "media", "127.14.1.9"), box("komga", "gotson/komga:latest", "media", "127.14.1.8"))
	found, err := engine.Trace(t.Context(), cfg, "", ghosts)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Croft can't follow Ghosts I-IV (2008) any further, because it can't look for albums in Navidrome."; found.Status != pack.Unknown || found.Say != want {
		t.Errorf("got %s %q, want %q", found.Status, found.Say, want)
	}
}

// Croft can't look into LazyLibrarian. It says so, and still says what Bindery knows.
func TestABookBesideLazyLibrarian(t *testing.T) {
	list := `{"items":[` + binBook(7, "Frankenstein", "null", "wanted", "ebook", "") + `]}`
	stack := &finderStack{answers: map[string]map[string]string{"bindery": bindery(map[string]string{
		"/api/v1/downloadclient": "[" + untestedClient + "]", "/api/queue": `{"records":[]}`, "/api/v1/wanted/missing": list, "/api/v1/book": list,
	})}}
	lazy := box("lazylibrarian", lazyImage, "media", "127.14.1.7")
	listed, err := engine.Requests(t.Context(), stack.config(t, lazy))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Croft can't follow a book through LazyLibrarian yet."}; !slices.Equal(listed.Why, want) || len(listed.Items) != 1 {
		t.Errorf("got %q and %d books, want %q", listed.Why, len(listed.Items), want)
	}
	found, err := engine.Trace(t.Context(), stack.config(t, lazy), "", "Frankenstein")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(found.Say, "Bindery hasn't found a download for Frankenstein yet.") || !strings.HasSuffix(found.Say, " Croft couldn't ask LazyLibrarian.") {
		t.Errorf("got %q", found.Say)
	}
}
