package engine_test

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// appPack is the start of a pack for an app that wants a key.
func appPack(id, name, job, port, rest string) string {
	return strings.NewReplacer("ID", id, "NAME", name, "JOB", job, "PORT", port).Replace(`
format: 1
id: ID
name: NAME
job: JOB
recognise: {images: [test/ID]}
run:
  image: example.org/test/ID
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
api: {port: web, header: X-Key, value: "{key}", ask: Paste a key.}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: NAME answers., broken: NAME isn't answering.}
`) + rest
}

const deskRest = `
calls:
  info: {get: /info, effect: none}
  requests: {get: /requests, effect: none}
  about: {get: "/about/{film.number}", effect: none}
  show-requests: {get: /show-requests, effect: none}
follow:
- kind: film
  call: requests
  each: list
  ids: {numbers: {at: film.number}}
  about: {call: about, only: [{at: state, not_in: [done]}]}
  titles: [title]
  year: released
  has: "Desk passed on the request for {item}."
  lacks: {say: "Nobody asked Desk for {item}."}
  stops:
    - {only: [{at: state, is: waiting}], say: "Nobody has approved the request for {item} in Desk yet.", short: Waits for your yes, state: approval}
- kind: tv
  call: show-requests
  each: list
  ids: {numbers: {at: film.number}, others: {at: film.other}}
  about: {call: about}
  titles: [title]
  year: released
  has: "Desk passed on the request for {item}."
  lacks: {say: "Nobody asked Desk for {item}."}
  stops:
    - {only: [{at: state, is: waiting}], say: "Nobody has approved the request for {item} in Desk yet.", short: Waits for your yes, state: approval}
    - {only: [{at: state, is: refused}], say: "Desk couldn't pass on the request for {item}.", short: Desk couldn't pass it on, state: failed}
`

const keeperRest = `
  - {id: sources, after: [answers], call: info, must: {at: sources, is: true}, ok: Keeper has sources., broken: Keeper has no sources.}
needs: [{folder: streams, access: read}]
calls:
  info: {get: /info, effect: none}
  films: {get: /films, effect: none}
  film: {get: "/films/{id}", effect: none}
  queue: {get: /queue, effect: none}
  find: {post: /jobs, body: {name: Find, list: ["{id}"]}, effect: change, why: Searches for one film.}
follow:
- call: films
  each: .
  ids: {numbers: {at: number}}
  titles: [title, others.name]
  year: year
  file: file.path
  added: since
  queue: {call: queue, each: ., item: of, item_id: key, size: size, left: left}
  has: "Keeper saved {item}."
  lacks: {say: "Keeper doesn't have {item}."}
  search: {call: find, one: film, id: key, took: {at: "jobs.{id}.waits", is: true}, refusal: "jobs.{id}.why", say: Ask Keeper to search again.}
  stops:
    - {queued: true, only: [{at: state, is: stuck}], quote: messages.text, say: "The download of {item} is stuck in Keeper.", short: Stuck in Keeper}
    - {queued: true, only: [{at: state, is: failed}], say: "The download of {item} failed.", short: Download failed, state: failed, search: true}
    - {queued: true, say: "{item} is downloading now.", short: "Downloading, {progress}", state: waiting}
    - {only: [{at: wanted, is: false}], say: "Keeper isn't looking for {item}.", short: Keeper isn't looking for it}
    - {say: "Keeper hasn't found a download of {item} yet.", short: Nothing found yet, after: [sources], search: true}
`

const playerFilm = `
follow:
- kind: film
  call: search
  all: everything
  each: items
  ids: {numbers: {at: ids.number}}
  titles: [name]
  year: year
  file: path
  has: "Player has {item}."
  lacks: {say: "Player doesn't list {item}.", after: [folders]}
- kind: tv
  call: search-shows
  all: every-show
  each: items
  ids: {others: {at: ids.other}}
  titles: [name]
  year: year
  has: "Player has {item}."
  lacks: {say: "Player doesn't list {item}.", after: [folders]}
backup:`

// A chain is a stack with an app for each step from a request to playback.
type chain struct {
	desk, keeper, player *stack
	// also is the pack of one more app, and alsoKey its key. Its container is in player, as aaa or zzz.
	also    pack.Pack
	alsoKey string
}

