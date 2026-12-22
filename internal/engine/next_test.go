package engine_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

const nextCalls = `  sessions: {get: /sessions, effect: none}
  one: {get: /one, query: {id: "{id}"}, effect: none}
  stopped: {get: /stopped, query: {id: "{id}", user: "{user}"}, effect: none}
  after: {get: "/series/{series}/after", query: {from: "{id}"}, effect: none}
  of: {get: "/series/{series}", effect: none}
`

const nextRules = `- kind: tv
  call: newest
  each: items
  ids: {numbers: {at: id}}
  titles: [name]
  year: year
  has: "Player has {item}."
  lacks: {say: "Player doesn't list {item}."}
playing:
  call: sessions
  each: .
  only: [{at: film.kind, is: video}]
  device: [device]
  title: ["{film.name}"]
  converted: [{at: how, is: convert}]
  direct: [{at: how, is: file}]
next:
  id: film.id
  user: person
  series: film.series
  at: at
  length: film.length
  second: 10
  each: items
  item: {id: id, file: path, title: ["{show} S{season} E{number}", "{name} ({year})", "{name}"], stopped: at, series: series, season: season, episode: number}
  one: one
  stopped: stopped
  after: after
  new: newest
  of: of
  read: file
`

// keepsRules are of a mount that keeps what was read if its mode is "full".
const keepsRules = `keeps:
  - set: [{in: [{flag: mode}, {env: MOUNT_MODE}], usual: "off", is: full}]
    for: {in: [{flag: age}], usual: 1h}
    fleeting: true
`

const wishPack = `
format: 1
id: wishes
name: Wishes
job: request-manager
recognise: {images: [test/wishes]}
run:
  image: example.org/test/wishes
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
api: {port: web}
calls:
  info: {get: /wishes, effect: none}
checks:
  - id: answers
    call: info
    must: {at: films, exists: true}
    ok: Wishes answers.
    broken: Wishes isn't answering.
follow:
  - {kind: film, call: info, each: films, ids: {numbers: {at: number}}, titles: [name], year: year, has: "It has {item}.", lacks: {say: "It lacks {item}."}}
  - {kind: tv, call: info, each: shows, ids: {numbers: {at: number}}, titles: [name], year: year, has: "It has {item}.", lacks: {say: "It lacks {item}."}}
`

const (
	filmTwo  = `{"id":2,"name":"A Film","year":2010,"path":"/library/a/film.mkv","at":3720}`
	onDisk   = `{"id":1,"name":"Disk Film","path":"/library/b.mkv"}`
	episode4 = `{"id":4,"name":"Four","show":"A Show","series":9,"season":1,"number":4,"path":"/library/a/4.mkv"}`
	episode5 = `{"id":5,"name":"Five","show":"A Show","series":9,"season":1,"number":5,"path":"/library/a/5.mkv"}`
)

// upcoming is a stack whose player says what comes next.
func upcoming() *timed {
	s := newTimed()
	s.extraCalls, s.keeps = nextCalls, keepsRules
	s.checks = filmRules + nextRules
	s.containers[1]["Args"] = []string{"mount", "films:", "--mode", "full"}
	s.answers["/sessions"] = `[]`
	for id, item := range map[string]string{"1": onDisk, "2": filmTwo, "4": episode4, "5": episode5} {
		s.answers["/one?id="+id] = `{"items":[` + item + `]}`
		s.answers["/file/"+id] = ""
	}
	s.answers["/stopped?id=2&user=somebody"] = `{"items":[` + filmTwo + `]}`
	s.answers["/series/9/after?from=4"] = `{"items":[` + episode4 + `,` + episode5 + `]}`
	s.answers["/series/9/after?from=5"] = `{"items":[` + episode5 + `]}`
	s.answers["/series/9"] = `{"items":[{"id":9,"name":"A Show","year":2020}]}`
	return s
}

