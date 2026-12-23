package overview_test

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

const failing = "Sites unavailable for more than 6 hours: Site One"

// pictured is the usual stack, with what the engine says about each app.
func pictured() engine.Report {
	r := stack()
	for i := range r.Apps {
		a := &r.Apps[i]
		a.Pack, a.Port, a.Restart = a.Container, 8000+i, []engine.Step{{Do: engine.Restart, Container: a.Container}}
	}
	for i := range r.Results {
		res := &r.Results[i]
		res.Topic, res.Say = pack.Running, res.App+" is running."
		if res.Place != "" {
			res.Topic, res.Say = pack.Playback, res.App+" can read A Film."
		}
	}
	return r
}

func paint(r engine.Report) overview.Picture { return overview.Paint(r, "media", stopped) }

// put adds a result about an app.
func put(r *engine.Report, container, check string, topic pack.Topic, status pack.Status, say string, change func(*engine.Result)) {
	res := engine.Result{ID: container + "/" + check, Container: container, Topic: topic, Status: status, Say: say}
	for _, a := range r.Apps {
		if a.Container == container {
			res.App = a.Name
		}
	}
	if change != nil {
		change(&res)
	}
	r.Results = append(r.Results, res)
}

func notes(short string, minor bool, texts ...string) func(*engine.Result) {
	return func(res *engine.Result) { res.Short, res.Minor, res.Notes = short, minor, texts }
}

func needsKey(res *engine.Result) {
	res.Status, res.Say, res.Short, res.NeedsKey, res.Played = pack.Unknown, "Croft needs a key for "+res.App+".", res.App+" needs an API key", true, false
	res.Fix, res.Evidence = &engine.Fix{Say: "Copy the key from its settings."}, []string{"It answered with HTTP status 401."}
}

func needsYes(res *engine.Result) { res.Status, res.NeedsYes, res.Played = pack.Unknown, true, false }

func appIn(t *testing.T, p overview.Picture, container string) overview.App {
	t.Helper()
	i := slices.IndexFunc(p.Apps, func(a overview.App) bool { return a.ID == container })
	if i < 0 {
		t.Fatalf("there is no %s", container)
	}
	return p.Apps[i]
}

// lines writes each check of an app on one line.
func lines(a overview.App) []string {
	var found []string
	for _, c := range a.Checks {
		found = append(found, fmt.Sprintf("%s: %s (%s)", c.Topic, c.Say, c.Health))
	}
	return found
}

// tell writes each problem on one line, with its apps and the routes that stop.
func tell(p overview.Picture) []string {
	var found []string
	for _, problem := range p.Problems {
		line := fmt.Sprintf("%s: %s. [%s]", problem.Health, problem.Title, strings.Join(problem.Apps, " "))
		if len(problem.Routes) > 0 {
			line += " stops " + strings.Join(problem.Routes, " ")
		}
		if problem.Action != nil {
			line += " -> " + problem.Action.Say
		}
		found = append(found, line)
	}
	return found
}

// ways writes each route on one line.
func ways(p overview.Picture) []string {
	var found []string
	for _, route := range p.Routes {
		var stops []string
		for _, stop := range route.Stops {
			stops = append(stops, fmt.Sprintf("%s %s", stop.Name, stop.Health))
		}
		found = append(found, fmt.Sprintf("%s, %s, %s: %s", route.ID, route.Health, route.Line, strings.Join(stops, ", ")))
	}
	return found
}

const (
	streamWorks = "usenet-streamed, ok, A film played just now: Find ok, Fetch ok, Mount ok, Watch ok"
	diskWorks   = "usenet-downloaded, ok, A film played just now: Find ok, Download ok, Watch ok"
)