func newChain() *chain {
	c := &chain{
		desk: &stack{key: "right", answers: map[string]string{
			"/info":          `{"name":"desk"}`,
			"/requests":      `{"total":2,"list":[{"state":"waiting","film":{"number":3}},{"state":"sent","film":{"number":1}}]}`,
			"/show-requests": `{"list":[]}`,
			"/about/3":       `{"title":"Third Film","released":"2003-05-06"}`,
			"/about/1":       `{"title":"Odd Film","released":"2001-05-06"}`,
		}},
		keeper: &stack{key: "right", answers: map[string]string{
			"/info": `{"name":"keeper","sources":true}`,
			"/films": `[{"key":10000000,"number":1,"title":"Odd Film","year":2001,"wanted":true,"others":[{"name":"Le Film"}],"file":{"path":"/library/b.mkv"}},
				{"key":2,"number":2,"title":"Second Film","year":2002,"wanted":true,"file":{"path":"/library/a/film.mkv"}},
				{"key":4,"number":4,"title":"Fourth & Läst","year":2004,"wanted":true},
				{"key":5,"number":5,"title":"Fifth Film","year":2005,"wanted":false}]`,
			"/queue": `[]`,
		}},
		player: healthy(),
	}
	c.player.containers = append(c.player.containers, container("asking", "test/desk", nil, ""), container("keeping", "test/keeper", nil, "rslave"))
	c.player.answers["/search?limit=9&q=Odd+Film"] = `{"items":[{"name":"Odd Film","year":2001,"path":"/library/b.mkv","ids":{}}]}`
	c.player.answers["/search?limit=9&q=Second+Film"] = `{"items":[{"name":"Another name","year":2002,"path":"/library/a/film.mkv","ids":{"number":"2"}}]}`
	c.player.answers["/search"], c.player.answers["/shows"] = `{"items":[]}`, `{"items":[]}`
	c.player.answers["/everything"] = `{"items":[{"name":"Odd Film","year":2001,"ids":{}},{"name":"Another name","year":2002,"ids":{"number":"2"}}]}`
	return c
}

// config connects the engine to the chain.
func (c *chain) config(t *testing.T) engine.Config {
	t.Helper()
	player := strings.NewReplacer("PORT", c.player.serveApp(t), "backup:", playerFilm,
		"checks:\n", "  search: {get: /search, query: {q: \"{title}\", limit: \"9\"}, effect: none}\n  everything: {get: /everything, effect: none}\n  search-shows: {get: /shows, query: {q: \"{title}\"}, effect: none}\n  every-show: {get: /shows, effect: none}\nchecks:\n").Replace(playerPack)
	cfg := c.player.config(t, parse(t, providerPack), parse(t, player),
		parse(t, appPack("desk", "Desk", "request-manager", c.desk.serveApp(t), deskRest)),
		parse(t, appPack("keeper", "Keeper", "film-manager", c.keeper.serveApp(t), keeperRest)))
	cfg.Keys = map[string]string{"films": c.player.key, "asking": c.desk.key, "keeping": c.keeper.key}
	if c.also.ID != "" {
		cfg.Packs = append(cfg.Packs, c.also)
		cfg.Keys["aaa"], cfg.Keys["zzz"] = c.alsoKey, c.alsoKey
	}
	return cfg
}

func (c *chain) trace(t *testing.T, title string) engine.Journey {
	t.Helper()
	cfg := c.config(t)
	cfg.ReadMedia = true // Tracing must not play anything, even then.
	found, err := engine.Trace(t.Context(), cfg, "", title)
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range slices.Concat(c.desk.calls, c.keeper.calls, c.player.calls) {
		if !strings.HasPrefix(call, "GET ") || strings.Contains(call, "/file/") {
			t.Errorf("tracing a film sent %s", call)
		}
	}
	return found
}