func (s *timed) scout(t *testing.T, change ...func(*engine.Config)) *engine.Scout {
	t.Helper()
	engine.HurryWarmUp(t)
	cfg := s.config(t, s.packs(t)...)
	for _, f := range change {
		f(&cfg)
	}
	scout, err := engine.NewScout(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return scout
}

func session(id, series int, at, length int) string {
	return fmt.Sprintf(`{"person":"somebody","device":"TV","how":"file","at":%d,"film":{"kind":"video","id":%d,"series":%d,"name":"x","length":%d}}`, at*10, id, series, length*10)
}

func watch(t *testing.T, s *timed, scout *engine.Scout, sessions string) engine.Watched {
	t.Helper()
	s.answers["/sessions"] = "[" + sessions + "]"
	got, err := scout.Playing(t.Context())
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	return got[0]
}

func TestScoutSeesWhatPlays(t *testing.T) {
	s := upcoming()
	scout := s.scout(t)
	if got, err := scout.Playing(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("got %+v, %v", got, err)
	}
	got := watch(t, s, scout, `{"film":{"kind":"audio","id":3}},`+session(4, 9, 95, 100))
	if got.ID != "4" || got.At != 95*time.Second || got.Length != 100*time.Second || !got.Ending() {
		t.Errorf("got %+v", got)
	}
	if watch(t, s, scout, session(4, 9, 80, 100)).Ending() {
		t.Error("80 of 100 is the end")
	}
	// No answer isn't the same as nothing.
	delete(s.answers, "/sessions")
	if _, err := scout.Playing(t.Context()); err == nil {
		t.Error("a player that doesn't answer plays nothing")
	}
	if len(s.reads) != 0 {
		t.Errorf("looking read %+v", s.reads)
	}
}

func TestScoutStopped(t *testing.T) {
	stopped := func(at time.Duration, near bool) engine.Upcoming {
		return engine.Upcoming{Container: "films", ID: "2", Title: "A Film (2010)", At: at, Near: near}
	}
	tests := []struct {
		name string
		at   int
		film int
		want engine.Upcoming
	}{
		{"the place that the server knows", 370, 2, stopped(372*time.Second, false)},
		{"a place of somebody else", 3000, 2, stopped(3000*time.Second, true)},
		{"hardly begun", 60, 2, engine.Upcoming{}},
		{"seen", 5500, 2, engine.Upcoming{}},
		{"on disk", 3000, 1, engine.Upcoming{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := upcoming()
			scout := s.scout(t)
			got, err := scout.Stopped(t.Context(), watch(t, s, scout, session(tt.film, 0, tt.at, 6000)))
			if got != tt.want || (tt.want.ID == "") != errors.Is(err, engine.ErrNoNeed) {
				t.Errorf("got %+v, %v", got, err)
			}
		})
	}
}

func TestScoutAfter(t *testing.T) {
	s := upcoming()
	scout := s.scout(t)
	got, err := scout.After(t.Context(), watch(t, s, scout, session(4, 9, 95, 100)))
	if want := (engine.Upcoming{Container: "films", ID: "5", Title: "A Show S1 E5", Series: "9"}); err != nil || got != want {
		t.Errorf("got %+v, %v", got, err)
	}
	for name, last := range map[string]string{"the last episode": session(5, 9, 95, 100), "a film": session(2, 0, 95, 100)} {
		if got, err := scout.After(t.Context(), watch(t, s, scout, strings.Replace(last, `"series":0,`, "", 1))); !errors.Is(err, engine.ErrNoNeed) {
			t.Errorf("after %s comes %+v, %v", name, got, err)
		}
	}
}

func TestScoutArrivals(t *testing.T) {
	newer := func(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }
	unasked := `{"id":7,"name":"Nobody Asked","path":"/library/a/7.mkv"}`
	s := upcoming()
	s.more = wishPack
	s.containers = append(s.containers, container("wishes", "test/wishes", nil, "rprivate"))
	s.answers["/one?id=7"] = newer(unasked)
	s.answers["/wishes"] = `{"films":[{"number":2,"name":"A Film","year":2010}],"shows":[{"number":9,"name":"A Show","year":2020}]}`
	s.answers["/newest"] = newer(onDisk)
	scout := s.scout(t)
	look := func(before map[string][]string) ([]engine.Upcoming, map[string][]string) {
		t.Helper()
		got, now, err := scout.Arrivals(t.Context(), before)
		if err != nil {
			t.Fatal(err)
		}
		return got, now
	}
	if !scout.TakesRequests() {
		t.Error("found no app that takes requests")
	}
	// What is there on the first look is old.
	got, now := look(nil)
	if len(got) != 0 || !reflect.DeepEqual(now, map[string][]string{"films": {"1"}}) {
		t.Errorf("first look: %+v, %v", got, now)
	}
	s.answers["/newest"] = newer(episode5, episode4, unasked, filmTwo, onDisk)
	got, now = look(now)
	var titles []string
	for _, f := range got {
		titles = append(titles, f.Title)
	}
	if want := []string{"A Show S1 E4", "A Film (2010)"}; !slices.Equal(titles, want) {
		t.Errorf("got %v, want %v", titles, want)
	}
	if got, _ = look(now); len(got) != 0 {
		t.Errorf("found again: %+v", got)
	}
	if len(s.reads) != 0 {
		t.Errorf("looking read %+v", s.reads)
	}
	// Without an answer about requests, what arrived counts as new the next time.
	delete(s.answers, "/wishes")
	if _, same, err := scout.Arrivals(t.Context(), map[string][]string{"films": {"1"}}); err == nil || !reflect.DeepEqual(same, map[string][]string{"films": {"1"}}) {
		t.Errorf("got %v, %v", same, err)
	}
}

func TestScoutHelps(t *testing.T) {
	args := func(more ...string) func(*timed) {
		return func(s *timed) { s.containers[1]["Args"] = append([]string{"mount", "films:"}, more...) }
	}
	env := func(s *timed) {
		args()(s)
		s.containers[1]["Config"] = map[string]any{"Image": "test/provider", "Env": []string{"MOUNT_MODE=FULL"}}
	}
	tests := []struct {
		name   string
		change func(*timed)
		want   string
	}{
		{"a flag and its value", args("--mode", "full"), ""},
		{"a flag with its value", args("--mode=full", "--age=2d"), ""},
		{"a variable", env, ""},
		{"the usual", args(), "Provider keeps nothing of what was read"},
		{"another mode", args("--mode", "full", "--mode=some"), "Provider keeps nothing of what was read"},
		{"no time at all", args("--mode=full", "--age=0s"), "Croft can't tell whether Provider keeps what it reads"},
		{"a pack that doesn't say", func(s *timed) { s.keeps = "" }, "Provider keeps nothing of what was read"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := upcoming()
			tt.change(s)
			if streams, why := s.scout(t).Helps(t.Context()); !streams || why != tt.want {
				t.Errorf("got %v, %q, want %q", streams, why, tt.want)
			}
		})
	}
	t.Run("nothing streams", func(t *testing.T) {
		s := upcoming()
		s.containers = s.containers[:1]
		if streams, why := s.scout(t).Helps(t.Context()); streams || why != "" {
			t.Errorf("got %v, %q", streams, why)
		}
	})
}