func TestPaint(t *testing.T) {
	fix := &engine.Fix{Say: "Start it again.", Command: "docker start it", Steps: []engine.Step{{Do: engine.Start}}}
	tests := []struct {
		name     string
		change   func(*engine.Report)
		health   overview.Health
		headline string
		problems []string
		routes   []string
	}{
		{"working", func(*engine.Report) {}, overview.Fine, "Everything works", nil, []string{streamWorks, diskWorks}},
		{
			"nobody asked to test playback", func(r *engine.Report) { set(r, "player/plays@mounter", needsYes) },
			overview.Unknown, "No problems found, streamed playback not tested",
			[]string{"unknown: Streamed playback not tested. [player] -> Test playback"},
			[]string{"usenet-streamed, unknown, Playback not tested: Find ok, Fetch ok, Mount ok, Watch unknown", diskWorks},
		},
		{
			"an app is still loading", load,
			overview.Unknown, "Streamer is still loading its library",
			[]string{"unknown: Streamer is still loading its library. [stream player]"},
			[]string{"usenet-streamed, unknown, Not fully checked: Find ok, Fetch unknown, Mount ok, Watch unknown", diskWorks},
		},
		{
			"nothing played", func(r *engine.Report) {
				set(r, "player/plays@mounter", needsYes)
				set(r, "player/plays", func(res *engine.Result) { res.Status, res.Played = pack.Skipped, false })
			},
			overview.Unknown, "No problems found, playback not tested",
			[]string{"unknown: Playback not tested. [player] -> Test playback"},
			[]string{"usenet-streamed, unknown, Playback not tested: Find ok, Fetch ok, Mount ok, Watch unknown", "usenet-downloaded, unknown, Playback not tested: Find ok, Download ok, Watch unknown"},
		},
		{
			"the mount's app stopped", func(r *engine.Report) {
				fail(r, "mounter/running", "The mount died because Mounter stopped.")
				set(r, "mounter/running", func(res *engine.Result) { res.Short, res.Stopped, res.Fix = "Mounter stopped", &stopped, fix })
				block(r, "player/plays@mounter", "mounter/running")
				put(r, "finder", "folders@mounter", pack.Storage, engine.Blocked, engine.Waits, func(res *engine.Result) { res.BlockedBy, res.Place = "mounter/running", "mounter" })
			},
			overview.Broken, "Streamed films won't play",
			[]string{"broken: Mounter stopped. [mounter player finder] stops usenet-streamed -> Fix it"},
			[]string{"usenet-streamed, broken, Stops at Mount: Find unknown, Fetch ok, Mount broken, Watch unknown", diskWorks},
		},
		{
			"the finder stopped", func(r *engine.Report) { fail(r, "finder/running", "Finder stopped.") },
			overview.Broken, "New episodes won't be found",
			[]string{"broken: Finder stopped. [finder] stops usenet-streamed usenet-downloaded"},
			[]string{"usenet-streamed, broken, Stops at Find: Find broken, Fetch ok, Mount ok, Watch ok", "usenet-downloaded, broken, Stops at Find: Find broken, Download ok, Watch ok"},
		},
		{
			"an app complains", func(r *engine.Report) {
				put(r, "finder", "sites", pack.Accounts, pack.Broken, "Finder says: No sites.", func(res *engine.Result) { res.Short = "Finder can't use its sites" })
			},
			overview.Broken, "Finder can't use its sites",
			[]string{"broken: Finder can't use its sites. [finder] -> Open Finder"},
			[]string{"usenet-streamed, broken, Problem at Find: Find broken, Fetch ok, Mount ok, Watch ok", "usenet-downloaded, broken, Problem at Find: Find broken, Download ok, Watch ok"},
		},
		{
			"a full disk that two sources use", func(r *engine.Report) {
				r.Apps = append(r.Apps, engine.App{Container: "sharer", Name: "Sharer", Job: pack.DownloadClient, Source: pack.Torrents})
				put(r, "sharer", "room@/srv", pack.Storage, engine.Blocked, engine.Waits, func(res *engine.Result) { res.BlockedBy = "loader/room@/srv" })
				put(r, "loader", "room@/srv", pack.Storage, pack.Broken, "The disk at /srv is full.", func(res *engine.Result) { res.Down, res.FullDisk = true, "/srv" })
			},
			overview.Broken, "New films won't arrive",
			[]string{"broken: The disk at /srv is full. [loader sharer] stops usenet-downloaded torrents"},
			[]string{
				streamWorks, "usenet-downloaded, broken, Disk full: Find ok, Download broken, Watch ok",
				"torrents, unknown, Disk full: Find ok, Download unknown, Watch ok",
			},
		},
		{
			"no key", func(r *engine.Report) {
				put(r, "finder", "folders", pack.Storage, pack.Unknown, "", needsKey)
				put(r, "finder", "warnings", pack.Reports, pack.Unknown, "", needsKey)
			},
			overview.Unknown, "1 thing to look at, not all checked",
			[]string{"unknown: Finder needs an API key. [finder] -> Add key"},
			[]string{"usenet-streamed, unknown, A film played, not all checked: Find unknown, Fetch ok, Mount ok, Watch ok", "usenet-downloaded, unknown, A film played, not all checked: Find unknown, Download ok, Watch ok"},
		},
		{
			"a small note", func(r *engine.Report) {
				put(r, "finder", "own", pack.Reports, pack.OK, "Finder has a warning.", notes("", true, "New update is available"))
			},
			overview.Fine, "Everything works", nil, []string{streamWorks, diskWorks},
		},
		{
			"no player", func(r *engine.Report) { r.Apps, r.Results = r.Apps[:4], r.Results[:4] },
			overview.Unknown, "No problems found, playback not tested", nil,
			[]string{"usenet-streamed, unknown, No media server to test: Find ok, Fetch ok, Mount ok", "usenet-downloaded, unknown, No media server to test: Find ok, Download ok"},
		},
		{"nothing known", func(r *engine.Report) { r.Apps, r.Results = nil, nil }, overview.Unknown, "Nothing set up yet", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := pictured()
			tt.change(&r)
			got := paint(r)
			if got.Health != tt.health || got.Headline != tt.headline {
				t.Errorf("%s, %q, want %s, %q", got.Health, got.Headline, tt.health, tt.headline)
			}
			if problems := tell(got); !slices.Equal(problems, tt.problems) {
				t.Errorf("problems:\n%s\nwant:\n%s", strings.Join(problems, "\n"), strings.Join(tt.problems, "\n"))
			}
			if routes := ways(got); !slices.Equal(routes, tt.routes) {
				t.Errorf("routes:\n%s\nwant:\n%s", strings.Join(routes, "\n"), strings.Join(tt.routes, "\n"))
			}
		})
	}
}

