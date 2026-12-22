package engine_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// line sums up a listed item, with "+" for one that is still to come.
func line(l engine.Listed) string {
	added, waits := "none", ""
	if !l.Added.IsZero() {
		added = l.Added.Format("2006-01-02")
	}
	if l.Waiting {
		waits = "+"
	}
	return fmt.Sprintf("%s%s %s %d %s, %s: %s", waits, l.Kind, l.Title, l.Year, added, l.State, l.Say)
}

func track(l engine.Listed) string {
	var stops []string
	for _, p := range l.Stops {
		stops = append(stops, strings.TrimSpace(string(p.At)+" "+string(p.State)))
	}
	return strings.Join(stops, ", ")
}

func lines(l engine.List) (all []string) {
	for _, one := range l.Items {
		all = append(all, line(one))
	}
	for _, u := range l.Unnamed {
		all = append(all, fmt.Sprintf("%d %s in %s, %s: %s", u.Count, u.Kind, u.App.Name, u.State, u.Say))
	}
	return all
}

const (
	odd      = "film Odd Film 2001 2026-12-19, arrived: In Player"
	second   = "film Second Film 2002 2026-12-20, arrived: In Player"
	later    = "+film Later Film 2005 none, stuck: Nothing found yet"
	approves = "1 film in Desk, approval: Waits for your yes"
)

func TestRequests(t *testing.T) {
	tests := []struct {
		name   string
		change func(*chain)
		want   []string
		why    []string
	}{
		{name: "what is still to come first, and then the newest", want: []string{later, second, odd, approves}},
		{name: "a wrong key", change: func(c *chain) { c.keeper.key = "wrong" }, why: []string{"Keeper didn't accept Croft's key."}, want: []string{approves}},
		{name: "no answer", change: func(c *chain) { c.keeper.noApp = true }, why: []string{"Croft didn't get an answer from Keeper."}, want: []string{approves}},
		{name: "it isn't running", change: func(c *chain) {
			c.player.containers[len(c.player.containers)-1]["State"] = object{}
		}, why: []string{"Keeper isn't running."}, want: []string{approves}},
		{name: "no film manager", change: func(c *chain) {
			c.player.containers = c.player.containers[:len(c.player.containers)-1]
		}, why: []string{"Croft found no app here that keeps a list of what you want."}},
		{name: "no films yet", change: func(c *chain) { c.keeper.answers["/films"] = "[]" }, want: []string{approves}},
		{
			name: "downloading", change: func(c *chain) {
				c.keeper.answers["/queue"] = `[{"of":5,"state":"moving","size":300,"left":180},{"of":1,"state":"stuck"}]`
			},
			want: []string{"+film Later Film 2005 none, waiting: Downloading, 40%", second, odd, approves},
		},
		{
			name: "downloading, and nobody says how far it is", change: func(c *chain) { c.keeper.answers["/queue"] = `[{"of":5,"state":"moving"}]` },
			want: []string{"+film Later Film 2005 none, waiting: Downloading", second, odd, approves},
		},
		{
			name: "a queue that makes no sense", change: func(c *chain) { c.keeper.answers["/queue"] = `{}` },
			why:  []string{"Croft doesn't understand an answer from Keeper."},
			want: []string{"+film Later Film 2005 none, unsure: Croft can't tell", second, odd, approves},
		},
		{
			name: "not in the media server", change: func(c *chain) { c.player.answers["/everything"] = `{"items":[]}` },
			want: []string{"+film Second Film 2002 2026-12-20, stuck: Not in Player yet", "+film Odd Film 2001 2026-12-19, stuck: Not in Player yet", later, approves},
		},
		{
			// Croft doesn't know whether they arrived, so it doesn't say so. They aren't on their way either.
			name: "a media server without a key", change: func(c *chain) { c.player.key = "" }, why: []string{"Croft needs a key for Player."},
			want: []string{later, "film Second Film 2002 2026-12-20, unsure: In the library", "film Odd Film 2001 2026-12-19, unsure: In the library", approves},
		},
		{
			name: "somebody put it in the media server by hand", change: func(c *chain) {
				c.player.answers["/everything"] = strings.Replace(c.player.answers["/everything"], "[", `[{"name":"Later Film","year":2005,"ids":{}},`, 1)
			},
			want: []string{second, odd, "film Later Film 2005 none, arrived: In Player", approves},
		},
		{
			name: "a request that waits for a film that is here", change: func(c *chain) {
				c.desk.answers["/requests"] = `{"list":[{"state":"waiting","film":{"number":1}},{"state":"waiting","film":{"number":5}}]}`
			},
			want: []string{"+film Later Film 2005 none, approval: Waits for your yes", second, odd},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newChain()
			c.keeper.answers["/films"] = `[
				{"key":1,"number":1,"title":"Odd\u001b Film","year":2001,"wanted":true,"file":{"path":"/library/b.mkv"},"since":"2026-12-19T10:00:00Z"},
				{"key":5,"number":5,"title":"Later Film","year":2005,"wanted":true,"since":"0001-01-01T00:00:00Z"},
				{"key":2,"number":2,"title":"Second Film","year":2002,"wanted":true,"file":{"path":"/library/a.mkv"},"since":"2026-12-20T10:00:00+01:00"}]`
			if tt.change != nil {
				tt.change(c)
			}
			found, err := engine.Requests(t.Context(), c.config(t))
			if err != nil {
				t.Fatal(err)
			}
			if got := lines(found); !slices.Equal(got, tt.want) || !slices.Equal(found.Why, tt.why) {
				t.Errorf("got %q and %q, want %q and %q", got, found.Why, tt.want, tt.why)
			}
			for _, asked := range []struct{ calls, may []string }{
				{c.keeper.calls, []string{"GET /queue", "GET /films"}}, {c.desk.calls, []string{"GET /requests"}}, {c.player.calls, []string{"GET /everything"}},
			} {
				if len(asked.calls) > len(asked.may) || slices.ContainsFunc(asked.calls, func(call string) bool { return !slices.Contains(asked.may, call) }) {
					t.Errorf("Croft asked for %q, and may ask only for %q", asked.calls, asked.may)
				}
			}
		})
	}
}