const mb = 1 << 20

// el makes a Matroska element.
func el(id string, body ...string) string {
	all := strings.Join(body, "")
	return id + string(binary.BigEndian.AppendUint64(nil, uint64(len(all))|1<<56)) + all
}

func number(n uint64) string { return string(binary.BigEndian.AppendUint64(nil, n)) }

// matroska is a film with an index at 300 MB, which says that 6 minutes are at 200 MB.
func matroska() map[int64]string {
	const start = 24 // of the content of the segment
	return map[int64]string{
		0: el("\x1A\x45\xDF\xA3") + "\x18\x53\x80\x67\x01\xFF\xFF\xFF\xFF\xFF\xFF\xFF" +
			el("\x11\x4D\x9B\x74", el("\x4D\xBB", el("\x53\xAB", "\x1C\x53\xBB\x6B"), el("\x53\xAC", number(300*mb-start)))) +
			el("\x15\x49\xA9\x66", el("\x2A\xD7\xB1", number(1_000_000))),
		300 * mb: el("\x1C\x53\xBB\x6B", el("\xBB", el("\xB3", number(0)), el("\xB7", el("\xF1", number(500)))),
			el("\xBB", el("\xB3", number(360_000)), el("\xB7", el("\xF1", number(200*mb-start))))),
	}
}