// Three apps report one search site. The one that has it doesn't add a name.
func TestOneWarningThatAppsRepeat(t *testing.T) {
	r := pictured()
	r.Apps = append(r.Apps, engine.App{Container: "films", Name: "Films", Job: pack.FilmManager}, engine.App{Container: "index", Name: "Index", Job: pack.IndexerManager, About: engine.About{Port: 9000}})
	for _, container := range []string{"finder", "films"} {
		put(&r, container, "sites", pack.Accounts, pack.OK, "It has a warning.", notes(r.Results[0].App+" has trouble with a site", false, failing+" (Index)"))
	}
	put(&r, "index", "sites", pack.Accounts, pack.OK, "It has a warning.", notes("Index has trouble with a site", false, failing))
	got := paint(r)
	if want := []string{"warning: Index has trouble with a site. [index finder films] -> Open Index"}; !slices.Equal(tell(got), want) {
		t.Fatalf("got %q, want %q", tell(got), want)
	}
	if got.Headline != "Working, with 1 thing to look at" || got.Health != overview.Warning {
		t.Errorf("%s, %q", got.Health, got.Headline)
	}
	problem := got.Problems[0]
	if problem.ID != "index/sites" || problem.Why != failing || !slices.Contains(problem.Saw, "Films: "+failing+" (Index)") {
		t.Errorf("got %+v", problem)
	}
	if a := appIn(t, got, "finder"); a.Health != overview.Warning || a.Line != "Has trouble with a site" || !slices.Contains(lines(a), "Accounts: Has trouble with a site (warning)") {
		t.Errorf("the app: %s, %q, %q", a.Health, a.Line, lines(a))
	}
	if route := got.Routes[0]; route.Health != overview.Warning || route.Line != "A film played, with a warning" || route.Stops[0].Health != overview.Warning || route.Stops[0].Word != "Has a warning" {
		t.Errorf("the route: %+v", route)
	}

	// Another message is another problem, unless one app says that both are its own.
	put(&r, "loader", "own", pack.Reports, pack.OK, "", notes("Loader has a warning", false, "Password is missing"))
	if got := paint(r); len(got.Problems) != 2 || got.Headline != "Working, with 2 things to look at" {
		t.Errorf("got %q, %q", got.Headline, tell(got))
	}
	r = pictured()
	put(&r, "finder", "a", pack.Reports, pack.OK, "", notes("Finder has a warning", false, "One (Player)"))
	put(&r, "loader", "a", pack.Reports, pack.OK, "", notes("Loader has a warning", false, "Two (Player)"))
	put(&r, "player", "a", pack.Reports, pack.OK, "", notes("Player has a warning", false, "One", "Two"))
	if got := paint(r); len(got.Problems) != 1 || got.Problems[0].ID != "player/a" || len(got.Problems[0].Saw) != 4 {
		t.Errorf("got %+v", got.Problems)
	}
}

