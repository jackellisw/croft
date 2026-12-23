package overview_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

var stopped = time.Date(2026, 12, 21, 21, 14, 0, 0, time.UTC)

// stack is two sources that share a player: one read through a mount, one on disk.
func stack() engine.Report {
	ok := func(container, app, check, place string) engine.Result {
		id := container + "/" + check
		if place != "" && place != engine.Disk {
			id += "@" + place
		}
		return engine.Result{ID: id, Container: container, App: app, Status: pack.OK, Say: app + " is fine.", Place: place, Played: place != ""}
	}
	return engine.Report{
		Apps: []engine.App{
			{Container: "finder", Name: "Finder", Job: pack.SeriesManager},
			{Container: "stream", Name: "Streamer", Job: pack.DownloadClient, Source: pack.UsenetStreamed},
			{Container: "loader", Name: "Loader", Job: pack.DownloadClient, Source: pack.UsenetDownloaded},
			{Container: "mounter", Name: "Mounter", Job: pack.StreamMount},
			{Container: "player", Name: "Player", Job: pack.MediaServer},
		},
		Results: []engine.Result{
			ok("finder", "Finder", "running", ""),
			ok("stream", "Streamer", "running", ""),
			ok("loader", "Loader", "running", ""),
			ok("mounter", "Mounter", "running", ""),
			ok("player", "Player", "running", ""),
			ok("player", "Player", "plays", engine.Disk),
			ok("player", "Player", "plays", "mounter"),
		},
		NotChecked: []string{"stranger"},
	}
}

func set(r *engine.Report, id string, change func(*engine.Result)) {
	change(&r.Results[slices.IndexFunc(r.Results, func(res engine.Result) bool { return res.ID == id })])
}

func fail(r *engine.Report, id, say string) {
	set(r, id, func(res *engine.Result) { res.Status, res.Say, res.Down, res.Played = pack.Broken, say, true, false })
}

func block(r *engine.Report, id, by string) {
	set(r, id, func(res *engine.Result) { res.Status, res.BlockedBy, res.Played = engine.Blocked, by, false })
}

// twoClients adds a client for torrents, and an app that has to say how all its clients are.
func twoClients(r *engine.Report) {
	r.Apps = append(r.Apps, engine.App{Container: "sharer", Name: "Sharer", Job: pack.DownloadClient, Source: pack.Torrents})
	r.Results = append(r.Results, engine.Result{ID: "finder/clients", Container: "finder", App: "Finder", Status: engine.Blocked, BlockedBy: "sharer/running"})
}

// load says that the streamer isn't ready yet, so nothing that it streams can be checked.
func load(r *engine.Report) {
	r.Results = append(r.Results, engine.Result{
		ID: "stream/library", Container: "stream", App: "Streamer", Topic: pack.Reports, Status: pack.Unknown, Loading: true, Say: "Streamer is still loading its library.",
	})
	block(r, "player/plays@mounter", "stream/library")
	set(r, "player/plays@mounter", func(res *engine.Result) { res.Say = "Croft can check this when Streamer is ready." })
}