// A large library must not fill the page, and what is still to come must stay on it.
func TestRequestsOfALargeLibrary(t *testing.T) {
	c := newChain()
	all := []string{`{"key":0,"number":9999,"title":"Oldest Film","year":1950,"wanted":true,"since":"2020-01-01T00:00:00Z"}`}
	for i := range 1200 {
		all = append(all, fmt.Sprintf(`{"key":%d,"number":%[1]d,"title":"Film %d","year":2000,"file":{"path":"/library/b.mkv"},"since":"2026-01-01T%02d:%02d:%02dZ"}`, i+1, i, i/3600, i/60%60, i%60))
	}
	c.keeper.answers["/films"] = "[" + strings.Join(all, ",") + "]"
	c.player.key = ""
	found, err := engine.Requests(t.Context(), c.config(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Items) != 500 || found.Items[0].Title != "Oldest Film" || found.Items[1].Title != "Film 1199" {
		t.Errorf("got %d films, and the first are %+v", len(found.Items), found.Items[:2])
	}
}

// runnerRest is an app for series. Its episodes have an air date.
const runnerRest = `
  - {id: sources, after: [answers], call: info, must: {at: sources, is: true}, ok: Runner has sources., broken: Runner has no sources.}
needs: [{folder: streams, access: read}]
calls:
  info: {get: /info, effect: none}
  shows: {get: /shows, effect: none}
  episodes: {get: /episodes, query: {show: "{key}"}, effect: none}
  queue: {get: /queue, effect: none}
follow:
- call: shows
  each: .
  ids: {numbers: {at: number}, others: {at: other}}
  titles: [title]
  year: year
  added: since
  parts:
    one: episode
    many: episodes
    wanted: counts.aired
    here: counts.files
    while: [{at: wanted, is: true}]
    list: {call: episodes, each: ., id: id, name: "S{season} E{episode} {title}", only: [{at: wanted, is: true}], due: airs, got: {at: has, is: true}, file: path}
  queue: {call: queue, each: ., only: [{at: has, is: false}], item: show, item_id: key, part: episode, size: size, left: left}
  has: "Runner has every episode of {item}."
  lacks: {say: "Runner doesn't have {item}."}
  stops:
    - {queued: true, only: [{at: state, is: broken}], say: "The download of {item} failed.", short: Download failed, state: failed}
    - {queued: true, say: "{item} is downloading now.", short: "Downloading, {progress}", state: waiting}
    - {only: [{at: wanted, is: false}], say: "Runner isn't looking for {item}.", short: Runner isn't looking for it}
    - {only: [{at: counts.aired, is: 0}], say: "{item} hasn't aired yet.", short: Not out yet, state: waiting}
    - {say: "Runner is looking for {item}, but hasn't found a download yet.", short: Nothing found yet, after: [sources]}
`

// withShows is a chain with an app for series. It has one series of 3 episodes,
// of which the last two are missing, and a fourth that airs in a far future.
func withShows(t *testing.T) (*chain, *stack) {
	t.Helper()
	c := newChain()
	runner := &stack{key: "right", answers: map[string]string{
		"/info":  `{"name":"runner","sources":true}`,
		"/shows": `[{"key":7,"number":70,"other":700,"title":"Odd Show","year":2010,"wanted":true,"since":"2026-12-20T10:00:00Z","counts":{"aired":3,"files":1}}]`,
		"/episodes": `[{"id":1,"season":1,"episode":1,"title":"One","wanted":true,"has":true,"airs":"2010-01-01T00:00:00Z","path":"/library/b.mkv"},
			{"id":2,"season":1,"episode":2,"title":"Two","wanted":true,"has":false,"airs":"2010-01-02T00:00:00Z"},
			{"id":3,"season":1,"episode":3,"title":"Three\u001b","wanted":true,"has":false,"airs":"2010-01-03T00:00:00Z"},
			{"id":4,"season":1,"episode":4,"title":"Four","wanted":true,"has":false,"airs":"2999-01-04T00:00:00Z"},
			{"id":5,"season":1,"episode":5,"title":"No date","wanted":true,"has":false},
			{"id":6,"season":0,"episode":1,"title":"Extra","wanted":false,"has":false,"airs":"2010-01-05T00:00:00Z"}]`,
		"/queue": `[]`,
	}}
	c.player.answers["/shows"] = `{"items":[{"name":"The Odd Show","year":2010,"ids":{"other":"700"}}]}`
	c.also, c.alsoKey = parse(t, appPack("runner", "Runner", "series-manager", runner.serveApp(t), runnerRest)), "right"
	c.player.containers = append(c.player.containers, container("aaa", "test/runner", nil, "rslave"))
	return c, runner
}

func TestRequestsOfSeries(t *testing.T) {
	const (
		show      = `{"key":7,"number":70,"other":700,"title":"Odd Show","year":2010,"wanted":%t,"since":"2026-12-20T10:00:00Z","counts":{"aired":%d,"files":%d}}`
		twoThree  = `[{"show":7,"episode":2,"has":false,"state":"moving","size":100,"left":50},{"show":7,"episode":3,"has":false,"state":"moving","size":100,"left":90}`
		odd       = "Odd Show 2010 2026-12-20, "
		notShowed = "asked arrived, found arrived, saved arrived, shown"
	)
	tests := []struct {
		name        string
		wanted      bool
		aired, here int
		change      func(*chain, *stack)
		want, track string
	}{
		{name: "some are missing", wanted: true, aired: 3, here: 1, want: "+tv " + odd + "stuck: 2 episodes missing", track: "asked arrived, found stuck, saved, shown"},
		{name: "one is missing", wanted: true, aired: 3, here: 2, want: "+tv " + odd + "stuck: 1 episode missing", track: "asked arrived, found stuck, saved, shown"},
		{name: "all are missing", wanted: true, aired: 3, want: "+tv " + odd + "stuck: Nothing found yet", track: "asked arrived, found stuck, saved, shown"},
		{name: "every one that aired is here", wanted: true, aired: 3, here: 3, want: "tv " + odd + "arrived: In Player", track: notShowed + " arrived"},
		{name: "nothing has aired", wanted: true, want: "+tv " + odd + "waiting: Not out yet", track: "asked arrived, found waiting, saved, shown"},
		{name: "nobody looks for the rest", aired: 3, here: 1, want: "tv " + odd + "arrived: In Player", track: notShowed + " arrived"},
		{name: "nobody looks for it", aired: 3, want: "+tv " + odd + "stuck: Runner isn't looking for it", track: "asked arrived, found stuck, saved, shown"},
		{
			name: "both are downloading", wanted: true, aired: 3, here: 1, change: func(_ *chain, r *stack) { r.answers["/queue"] = twoThree + "]" },
			want: "+tv " + odd + "waiting: Downloading, 30%", track: "asked arrived, found arrived, fetched waiting, saved, shown",
		},
		{
			name: "one is downloading", wanted: true, aired: 4, here: 1, change: func(_ *chain, r *stack) { r.answers["/queue"] = twoThree + "]" },
			want: "+tv " + odd + "stuck: 3 episodes missing", track: "asked arrived, found stuck, saved, shown",
		},
		{
			name: "one failed", wanted: true, aired: 4, here: 1, change: func(_ *chain, r *stack) {
				r.answers["/queue"] = twoThree + `,{"show":7,"episode":4,"has":false,"state":"broken"}]`
			},
			want: "+tv " + odd + "failed: Download failed", track: "asked arrived, found arrived, fetched failed, saved, shown",
		},
		{
			name: "a better copy is downloading", wanted: true, aired: 3, here: 2, change: func(_ *chain, r *stack) {
				r.answers["/queue"] = `[{"show":7,"episode":1,"has":true,"state":"moving","size":100,"left":50}]`
			},
			want: "+tv " + odd + "stuck: 1 episode missing", track: "asked arrived, found stuck, saved, shown",
		},
		{
			name: "a new season waits for a yes", wanted: true, aired: 3, here: 3, change: func(c *chain, _ *stack) {
				c.desk.answers["/show-requests"] = `{"list":[{"state":"sent","film":{"number":70}},{"state":"waiting","film":{"number":70}}]}`
			},
			want: "+tv " + odd + "approval: Waits for your yes", track: "asked approval, found, saved, shown",
		},
		{
			name: "nobody asked", wanted: true, aired: 3, here: 3, change: func(c *chain, _ *stack) { c.desk.answers["/show-requests"] = `{"list":[]}` },
			want: "tv " + odd + "arrived: In Player", track: "found arrived, saved arrived, shown arrived",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, runner := withShows(t)
			runner.answers["/shows"] = "[" + fmt.Sprintf(show, tt.wanted, tt.aired, tt.here) + "]"
			c.desk.answers["/show-requests"] = `{"list":[{"state":"sent","film":{"number":70}}]}`
			if tt.change != nil {
				tt.change(c, runner)
			}
			found, err := engine.Requests(t.Context(), c.config(t))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(found.Kinds, []pack.Kind{pack.TV, pack.Film}) || len(found.Items) == 0 {
				t.Fatalf("got %+v", found)
			}
			if first := found.Items[0]; line(first) != tt.want || track(first) != tt.track {
				t.Errorf("got %q, %q\nwant %q, %q", line(first), track(first), tt.want, tt.track)
			}
			if want := []string{"GET /queue", "GET /shows"}; !slices.Equal(runner.calls, want) {
				t.Errorf("Croft asked for %q, want %q", runner.calls, want)
			}
		})
	}
}