func TestTrace(t *testing.T) {
	tests := []struct {
		name, title string
		fault       func(*chain)
		status      pack.Status
		say         string
		// cause is the problem in the stack that explains it.
		cause string
		// steps holds the status of each step, in order.
		steps string
	}{
		{name: "it plays from disk", title: "odd film", status: pack.OK,
			say: "Nothing that Croft checked stops Odd Film (2001) from playing in Player.", steps: "ok ok ok ok ok"},
		{name: "another name for it", title: "le film", status: pack.OK,
			say: "Nothing that Croft checked stops Odd Film (2001) from playing in Player.", steps: "ok ok ok ok ok"},
		{name: "it plays from the mount, and nobody asked for it", title: "Second Film (2002)", status: pack.OK,
			say: "Nothing that Croft checked stops Second Film (2002) from playing in Player.", steps: "stopped ok ok ok ok"},
		{
			name: "the media server has the year in the title", title: "odd film", status: pack.OK,
			fault: func(c *chain) {
				c.keeper.answers["/films"] = `[]`
				c.player.answers["/search?limit=9&q=odd+film"] = `{"items":[{"name":"Odd Film (2001)","year":2001,"path":"/library/b.mkv","ids":{}}]}`
			},
			say: "Nothing that Croft checked stops Odd Film (2001) from playing in Player.", steps: "unknown stopped ok ok",
		},
		{name: "the request waits", title: "third film", status: engine.Stopped,
			say: "Nobody has approved the request for Third Film (2003) in Desk yet.", steps: "stopped stopped stopped"},
		{name: "nobody has found it", title: "fourth last", status: engine.Stopped,
			say: "Keeper hasn't found a download of Fourth & Läst (2004) yet.", steps: "stopped stopped stopped"},
		{
			name: "nobody has found it, because of a problem", title: "fourth last", status: engine.Stopped,
			fault: func(c *chain) { c.keeper.answers["/info"] = `{"name":"keeper","sources":false}` },
			say:   "Keeper hasn't found a download of Fourth & Läst (2004) yet. The likely cause: Keeper has no sources.", cause: "keeping/sources", steps: "stopped stopped stopped",
		},
		{name: "nobody looks for it", title: "Fifth", status: engine.Stopped,
			say: "Keeper isn't looking for Fifth Film (2005).", steps: "stopped stopped stopped"},
		{
			name: "it is downloading", title: "Fifth", status: engine.Stopped,
			fault: func(c *chain) {
				c.keeper.answers["/queue"] = `[{"of":4,"state":"stuck"},{"of":5,"state":"moving"}]`
			},
			say: "Fifth Film (2005) is downloading now.", steps: "stopped stopped stopped",
		},
		{
			name: "the download is stuck", title: "Fifth", status: engine.Stopped,
			fault: func(c *chain) {
				c.keeper.answers["/queue"] = `[{"of":5,"state":"moving"},{"of":5,"state":"stuck","messages":[{"text":["No files\u001b[2J found"]}]}]`
			},
			say: "The download of Fifth Film (2005) is stuck in Keeper.", steps: "stopped stopped stopped",
		},
		{
			name: "the media server hasn't added it", title: "odd film", status: engine.Stopped,
			fault: func(c *chain) { delete(c.player.answers, "/search?limit=9&q=Odd+Film") },
			say:   "Player doesn't list Odd Film (2001).", steps: "ok ok ok stopped",
		},
		{
			name: "the file has gone", title: "odd film", status: engine.Stopped,
			fault: func(c *chain) { c.player.gone = []string{"/srv/library/b.mkv"} },
			say:   "Player has Odd Film (2001), but its file isn't there any more.", steps: "ok ok stopped ok stopped",
		},
		{
			name: "the link leads nowhere", title: "second film", status: engine.Stopped,
			fault: func(c *chain) { c.player.links["/srv/library/a"] = "/elsewhere/a" },
			say:   "Player can't open Second Film (2002), because its file is a link that leads nowhere.", steps: "stopped ok stopped ok stopped",
		},
		{
			name: "the mount died", title: "second film", status: engine.Stopped,
			fault: func(c *chain) { c.player.folders["/srv/mnt/remote"] = mounts.Dead },
			say:   "The mount died, although Provider is still running, so Player can't open Second Film (2002).", cause: "source/mount", steps: "stopped ok blocked ok blocked",
		},
		{
			name: "the mount died, but this film is on disk", title: "odd film", status: pack.OK,
			fault: func(c *chain) { c.player.folders["/srv/mnt/remote"] = mounts.Dead },
			say:   "Nothing that Croft checked stops Odd Film (2001) from playing in Player.", steps: "ok ok ok ok ok",
		},
		{
			name: "Croft can't look inside the mount", title: "second film", status: pack.Unknown,
			fault: func(c *chain) { c.player.folders["/srv/mnt/remote"] = mounts.Denied },
			say:   "Croft can't tell where Second Film (2002) stopped. Croft can't tell whether Player can open its file.", steps: "stopped ok unknown ok unknown",
		},
		{
			name: "an app stopped, and the film never got past it", title: "third film", status: engine.Stopped,
			fault: func(c *chain) {
				c.player.containers[3]["State"] = map[string]any{"ExitCode": 1}
				c.desk.answers["/requests"] = `{"list":[{"state":"sent","film":{"number":3}}]}`
			},
			say: "Keeper stopped, so Croft can't follow Third Film (2003) any further.", cause: "keeping/running", steps: "ok blocked stopped",
		},
		{
			name: "an app stopped, but the film got past it", title: "Odd Film", status: pack.OK,
			fault: func(c *chain) { c.player.containers[3]["State"] = map[string]any{"ExitCode": 1} },
			say:   "Nothing that Croft checked stops Odd Film (2001) from playing in Player.", steps: "unknown blocked ok ok",
		},
		{
			name: "no key for the media server", title: "odd film", status: pack.Unknown,
			fault: func(c *chain) { c.player.key = "" },
			say:   "Croft can't tell where Odd Film (2001) stopped. Croft needs a key for Player.", steps: "ok ok ok unknown",
		},
		{
			name: "an answer without the value it needs", title: "fifth", status: pack.Unknown,
			fault: func(c *chain) {
				c.keeper.answers["/films"] = `[{"key":5,"number":5,"title":"Fifth Film","year":2005}]`
			},
			say: "Croft can't tell where Fifth Film (2005) stopped. Croft doesn't understand an answer from Keeper.", steps: "stopped unknown stopped",
		},
		{
			name: "a list that is cut off", title: "fourth last", status: pack.Unknown,
			fault: func(c *chain) { c.keeper.answers["/films"] = `[{"key":5,"number":5,"title":"Fifth Film"` },
			say:   "Croft can't tell where “fourth last” stopped. Croft doesn't understand an answer from Keeper.", steps: "stopped unknown stopped",
		},
		{name: "nobody knows it", title: "Nothing\x1b[2J {film}", status: engine.Stopped,
			say: "Croft found no film called “Nothing[2J {film}” in Desk, Keeper or Player.", steps: "stopped stopped stopped"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newChain()
			if tt.fault != nil {
				tt.fault(c)
			}
			found := c.trace(t, tt.title)
			var steps []string
			for _, step := range found.Steps {
				steps = append(steps, string(step.Status))
				for _, text := range append(step.Evidence, step.Say) {
					if strings.Contains(text, "\x1b") {
						t.Errorf("%q holds a terminal code", text)
					}
				}
			}
			if found.Status != tt.status || found.Say != tt.say {
				t.Errorf("got %s %q\nwant %s %q", found.Status, found.Say, tt.status, tt.say)
			}
			if got := strings.Join(steps, " "); got != tt.steps {
				t.Errorf("steps %q, want %q: %+v", got, tt.steps, found.Steps)
			}
			cause := ""
			if found.Cause != nil {
				cause = found.Cause.ID
			}
			if cause != tt.cause {
				t.Errorf("cause %q, want %q", cause, tt.cause)
			}
		})
	}
}