func TestBuild(t *testing.T) {
	const (
		disk     = "Usenet, downloaded, Working: Find, Fetch, Play"
		streamed = "Usenet, streamed, Working: Find, Fetch, Mount, Play"
	)
	tests := []struct {
		name     string
		change   func(*engine.Report)
		headline string
		note     string
		chains   []string
	}{
		{
			"working", func(*engine.Report) {},
			"Everything Croft checked is working.", "That includes reading part of a real film from each source.",
			[]string{streamed, disk},
		},
		{
			"the mount's app stopped", func(r *engine.Report) {
				fail(r, "mounter/running", "The mount died because Mounter stopped.")
				set(r, "mounter/running", func(res *engine.Result) { res.Stopped = &stopped })
				block(r, "player/plays@mounter", "mounter/running")
			},
			"Streamed films won't play. The mount is down.", "Downloaded films still play.",
			[]string{"Usenet, streamed, Broken at the mount: Find, Fetch, Mount (Stopped), Play (Waiting)", disk},
		},
		{
			"nobody asked to read from the mount", func(r *engine.Report) {
				set(r, "player/plays@mounter", func(res *engine.Result) { res.Status, res.NeedsYes = pack.Unknown, true })
			},
			"No problems found, but streamed playback isn't tested.", "Downloaded films play.",
			[]string{"Usenet, streamed, Playback not checked: Find, Fetch, Mount, Play (Not checked)", disk},
		},
		{
			"an app is still loading", load,
			"No problems found, but Streamer is still loading its library.", "Downloaded films play.",
			[]string{"Usenet, streamed, Not fully checked: Find, Fetch (Not checked), Mount, Play (Waiting)", disk},
		},
		{
			"the player stopped", func(r *engine.Report) {
				fail(r, "player/running", "Player stopped.")
				block(r, "player/plays", "player/running")
				block(r, "player/plays@mounter", "player/running")
			},
			"Films won't play. Player stopped.", "",
			[]string{"Usenet, streamed, Broken at Play: Find, Fetch, Mount, Play (Broken)", "Usenet, downloaded, Broken at Play: Find, Fetch, Play (Broken)"},
		},
		{
			"only finding is broken", func(r *engine.Report) { fail(r, "finder/running", "Finder stopped.") },
			"New episodes won't be found. Finder stopped.", "Streamed films and downloaded films still play.",
			[]string{"Usenet, streamed, Broken at Find: Find (Broken), Fetch, Mount, Play", "Usenet, downloaded, Broken at Find: Find (Broken), Fetch, Play"},
		},
		{
			"an app complains but works", func(r *engine.Report) {
				fail(r, "loader/running", "Loader has a problem with one film.")
				set(r, "loader/running", func(res *engine.Result) { res.Down = false })
			},
			"Loader has a problem with one film.", "Streamed films and downloaded films still play.",
			[]string{streamed, "Usenet, downloaded, Broken at Fetch: Find, Fetch (Broken), Play"},
		},
		{
			"an app is down, and another complains closer to playback", func(r *engine.Report) {
				fail(r, "finder/running", "Finder stopped.")
				fail(r, "player/running", "Player has a problem with one folder.")
				set(r, "player/running", func(res *engine.Result) { res.Down = false })
			},
			"New episodes won't be found. Finder stopped.", "There is 1 more problem below.",
			[]string{"Usenet, streamed, Broken at Find: Find (Broken), Fetch, Mount, Play (Broken)", "Usenet, downloaded, Broken at Find: Find (Broken), Fetch, Play (Broken)"},
		},
		{
			"an app has a warning", func(r *engine.Report) {
				set(r, "loader/running", func(res *engine.Result) { res.Notes = []string{"An update is out."} })
			},
			"Everything Croft checked is working.", "That includes reading part of a real film from each source.",
			[]string{streamed, "Usenet, downloaded, Working, with 1 warning: Find, Fetch, Play"},
		},
		{
			"two sources save on a disk that is full", func(r *engine.Report) {
				r.Apps = append(r.Apps, engine.App{Container: "sharer", Name: "Sharer", Job: pack.DownloadClient, Source: pack.Torrents})
				r.Results = append(r.Results, engine.Result{ID: "sharer/room@/srv", Container: "sharer", App: "Sharer", Status: engine.Blocked, BlockedBy: "loader/running"})
				fail(r, "loader/running", "The disk at /srv is full.")
				set(r, "loader/running", func(res *engine.Result) { res.FullDisk = "/srv" })
			},
			"New films won't arrive. The disk at /srv is full.", "Streamed films and downloaded films still play.",
			[]string{streamed, "Usenet, downloaded, Disk full: Find, Fetch (Disk full), Play", "Torrents, Disk full: Find, Fetch (Disk full), Play"},
		},
		{
			"only one of two sources saves on a disk that is full", func(r *engine.Report) {
				r.Apps = append(r.Apps, engine.App{Container: "sharer", Name: "Sharer", Job: pack.DownloadClient, Source: pack.Torrents})
				r.Results = append(r.Results, engine.Result{ID: "sharer/room@/srv", Container: "sharer", App: "Sharer", Status: pack.Broken, Down: true, Say: "The disk at /srv is full.", FullDisk: "/srv"})
			},
			"New films from torrents won't arrive. The disk at /srv is full.", "Streamed films and downloaded films still play.",
			[]string{streamed, disk, "Torrents, Disk full: Find, Fetch (Disk full), Play"},
		},
		{
			"an app that both sources use can't say how its clients are", func(r *engine.Report) {
				twoClients(r)
				r.Results = append(r.Results,
					engine.Result{ID: "sharer/running", Container: "sharer", App: "Sharer", Status: pack.Broken, Down: true, Say: "Sharer stopped."},
					engine.Result{ID: "finder/reaches@sharer", Container: "finder", App: "Finder", Peer: "sharer", Status: engine.Blocked, BlockedBy: "sharer/running"},
					engine.Result{ID: "finder/reaches@loader", Container: "finder", App: "Finder", Peer: "loader", Status: pack.OK},
				)
			},
			"New films from torrents won't arrive. Sharer stopped.", "Streamed films and downloaded films still play.",
			// Croft has no answer about Finder and the client for streamed films.
			[]string{
				"Usenet, streamed, Not fully checked: Find (Waiting), Fetch, Mount, Play",
				"Usenet, downloaded, Working, but not fully checked: Find (Waiting), Fetch, Play",
				"Torrents, Broken at Fetch: Find (Waiting), Fetch (Broken), Play",
			},
		},
		{
			"both sources have the same problem", func(r *engine.Report) {
				twoClients(r)
				fail(r, "loader/running", "Loader stopped.")
				r.Results = append(r.Results,
					engine.Result{ID: "finder/reaches@sharer", Container: "finder", App: "Finder", Peer: "sharer", Status: engine.Blocked, BlockedBy: "loader/running"},
					engine.Result{ID: "finder/reaches@loader", Container: "finder", App: "Finder", Peer: "loader", Status: engine.Blocked, BlockedBy: "loader/running"},
				)
				set(r, "finder/clients", func(res *engine.Result) { res.BlockedBy = "loader/running" })
			},
			"New films won't arrive. Loader stopped.", "Streamed films and downloaded films still play.",
			[]string{"Usenet, streamed, Not fully checked: Find (Waiting), Fetch, Mount, Play", "Usenet, downloaded, Broken at Fetch: Find (Waiting), Fetch (Broken), Play", "Torrents, Not fully checked: Find (Waiting), Fetch, Play"},
		},
		{
			"two problems", func(r *engine.Report) {
				fail(r, "finder/running", "Finder stopped.")
				fail(r, "player/plays", "Player can't read a film.")
			},
			"Downloaded films won't play. Player can't read a film.", "Streamed films still play. There is 1 more problem below.",
			[]string{"Usenet, streamed, Broken at Find: Find (Broken), Fetch, Mount, Play", "Usenet, downloaded, Broken at Find: Find (Broken), Fetch, Play (Broken)"},
		},
		{
			"no download client that Croft knows", func(r *engine.Report) {
				r.Apps = slices.DeleteFunc(r.Apps, func(a engine.App) bool { return a.Source != "" })
			},
			"Everything Croft checked is working.", "That includes reading part of a real film from each source.",
			[]string{"From a mount, Working: Find, Mount, Play", "On disk, Working: Find, Play"},
		},
		{
			"no player", func(r *engine.Report) {
				r.Apps, r.Results = r.Apps[:4], r.Results[:4]
			},
			"Everything Croft checked is working.", "Croft found no media server, so it didn't test playback.",
			[]string{"Usenet, streamed, Working: Find, Fetch, Mount", "Usenet, downloaded, Working: Find, Fetch"},
		},
		{
			"nothing known", func(r *engine.Report) { r.Apps, r.Results = nil, nil },
			"Croft found no apps that it knows.", "", nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := stack()
			tt.change(&r)
			o := overview.Build(r, stopped)
			if got := strings.Join(o.Headline, " "); got != tt.headline {
				t.Errorf("headline %q, want %q", got, tt.headline)
			}
			if o.Note != tt.note {
				t.Errorf("note %q, want %q", o.Note, tt.note)
			}
			if got := chains(o); !slices.Equal(got, tt.chains) {
				t.Errorf("chains:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.chains, "\n"))
			}
		})
	}
}