// Without a name, Croft only says how many there are.
func TestRequestsWithoutAName(t *testing.T) {
	c, _ := withShows(t)
	c.desk.answers["/show-requests"] = `{"list":[{"state":"waiting","film":{"number":1}},{"state":"waiting","film":{"number":2}},{"state":"waiting","film":{"number":2}},
		{"state":"refused","film":{"number":3}},{"state":"sent","film":{"number":4}}]}`
	found, err := engine.Requests(t.Context(), c.config(t))
	if err != nil {
		t.Fatal(err)
	}
	got := lines(engine.List{Unnamed: found.Unnamed})
	want := []string{"2 tv in Desk, approval: Waits for your yes", "1 tv in Desk, failed: Desk couldn't pass it on", approves}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTraceSeries(t *testing.T) {
	const missing = "2 of 3 episodes of Odd Show (2010) are missing. "
	tests := []struct {
		name   string
		change func(*chain, *stack)
		status pack.Status
		say    string
		cause  string
		stuck  string
		parts  string
		// download is what the download client is doing.
		download string
	}{
		{
			name: "two are missing", status: engine.Stopped, say: missing + "Runner is looking for S1 E3 Three, but hasn't found a download yet.",
			stuck: "aaa/tv", parts: "1 of 3 episodes, S1 E3 Three stuck: Nothing found yet, S1 E2 Two stuck: Nothing found yet",
		},
		{
			name: "because of a problem", change: func(_ *chain, r *stack) { r.answers["/info"] = `{"name":"runner","sources":false}` }, status: engine.Stopped,
			say: missing + "Runner is looking for S1 E3 Three, but hasn't found a download yet. The likely cause: Runner has no sources.", cause: "aaa/sources",
			stuck: "aaa/tv", parts: "1 of 3 episodes, S1 E3 Three stuck: Nothing found yet, S1 E2 Two stuck: Nothing found yet",
		},
		{
			name: "one is downloading", change: func(_ *chain, r *stack) {
				r.answers["/queue"] = `[{"show":7,"episode":3,"has":false,"state":"moving","size":100,"left":38},{"show":8,"episode":2,"has":false,"state":"broken"}]`
			}, status: engine.Stopped, say: missing + "Runner is looking for S1 E2 Two, but hasn't found a download yet.",
			stuck: "aaa/tv", parts: "1 of 3 episodes, S1 E3 Three waiting: Downloading, 62%, S1 E2 Two stuck: Nothing found yet",
		},
		{
			name: "both are downloading", change: func(_ *chain, r *stack) {
				r.answers["/queue"] = `[{"show":7,"episode":3,"has":false,"state":"moving","size":100,"left":40},{"show":7,"episode":2,"has":false,"state":"moving","size":100,"left":60}]`
			}, status: engine.Stopped, say: missing + "S1 E3 Three is downloading now.", download: "Downloading, 50%",
			stuck: "aaa/tv", parts: "1 of 3 episodes, S1 E3 Three waiting: Downloading, 60%, S1 E2 Two waiting: Downloading, 40%",
		},
		{
			name: "every one is here", change: func(_ *chain, r *stack) {
				r.answers["/episodes"] = strings.ReplaceAll(r.answers["/episodes"], `"wanted":true,"has":false,"airs":"2010`, `"wanted":true,"has":true,"path":"/library/a/x.mkv","airs":"2010`)
				r.answers["/shows"] = strings.Replace(r.answers["/shows"], `"files":1`, `"files":3`, 1)
			}, status: pack.OK, say: "Nothing that Croft checked stops Odd Show (2010) from playing in Player.", parts: "3 of 3 episodes",
		},
		{
			name: "every one is here, but the mount died", change: func(c *chain, r *stack) {
				r.answers["/episodes"] = `[{"id":1,"season":1,"episode":1,"title":"One","wanted":true,"has":true,"airs":"2010-01-01T00:00:00Z","path":"/library/a/x.mkv"}]`
				r.answers["/shows"] = strings.Replace(r.answers["/shows"], `"aired":3`, `"aired":1`, 1)
				c.player.folders["/srv/mnt/remote"] = "dead"
			}, status: engine.Stopped, say: "The mount died, although Provider is still running, so Runner can't open Odd Show (2010).", cause: "source/mount",
			stuck: "aaa/tv-file", parts: "1 of 1 episode",
		},
		{
			name: "nothing has aired", change: func(_ *chain, r *stack) {
				r.answers["/episodes"] = `[{"id":4,"season":1,"episode":4,"title":"Four","wanted":true,"has":false,"airs":"2999-01-04T00:00:00Z"}]`
				r.answers["/shows"] = strings.Replace(r.answers["/shows"], `"aired":3,"files":1`, `"aired":0,"files":0`, 1)
				r.answers["/shows"] = strings.Replace(r.answers["/shows"], "Odd", "New", 1)
			}, status: engine.Stopped, say: "New Show (2010) hasn't aired yet.", stuck: "aaa/tv",
		},
		{
			name: "a new season waits for a yes", change: func(c *chain, _ *stack) {
				c.desk.answers["/show-requests"] = `{"list":[{"state":"sent","film":{"number":70}},{"state":"waiting","film":{"number":70}}]}`
			}, status: engine.Stopped, say: "Nobody has approved the request for Odd Show (2010) in Desk yet.",
			stuck: "asking/tv", parts: "1 of 3 episodes, S1 E3 Three stuck: Nothing found yet, S1 E2 Two stuck: Nothing found yet",
		},
		{
			name: "the app that knows the episodes is down", change: func(c *chain, _ *stack) {
				c.player.containers[len(c.player.containers)-1]["State"] = object{"ExitCode": 1}
			}, status: pack.Unknown, say: "Player has The Odd Show (2010), but Croft couldn't ask Runner whether episodes are missing.", stuck: "aaa/tv",
		},
		{
			name: "it can't name the episodes", change: func(_ *chain, r *stack) { r.answers["/episodes"] = `{}` }, status: engine.Stopped,
			say: missing + "Runner is looking for Odd Show (2010), but hasn't found a download yet.", stuck: "aaa/tv", parts: "1 of 3 episodes",
		},
		{
			name: "no counts", change: func(_ *chain, r *stack) {
				r.answers["/shows"] = `[{"key":7,"number":70,"other":700,"title":"Odd Show","year":2010,"wanted":true}]`
			}, status: pack.Unknown, say: "Player has Odd Show (2010), but Croft couldn't ask Runner whether episodes are missing.", stuck: "aaa/tv",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, runner := withShows(t)
			if tt.change != nil {
				tt.change(c, runner)
			}
			title := "odd show"
			if strings.Contains(tt.say, "New Show") {
				title = "new show"
			}
			found := c.trace(t, title)
			if found.Status != tt.status || found.Say != tt.say || found.Stuck != tt.stuck {
				t.Errorf("got %s %q at %q\nwant %s %q at %q: %+v", found.Status, found.Say, found.Stuck, tt.status, tt.say, tt.stuck, found.Steps)
			}
			if found.Kind != pack.TV {
				t.Errorf("the kind is %q", found.Kind)
			}
			cause, parts, download := "", "", ""
			if found.Cause != nil {
				cause = found.Cause.ID
			}
			if p := found.Parts; p != nil {
				parts = fmt.Sprintf("%d of %d %s", p.Here, p.Wanted, p.Word)
				for _, one := range p.Missing {
					parts += fmt.Sprintf(", %s %s: %s", one.Name, one.State, one.Say)
				}
			}
			if found.Download != nil {
				download = found.Download.Say
			}
			if cause != tt.cause || parts != tt.parts || download != tt.download {
				t.Errorf("got cause %q, parts %q, download %q\nwant %q, %q, %q", cause, parts, download, tt.cause, tt.parts, tt.download)
			}
		})
	}
}