// With two apps for one job, the answer is the same whatever their containers are called.
func TestTraceTwoApps(t *testing.T) {
	const (
		unwanted = `[{"key":5,"number":5,"title":"Fifth Film","year":2005,"wanted":false}]`
		wanted   = `[{"key":5,"number":5,"title":"Fifth Film","year":2005,"wanted":true}]`
		saved    = `[{"key":5,"number":5,"title":"Fifth Film","year":2005,"wanted":true,"file":{"path":"/library/b.mkv"}}]`
		moving   = `[{"of":5,"state":"moving"}]`
		stuck    = `[{"of":5,"state":"stuck"}]`
		ignores  = "Keeper isn't looking for Fifth Film (2005)."
	)
	tests := []struct {
		name                   string
		films, queue           string // What the first Keeper says.
		noSources              bool   // Its fault.
		otherFilms, otherQueue string // What the second one says.
		down, noKey            bool   // The second one's fault.
		status                 pack.Status
		say                    string
	}{
		{name: "one downloads it", films: unwanted, otherFilms: wanted, otherQueue: moving, status: engine.Stopped, say: "Fifth Film (2005) is downloading now."},
		{name: "one looks for it", films: unwanted, otherFilms: wanted, status: engine.Stopped, say: "Keeper hasn't found a download of Fifth Film (2005) yet."},
		{name: "one downloads it and one is stuck", films: wanted, queue: stuck, otherFilms: wanted, otherQueue: moving, status: engine.Stopped, say: "Fifth Film (2005) is downloading now."},
		{name: "both look for it, and one has no sources", films: wanted, noSources: true, otherFilms: wanted, status: engine.Stopped, say: "Keeper hasn't found a download of Fifth Film (2005) yet."},
		{name: "one is stuck and one still looks", films: wanted, otherFilms: wanted, otherQueue: stuck, status: engine.Stopped, say: "The download of Fifth Film (2005) is stuck in Keeper."},
		{name: "one saved it", films: wanted, queue: moving, otherFilms: saved, status: engine.Stopped, say: "Player doesn't list Fifth Film (2005)."},
		{name: "one has no key", films: unwanted, noKey: true, status: engine.Stopped, say: ignores + " Croft couldn't ask Keeper Two."},
		{name: "one is down", films: unwanted, down: true, status: engine.Stopped, say: ignores + " Croft couldn't ask Keeper Two."},
		{name: "one lacks it and one has no key", films: `[]`, noKey: true, status: pack.Unknown, say: "Croft can't tell where “fifth film” stopped. Croft needs a key for Keeper Two."},
	}
	for _, tt := range tests {
		for _, extra := range []string{"aaa", "zzz"} {
			t.Run(fmt.Sprintf("%s, in %s", tt.name, extra), func(t *testing.T) {
				c := newChain()
				c.desk.answers["/requests"] = `{"list":[]}`
				c.keeper.answers["/films"], c.keeper.answers["/queue"] = tt.films, cmp.Or(tt.queue, "[]")
				if tt.noSources {
					c.keeper.answers["/info"] = `{"name":"keeper","sources":false}`
				}
				second := &stack{key: "right", answers: map[string]string{"/info": `{"name":"keeper","sources":true}`, "/films": tt.otherFilms, "/queue": cmp.Or(tt.otherQueue, "[]")}}
				box := container(extra, "test/keeper-two", nil, "rslave")
				if tt.down {
					box["State"] = map[string]any{"ExitCode": 1}
				}
				c.also = parse(t, appPack("keeper-two", "Keeper Two", "film-manager", second.serveApp(t), keeperRest))
				c.alsoKey = map[bool]string{false: "right"}[tt.noKey]
				c.player.containers = append(c.player.containers, box)
				if found := c.trace(t, "fifth film"); found.Status != tt.status || found.Say != tt.say {
					t.Errorf("got %s %q\nwant %s %q: %+v", found.Status, found.Say, tt.status, tt.say, found.Steps)
				}
			})
		}
	}
}