// chains writes each source on one line, with a word after each step that isn't working.
func chains(o overview.Overview) []string {
	var lines []string
	for _, s := range o.Sources {
		var steps []string
		for _, step := range s.Steps {
			name := step.Name
			if step.Word != "" {
				name += " (" + step.Word + ")"
			}
			steps = append(steps, name)
		}
		lines = append(lines, fmt.Sprintf("%s, %s: %s", s.Name, s.Summary, strings.Join(steps, ", ")))
	}
	return lines
}

func TestStoppedMountExplainsItself(t *testing.T) {
	r := stack()
	fail(&r, "mounter/running", "The mount died because Mounter stopped.")
	set(&r, "mounter/running", func(res *engine.Result) { res.Stopped = &stopped })
	block(&r, "player/plays@mounter", "mounter/running")
	steps := overview.Build(r, stopped).Sources[0].Steps

	mount := steps[2].Details[0]
	if mount.Title != "Mounter stopped" || !mount.Stopped.Equal(stopped) || mount.Text != "Player reads streamed films through Mounter, so there is nothing to play." {
		t.Errorf("mount: %+v", mount)
	}
	play := steps[3].Details[0]
	if play.Title != "Playback wasn't checked" || play.Text != "Croft can't test streamed films until the problem with Mounter is fixed." {
		t.Errorf("play: %+v", play)
	}
}

// Croft can't ask every media server for a film. The reason isn't in the films then.
func TestPlayerThatCroftCantTest(t *testing.T) {
	r := stack()
	r.Results = slices.DeleteFunc(r.Results, func(res engine.Result) bool { return res.Place != "" })
	for _, source := range overview.Build(r, stopped).Sources {
		play := source.Steps[len(source.Steps)-1]
		if got := play.Details[0]; play.Status != pack.Unknown || got.Title != "Playback wasn't checked" || got.Text != "Croft has no way to test whether Player plays a film." {
			t.Errorf("%s: %s, %+v", source.Name, play.Status, got)
		}
	}
}