// A long series must not fill the page.
func TestTraceNamesTheNewestParts(t *testing.T) {
	c, runner := withShows(t)
	var all []string
	for i := range 90 {
		all = append(all, fmt.Sprintf(`{"id":%d,"season":1,"episode":%[1]d,"title":"Part","wanted":true,"has":false,"airs":"2010-01-01T01:%02d:%02dZ"}`, i+1, i/60, i%60))
	}
	runner.answers["/episodes"] = "[" + strings.Join(all, ",") + "]"
	found := c.trace(t, "Odd Show")
	if p := found.Parts; p.Wanted != 90 || len(p.Missing) != 20 || p.Missing[0].Name != "S1 E90 Part" {
		t.Errorf("got %+v", p)
	}
}

// One title can be a film and a series.
func TestTraceTwoKinds(t *testing.T) {
	c, runner := withShows(t)
	runner.answers["/shows"] = strings.Replace(runner.answers["/shows"], `"Odd Show","year":2010`, `"Odd Film","year":2001`, 1)
	found := c.trace(t, "Odd Film")
	if want := []engine.Choice{{Kind: pack.TV, Title: "Odd Film (2001)"}, {Kind: pack.Film, Title: "Odd Film (2001)"}}; !slices.Equal(found.Choices, want) {
		t.Errorf("got %+v, want %+v", found.Choices, want)
	}
	if want := "“Odd Film” can mean 2 titles. Say which one, and of which kind."; found.Say != want {
		t.Errorf("Croft says %q, want %q", found.Say, want)
	}
	for _, kind := range pack.Kinds[:2] {
		found, err := engine.Trace(t.Context(), c.config(t), kind, "Odd Film (2001)")
		if err != nil || found.Kind != kind || found.Title != "Odd Film (2001)" {
			t.Errorf("%s: got %+v, %v", kind, found, err)
		}
	}
	if found := c.trace(t, "No Such Thing"); found.Say != "Croft found nothing called “No Such Thing” in Desk, Runner, Keeper or Player." || len(found.Steps) != 4 {
		t.Errorf("got %q with %+v", found.Say, found.Steps)
	}
}