// Some media servers can't list films in a way that Croft knows. It must say
// that it didn't ask, and not blame another one or say that there is none.
func TestTraceThroughAnAppItCantAsk(t *testing.T) {
	const cant = "Croft can't follow a film through Viewer yet."
	for _, tt := range []struct {
		name, title string
		alone       bool
		status      pack.Status
		say         string
	}{
		{"the other one has it", "odd film", false, pack.OK, "Nothing that Croft checked stops Odd Film (2001) from playing in Player."},
		{"the other one lacks it", "lost film", false, pack.Unknown, "Croft can't tell where Lost Film (1990) stopped. " + cant},
		{"it is the only one", "odd film", true, pack.Unknown, "Croft can't tell where Odd Film (2001) stopped. " + cant},
		{"the film got no further than an earlier app", "fifth film", false, engine.Stopped, "Keeper isn't looking for Fifth Film (2005). Croft couldn't ask Viewer."},
	} {
		for _, extra := range []string{"aaa", "zzz"} {
			t.Run(fmt.Sprintf("%s, in %s", tt.name, extra), func(t *testing.T) {
				c := newChain()
				c.keeper.answers["/films"] = strings.Replace(c.keeper.answers["/films"], "[", `[{"key":9,"number":9,"title":"Lost Film","year":1990,"wanted":true,"file":{"path":"/library/b.mkv"}},`, 1)
				viewer := &stack{key: "right", answers: map[string]string{"/info": `{"name":"viewer"}`}}
				c.also, c.alsoKey = parse(t, appPack("viewer", "Viewer", "media-server", viewer.serveApp(t), "calls:\n  info: {get: /info, effect: none}\n")), "right"
				c.player.containers = append(c.player.containers, container(extra, "test/viewer", nil, "rslave"))
				if tt.alone {
					c.player.containers = slices.DeleteFunc(c.player.containers, func(b map[string]any) bool { return b["Name"] == "/films" })
				}
				if found := c.trace(t, tt.title); found.Status != tt.status || found.Say != tt.say {
					t.Errorf("got %s %q\nwant %s %q: %+v", found.Status, found.Say, tt.status, tt.say, found.Steps)
				}
			})
		}
	}
}