func TestSmallNotesStayOnTheApp(t *testing.T) {
	const long = "Allowed hosts is not configured, so any name can lead to this app"
	r := pictured()
	put(&r, "finder", "own", pack.Reports, pack.OK, "Finder has a warning.", notes("", true, "New update is available", long))
	a := appIn(t, paint(r), "finder")
	want := []string{"Running: Running (ok)", "Reports: New update is available (ok)", "Reports: Has a warning (ok)"}
	if !slices.Equal(lines(a), want) || a.Health != overview.Fine || a.Line != "Working" {
		t.Errorf("%s, %q, %q, want %q", a.Health, a.Line, lines(a), want)
	}
	if !slices.Equal(a.Checks[2].Saw, []string{long}) || a.Checks[1].ID == a.Checks[2].ID {
		t.Errorf("got %+v", a.Checks)
	}
}

func TestChecksInAFewWords(t *testing.T) {
	r := pictured()
	r.Apps[2].Name = "Loader (second)"
	r.Apps = append(r.Apps, engine.App{Container: "old", Name: "Old 1.x", Job: pack.DownloadClient, Source: pack.Debrid})
	for _, tt := range []struct{ container, say, want string }{
		{"finder", "Finder answers.", "Answers"},
		{"finder", "Finder can reach Loader (second).", "Reaches Loader (second)"},
		{"finder", "Finder isn't avoiding a client.", "Not avoiding a client"},
		{"finder", "Finder's key for Player is wrong.", "Key for Player is wrong"},
		{"finder", "Croft can't tell whether Finder works, because its API doesn't answer.", "Croft can't tell whether it works"},
		{"finder", "Croft can't open every folder Finder uses.", "Croft can't open every folder it uses"},
		{"finder", "Player uses Finder's network.", "Player uses its network"},
		{"finder", "Finders keep it.", "Finders keep it"},
		{"finder", "élan is on.", "élan is on"},
		{"loader", "Loader has 3 films.", "Has 3 films"},
		{"loader", "Loader (second) is running.", "Running"},
		{"old", "Old has a provider.", "Has a provider"},
		{"mounter", "The mount works.", "The mount works"},
	} {
		s := r
		s.Results = slices.Clone(r.Results)
		put(&s, tt.container, "it", pack.Reports, pack.OK, tt.say, nil)
		a := appIn(t, paint(s), tt.container)
		if got := a.Checks[len(a.Checks)-1].Say; got != tt.want {
			t.Errorf("%q becomes %q, want %q", tt.say, got, tt.want)
		}
	}
	// Two apps of a kind keep their full names in a title.
	put(&r, "loader", "it", pack.Reports, pack.Broken, "Loader reports a problem.", nil)
	if got := paint(r).Problems[0].Title; got != "Loader (second) reports a problem" {
		t.Errorf("title %q", got)
	}
}

func TestWhatWasNotChecked(t *testing.T) {
	r := pictured()
	fail(&r, "loader/running", "Loader stopped.")
	block(&r, "player/plays", "loader/running")
	set(&r, "player/plays@mounter", needsYes)
	blocked := func(res *engine.Result) { res.BlockedBy, res.Peer = "loader/running", "loader" }
	put(&r, "finder", "reaches@loader", pack.Connections, engine.Blocked, engine.Waits, blocked)
	put(&r, "finder", "reaches@stream", pack.Connections, pack.OK, "Finder can reach Streamer.", func(res *engine.Result) { res.Peer = "stream" })
	put(&r, "finder", "a", pack.Storage, engine.Blocked, engine.Waits, blocked)
	put(&r, "finder", "b", pack.Storage, engine.Blocked, engine.Waits, blocked)
	put(&r, "finder", "c", pack.Storage, pack.Skipped, "Finder has no folders.", nil)
	got := paint(r)
	finder := appIn(t, got, "finder")
	want := []string{"Running: Running (ok)", "Connections: Connection to Loader not checked (unknown)", "Connections: Reaches Streamer (ok)", "Storage: Storage not checked (unknown)", "Storage: Has no folders (unknown)"}
	if !slices.Equal(lines(finder), want) || finder.Line != "Waits for Loader" || finder.Health != overview.Unknown {
		t.Errorf("%s, %q, %q", finder.Health, finder.Line, lines(finder))
	}
	if saw := finder.Checks[1].Saw; !slices.Equal(saw, []string{"First fix this: Loader stopped"}) {
		t.Errorf("it doesn't say why: %q", saw)
	}
	if want := []overview.Link{{To: "loader", Health: overview.Unknown}, {To: "stream", Health: overview.Fine}}; !slices.Equal(finder.Links, want) {
		t.Errorf("links %+v", finder.Links)
	}
	player := appIn(t, got, "player")
	if want := []string{"Running: Running (ok)", "Playback: Playback not tested (unknown)", "Playback: Streamed playback not tested (unknown)"}; !slices.Equal(lines(player), want) {
		t.Errorf("the player: %q", lines(player))
	}
	if test := got.Problems[len(got.Problems)-1]; test.Action == nil || test.Action.Kind != overview.TestPlay || !strings.Contains(test.Action.Costs, "1 MB of one film") {
		t.Errorf("the test: %+v", test)
	}
	if !got.Routes[0].Test || got.Routes[1].Test {
		t.Errorf("a person can test only the streamed route: %+v", got.Routes)
	}
}