// One yes reads a film from every mount, so Croft must say how many before it asks.
func TestAskingToReadSaysHowMuch(t *testing.T) {
	r := stack()
	ask := func(res *engine.Result) { res.Status, res.NeedsYes = pack.Unknown, true }
	set(&r, "player/plays@mounter", ask)
	says := func() string { return overview.Build(r, stopped).Sources[0].Steps[3].Details[0].Text }
	if got := says(); !strings.Contains(got, "1 MB of one film") {
		t.Errorf("with one mount: %q", got)
	}
	r.Results = append(r.Results, engine.Result{ID: "player/plays@other", Container: "player", App: "Player", Status: pack.Unknown, NeedsYes: true, Place: "other"})
	if got := says(); !strings.Contains(got, "1 MB of each of 2 films") {
		t.Errorf("with two mounts: %q", got)
	}
}

// Whatever the stack looks like, a problem is never hidden and nothing is overclaimed.
func TestBuildIsHonest(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // The test must repeat exactly.
	for range 20000 {
		r := withSecondPlayer()
		r.Apps = append(r.Apps, engine.App{Container: "titler", Name: "Titler", Job: pack.Subtitles})
		r.Results = append(r.Results, engine.Result{ID: "titler/running", Container: "titler", App: "Titler"})
		for i := len(r.Apps) - 1; i >= 0; i-- {
			if random.IntN(4) == 0 {
				gone := r.Apps[i].Container
				r.Apps = slices.Delete(r.Apps, i, i+1)
				r.Results = slices.DeleteFunc(r.Results, func(res engine.Result) bool { return res.Container == gone || res.Place == gone })
			}
		}
		for i := range r.Results {
			res := &r.Results[i]
			res.Status = []pack.Status{pack.OK, pack.OK, pack.OK, pack.Broken, pack.Unknown, pack.Skipped}[random.IntN(6)]
			res.Say = "Says " + res.ID
			res.Down = random.IntN(2) == 0
			// An answer about a place doesn't mean that a film was read there.
			res.Played = res.Status == pack.OK && res.Place != "" && random.IntN(4) > 0
		}
		o := overview.Build(r, stopped)
		headline := strings.Join(o.Headline, " ")
		shown := fmt.Sprintf("%+v", o.Sources)

		read := map[bool]bool{} // by whether the film was on disk
		readBy := map[string]bool{}
		for _, res := range r.Results {
			if (res.Status == pack.Broken || res.Status == pack.Unknown) && strings.Contains(headline, "Everything") {
				t.Fatalf("%q, but %s is %s", headline, res.ID, res.Status)
			}
			if res.Status == pack.Broken && !strings.Contains(shown, "Says "+res.ID) {
				t.Fatalf("%s is broken, and nothing says so:\n%+v", res.ID, o)
			}
			if res.Played {
				read[res.Place == engine.Disk] = true
				readBy[res.App] = true
			}
		}
		if strings.Contains(o.Note, "ownloaded films") && !read[true] || strings.Contains(o.Note, "treamed films") && !read[false] {
			t.Fatalf("%q, but no such film was read: %+v", o.Note, r.Results)
		}
		for _, app := range []string{"Player", "Viewer"} {
			if strings.Contains(o.Note, app) && !readBy[app] {
				t.Fatalf("%q, but %s read nothing: %+v", o.Note, app, r.Results)
			}
		}
	}
}

// Without a key, every check of an app fails in the same way. Say it once.
func TestSameAdviceOnce(t *testing.T) {
	r := stack()
	for _, id := range []string{"a", "b"} {
		r.Results = append(r.Results, engine.Result{ID: "finder/" + id, Container: "finder", App: "Finder", Status: pack.Unknown, Say: "Croft needs a key for Finder."})
	}
	if got := overview.Build(r, stopped).Sources[0].Steps[0].Details; len(got) != 1 {
		t.Errorf("got %+v, want one detail", got)
	}
}

func TestEveryJobHasAStep(t *testing.T) {
	for _, job := range pack.Jobs {
		r := engine.Report{Apps: []engine.App{{Container: "it", Name: "It", Job: job}}}
		if job == pack.DownloadClient {
			r.Apps[0].Source = pack.Torrents
		}
		if o := overview.Build(r, stopped); len(o.Sources) != 1 || len(o.Sources[0].Steps) != 1 {
			t.Errorf("an app that does %q isn't shown: %+v", job, o.Sources)
		}
	}
	for _, source := range pack.Sources {
		r := engine.Report{Apps: []engine.App{{Container: "it", Name: "It", Job: pack.DownloadClient, Source: source}}}
		if o := overview.Build(r, stopped); o.Sources[0].Name == "" {
			t.Errorf("source %q has no name", source)
		}
	}
}