// Everything a film manager knows about its films can be tens of megabytes.
func TestTraceLongList(t *testing.T) {
	c := newChain()
	filler := strings.Repeat(`{"key":9,"number":9,"title":"Filler","year":1990,"wanted":true,"about":"`+strings.Repeat("x", 1<<20)+`"},`, 9)
	c.keeper.answers["/films"] = "[" + filler + strings.TrimPrefix(c.keeper.answers["/films"], "[")
	if found := c.trace(t, "Fifth Film"); found.Say != "Keeper isn't looking for Fifth Film (2005)." {
		t.Errorf("got %+v", found)
	}
}

func titles(choices []engine.Choice) []string {
	var all []string
	for _, c := range choices {
		all = append(all, c.Title)
	}
	return all
}

// Croft asks which film is meant, and doesn't guess.
func TestTraceSeveralFilms(t *testing.T) {
	c := newChain()
	found := c.trace(t, "film")
	if want := []string{"Odd Film (2001)", "Second Film (2002)", "Fifth Film (2005)"}; !slices.Equal(titles(found.Choices), want) || found.Status != pack.Unknown || len(found.Steps) > 0 {
		t.Errorf("got %+v, want a choice of %q", found, want)
	}
	if want := "“film” can mean 3 films. Say which one, with its year."; found.Say != want {
		t.Errorf("Croft says %q, want %q", found.Say, want)
	}

	// The same name twice, and then the year settles it.
	c.keeper.answers["/films"] = `[{"key":1,"number":1,"title":"Odd Film","year":2001,"wanted":false},{"key":2,"number":9,"title":"Odd Film","year":1961,"wanted":false},{"key":3,"number":8,"title":"Odd Film Two","year":1999,"wanted":false}]`
	if found := c.trace(t, "Odd Film"); !slices.Equal(titles(found.Choices), []string{"Odd Film (1961)", "Odd Film (2001)"}) {
		t.Errorf("got %+v", found)
	}
	if found := c.trace(t, "Odd Film (1961)"); found.Say != "Keeper isn't looking for Odd Film (1961)." {
		t.Errorf("got %+v", found)
	}
}

func TestTraceRefusesAnEmptyTitle(t *testing.T) {
	for _, title := range []string{"", " ", "(1999)", "...", strings.Repeat("a", 500)} {
		if found, err := engine.Trace(t.Context(), engine.Config{}, "", title); err == nil {
			t.Errorf("%q: got %+v, want an error", title, found)
		}
	}
}

func TestTraceSaysWhereItStopped(t *testing.T) {
	for title, want := range map[string]string{
		"Third Film": "asking/film", "Fifth Film": "keeping/film", "Odd Film": "", "No Such Film": "",
	} {
		found := newChain().trace(t, title)
		if found.Stuck != want {
			t.Errorf("%s stopped at %q, want %q", title, found.Stuck, want)
		}
		if len(found.Apps) != 4 {
			t.Errorf("got %d apps, want 4", len(found.Apps))
		}
	}
}