func (s *timed) serveFilm(parts map[int64]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var first, last int64
		_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &first, &last)
		s.note(r.URL.Path, first, last)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", first, last, 1000*mb))
		w.WriteHeader(http.StatusPartialContent)
		data := make([]byte, last-first+1)
		copy(data, parts[first])
		_, _ = w.Write(data)
	}
}

func TestWarm(t *testing.T) {
	s := upcoming()
	s.film = s.serveFilm(matroska())
	spent := int64(0)
	scout := s.scout(t)
	// Croft goes on asking what plays while it reads.
	var asking sync.WaitGroup
	asking.Go(func() { _, _ = scout.Playing(t.Context()) })
	defer asking.Wait()
	kept, err := scout.Warm(t.Context(), engine.Upcoming{Container: "films", ID: "2", At: 372 * time.Second}, func(n int64) { spent += n })
	if want := (engine.Kept{In: "source", For: time.Hour, Fleeting: true}); err != nil || kept != want {
		t.Errorf("got %+v, %v", kept, err)
	}
	// The start, the index, and the place where it stopped.
	want := []read{{"/file/2", 0, mb - 1}, {"/file/2", 300 * mb, 302*mb - 1}, {"/file/2", 200 * mb, 202*mb - 1}}
	if !slices.Equal(s.reads, want) || spent != 5*mb {
		t.Errorf("read %+v, and counted %d bytes", s.reads, spent)
	}
	asking.Wait()
	for _, call := range s.calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Errorf("sent %s", call)
		}
	}
}

// An app that reads ahead costs more than what Croft asked for.
func TestWarmCountsWhatCameIn(t *testing.T) {
	for name, came := range map[string][]int64{"more": {1000, 1000 + 250*mb}, "less": {1000, 1000}} {
		t.Run(name, func(t *testing.T) {
			s := upcoming()
			s.film = s.serveFilm(matroska())
			spent := int64(0)
			scout := s.scout(t, func(c *engine.Config) {
				c.Received = func(int) (int64, error) { n := came[0]; came = came[1:]; return n, nil }
			})
			if _, err := scout.Warm(t.Context(), engine.Upcoming{Container: "films", ID: "2"}, func(n int64) { spent += n }); err != nil {
				t.Fatal(err)
			}
			if want := map[string]int64{"more": 250 * mb, "less": 3 * mb}[name]; spent != want {
				t.Errorf("counted %d, want %d", spent, want)
			}
		})
	}
}

func TestWarmStops(t *testing.T) {
	s := upcoming()
	ctx, cancel := context.WithCancel(t.Context())
	whole := s.serveFilm(matroska())
	s.film = func(w http.ResponseWriter, r *http.Request) { cancel(); whole(w, r) }
	_, err := s.scout(t).Warm(ctx, engine.Upcoming{Container: "films", ID: "2"}, func(int64) {})
	s.mu.Lock()
	defer s.mu.Unlock()
	if !errors.Is(err, context.Canceled) || len(s.reads) > 1 {
		t.Errorf("got %v after %+v", err, s.reads)
	}
}

func TestWarmReadsNothing(t *testing.T) {
	tests := []struct {
		name, id string
		change   func(*timed)
	}{
		{"on disk", "1", func(*timed) {}},
		{"gone", "8", func(s *timed) { s.answers["/one?id=8"] = `{"items":[]}` }},
		{"nothing keeps it", "2", func(s *timed) { s.keeps = "" }},
		{"nobody said yes", "2", func(s *timed) { s.media = false }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := upcoming()
			tt.change(s)
			_, err := s.scout(t).Warm(t.Context(), engine.Upcoming{Container: "films", ID: tt.id}, func(int64) { t.Error("counted something") })
			if err == nil || len(s.reads) != 0 {
				t.Errorf("got %v, and read %+v", err, s.reads)
			}
		})
	}
}

func TestScoutNeedsNoNext(t *testing.T) {
	s := newTimed()
	scout := s.scout(t)
	if streams, _ := scout.Helps(t.Context()); streams {
		t.Error("a player that can't say what comes next can be helped")
	}
	if got, now, err := scout.Arrivals(t.Context(), nil); len(got)+len(now) != 0 || err != nil {
		t.Errorf("got %v, %v, %v", got, now, err)
	}
}