func TestPlayerWithoutAKey(t *testing.T) {
	r := pictured()
	set(&r, "player/plays", needsKey)
	set(&r, "player/plays@mounter", needsKey)
	got := paint(r)
	if len(got.Problems) != 1 || got.Problems[0].Why != "Without a working key, Croft can't tell whether films play." || got.Problems[0].Action.App != "player" || got.Problems[0].Advice == "" {
		t.Errorf("got %+v", got.Problems)
	}
	if got.Headline != "1 thing to look at, playback not tested" {
		t.Errorf("headline %q", got.Headline)
	}
	a := appIn(t, got, "player")
	want := []string{"Running: Running (ok)", "Accounts: Needs an API key (unknown)", "Playback: Playback not tested (unknown)", "Playback: Streamed playback not tested (unknown)"}
	if !slices.Equal(lines(a), want) || a.Line != "Needs an API key" {
		t.Errorf("%q, %q", a.Line, lines(a))
	}
}

func TestAppsBesideTheRoutes(t *testing.T) {
	r := pictured()
	for _, job := range []pack.Job{pack.Subtitles, pack.Statistics, pack.ReverseProxy, pack.ChallengeSolver, pack.Scraper, pack.OwnChain, pack.VPN, pack.Database, pack.MusicManager, pack.MusicServer, pack.BookManager, pack.BookServer, pack.Tunnel, pack.SignInPage, pack.ProxyManager, pack.DatabaseAdmin, pack.AdultManager, pack.LibraryCleaner, pack.Helper} {
		r.Apps = append(r.Apps, engine.App{Container: string(job), Name: "Helper", Job: job})
		put(&r, string(job), "running", pack.Running, pack.OK, "Helper is running.", nil)
	}
	got := paint(r)
	if !slices.Equal(ways(got), []string{streamWorks, diskWorks}) || len(got.Apps) != 24 {
		t.Errorf("%d apps, routes %q", len(got.Apps), ways(got))
	}
	set(&r, "vpn/running", func(res *engine.Result) { res.Status, res.Down, res.Say = pack.Broken, true, "Helper stopped." })
	if got := paint(r); got.Headline != "Helper stopped" || len(got.Problems) != 1 || len(got.Problems[0].Routes) != 0 {
		t.Errorf("%q, %+v", got.Headline, got.Problems)
	}
}

func TestVPNInThePicture(t *testing.T) {
	r := withVPN()
	put(&r, "sharer", "network", pack.Connections, pack.OK, "Sharer uses the network of Tunnel.", nil)
	fail(&r, "tunnel/connected", "The VPN is down.")
	block(&r, "sharer/moving", "tunnel/connected")
	got := paint(r)
	if want := []string{"broken: The VPN is down. [tunnel sharer] stops torrents"}; got.Headline != "New films from torrents won't arrive" || !slices.Equal(tell(got), want) {
		t.Errorf("%q, %q", got.Headline, tell(got))
	}
	if why := got.Problems[0].Why; why != "Sharer uses this VPN, so expect no downloads until it works again." {
		t.Errorf("why %q", why)
	}
	if links := appIn(t, got, "sharer").Links; !slices.Equal(links, []overview.Link{{To: "tunnel", Health: overview.Fine}}) {
		t.Errorf("links %+v", links)
	}
}

func TestFactsInThePicture(t *testing.T) {
	r := pictured()
	r.Apps[0].Pack, r.Apps[0].Version = "it", "1.2"
	r.Apps[0].About = engine.About{What: "Finds TV", Group: pack.Find, Port: 80, Folders: []engine.Shared{{Path: "/srv", What: "TV"}}, NoRestart: "It stopped"}
	got := paint(r)
	if a := got.Apps[0]; a.Pack != "it" || a.What != "Finds TV" || a.Group != pack.Find || a.Port != 80 || a.Version != "1.2" || len(a.Folders) != 1 || a.CanRestart {
		t.Errorf("got %+v", a)
	}
	if !got.Apps[1].CanRestart || got.Server != "media" || !got.CheckedAt.Equal(stopped) || !slices.Equal(got.Others, []string{"stranger"}) {
		t.Errorf("got %+v", got)
	}
}

// The page reads every list, so none of them can be null.
func TestNoNullInThePicture(t *testing.T) {
	r := stack()
	fail(&r, "loader/running", "Loader stopped.")
	for _, report := range []engine.Report{r, {}} {
		got, err := json.Marshal(paint(report))
		if err != nil {
			t.Fatal(err)
		}
		if text := strings.ReplaceAll(string(got), `"action":null`, ""); strings.Contains(text, "null") {
			t.Errorf("got %s", text)
		}
	}
}

// Whatever the stack looks like, the picture hides no problem, and calls nothing
// fine that Croft didn't check. The terminal says the same.
func TestPaintIsHonest(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // The test must repeat exactly.
	for range 20000 {
		r := withSecondPlayer()
		for i := len(r.Apps) - 1; i >= 0; i-- {
			if random.IntN(5) == 0 {
				gone := r.Apps[i].Container
				r.Apps = slices.Delete(r.Apps, i, i+1)
				r.Results = slices.DeleteFunc(r.Results, func(res engine.Result) bool { return res.Container == gone || res.Place == gone })
			}
		}
		for i := range r.Results {
			res := &r.Results[i]
			res.Status = []pack.Status{pack.OK, pack.OK, pack.OK, pack.OK, pack.OK, pack.Broken, pack.Unknown, pack.Skipped}[random.IntN(8)]
			res.Say = "Says " + res.ID
			res.Down = random.IntN(2) == 0
			res.Played = res.Status == pack.OK && res.Place != "" && random.IntN(4) > 0
			res.NeedsYes = res.Status == pack.Unknown && res.Place != "" && res.Place != engine.Disk
			if res.Status == pack.OK && random.IntN(6) == 0 {
				res.Notes = []string{"Note of " + res.ID}
			}
		}
		for i := range r.Results {
			if by := r.Results[random.IntN(len(r.Results))]; by.Status == pack.Broken && r.Results[i].Status == pack.OK && random.IntN(3) == 0 {
				r.Results[i].Status, r.Results[i].BlockedBy, r.Results[i].Played, r.Results[i].Notes = engine.Blocked, by.ID, false, nil
			}
		}
		got, terminal := paint(r), overview.Build(r, stopped)
		told, err := json.Marshal(got.Problems)
		if err != nil {
			t.Fatal(err)
		}
		sure := true
		for _, res := range r.Results {
			if res.Status != pack.OK && res.Status != pack.Skipped {
				sure = false
			}
			listed := strings.Contains(string(told), `"`+res.ID+`"`)
			if want := res.Status == pack.Broken || res.Status == pack.Unknown && !res.NeedsYes || len(res.Notes) > 0; want != listed && !res.NeedsYes {
				t.Fatalf("%s is %s with notes %q, and listed is %v:\n%s", res.ID, res.Status, res.Notes, listed, told)
			}
			if i := slices.IndexFunc(got.Apps, func(a overview.App) bool { return a.ID == res.Container }); (res.Status != pack.OK && res.Status != pack.Skipped || len(res.Notes) > 0) && got.Apps[i].Health == overview.Fine {
				t.Fatalf("%s is fine, but %s is %s", res.App, res.ID, res.Status)
			}
		}
		if strings.Contains(got.Headline, "orks") && got.Headline != "Nothing set up yet" && !sure || (got.Health == overview.Broken) != (terminal.Status == pack.Broken) {
			t.Fatalf("%s, %q, but the terminal says %s: %+v", got.Health, got.Headline, terminal.Status, r.Results)
		}
		played := func(disk bool) bool {
			return slices.ContainsFunc(r.Results, func(res engine.Result) bool { return res.Played && (res.Place == engine.Disk) == disk })
		}
		for i, route := range got.Routes {
			if fine := route.Health == overview.Fine || route.Health == overview.Warning; fine && (terminal.Sources[i].Status != pack.OK || !played(route.ID == "usenet-downloaded" || route.ID == "disk")) {
				t.Fatalf("%+v, but the terminal says %+v", route, terminal.Sources[i])
			}
		}
	}
}
