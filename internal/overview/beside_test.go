package overview_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

// withSecondPlayer is the usual stack with another media server beside the first.
func withSecondPlayer() engine.Report {
	r := stack()
	r.Apps = append(r.Apps, engine.App{Container: "viewer", Name: "Viewer", Job: pack.MediaServer})
	for _, res := range r.Results {
		if res.Container == "player" {
			res.ID, res.Container, res.App, res.Say = strings.Replace(res.ID, "player", "viewer", 1), "viewer", "Viewer", "Viewer is fine."
			r.Results = append(r.Results, res)
		}
	}
	return r
}

// One media server that works must not hide one that doesn't, and one that
// doesn't must not make Croft say that nothing plays.
func TestTwoMediaServers(t *testing.T) {
	stop := func(r *engine.Report, container, app string) {
		fail(r, container+"/running", app+" stopped.")
		block(r, container+"/plays", container+"/running")
		block(r, container+"/plays@mounter", container+"/running")
	}
	const both = "Streamed films and downloaded films"
	tests := []struct {
		name           string
		change         func(*engine.Report)
		headline, note string
		// summaries are for the streamed source, then the one on disk.
		summaries []string
	}{
		{
			"both work", func(*engine.Report) {},
			"Everything Croft checked is working.", "That includes reading part of a real film from each source.",
			[]string{"Working", "Working"},
		},
		{
			"the second stopped", func(r *engine.Report) { stop(r, "viewer", "Viewer") },
			"Films won't play in Viewer. Viewer stopped.", both + " still play in Player.",
			[]string{"Broken at Play", "Broken at Play"},
		},
		{
			"the first stopped", func(r *engine.Report) { stop(r, "player", "Player") },
			"Films won't play in Player. Player stopped.", both + " still play in Viewer.",
			[]string{"Broken at Play", "Broken at Play"},
		},
		{
			"both stopped", func(r *engine.Report) {
				stop(r, "player", "Player")
				stop(r, "viewer", "Viewer")
			},
			"Films won't play. Player stopped.", "There is 1 more problem below.",
			[]string{"Broken at Play", "Broken at Play"},
		},
		{
			"the second can't see one library", func(r *engine.Report) {
				fail(r, "viewer/running", "Viewer can't see a folder in its Shows library.")
				set(r, "viewer/running", func(res *engine.Result) { res.Down = false })
				block(r, "viewer/plays", "viewer/running")
				block(r, "viewer/plays@mounter", "viewer/running")
			},
			"Viewer can't see a folder in its Shows library.", both + " still play in Player.",
			[]string{"Broken at Play", "Broken at Play"},
		},
		{
			"the second can't read from the mount", func(r *engine.Report) { fail(r, "viewer/plays@mounter", "Viewer can't read a film.") },
			"Streamed films won't play in Viewer. Viewer can't read a film.", "Streamed films still play in Player. Downloaded films still play.",
			[]string{"Broken at Play", "Working"},
		},
		{
			"the mount died", func(r *engine.Report) {
				fail(r, "mounter/running", "Mounter stopped.")
				block(r, "player/plays@mounter", "mounter/running")
				block(r, "viewer/plays@mounter", "mounter/running")
			},
			"Streamed films won't play. The mount is down.", "Downloaded films still play.",
			[]string{"Broken at the mount", "Working"},
		},
		{
			"Croft has no key for the second", func(r *engine.Report) {
				for _, id := range []string{"viewer/plays", "viewer/plays@mounter"} {
					set(r, id, func(res *engine.Result) { res.Status, res.Played = pack.Unknown, false })
				}
			},
			"No problems found, but Croft couldn't check everything.", both + " play in Player.",
			[]string{"Not fully checked", "Not fully checked"},
		},
		{
			"the second has no films yet", func(r *engine.Report) {
				for _, id := range []string{"viewer/plays", "viewer/plays@mounter"} {
					set(r, id, func(res *engine.Result) { res.Status, res.Played = pack.Skipped, false })
				}
			},
			"No problems found, but Croft couldn't check everything.", both + " play in Player.",
			[]string{"Not fully checked", "Not fully checked"},
		},
		{
			"nobody asked to read from the mount", func(r *engine.Report) {
				for _, id := range []string{"player/plays@mounter", "viewer/plays@mounter"} {
					set(r, id, func(res *engine.Result) { res.Status, res.NeedsYes, res.Played = pack.Unknown, true, false })
				}
			},
			"No problems found, but streamed playback isn't tested.", "Downloaded films play.",
			[]string{"Playback not checked", "Working"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := withSecondPlayer()
			tt.change(&r)
			o := overview.Build(r, stopped)
			if got := strings.Join(o.Headline, " "); got != tt.headline {
				t.Errorf("headline %q, want %q", got, tt.headline)
			}
			if o.Note != tt.note {
				t.Errorf("note %q, want %q", o.Note, tt.note)
			}
			if got := []string{o.Sources[0].Summary, o.Sources[1].Summary}; !slices.Equal(got, tt.summaries) {
				t.Errorf("summaries %q, want %q", got, tt.summaries)
			}
		})
	}
}

// withSubtitles is the usual stack, with an app that adds subtitles.
func withSubtitles() engine.Report {
	r := stack()
	r.Apps = append(r.Apps, engine.App{Container: "titler", Name: "Titler", Job: pack.Subtitles})
	r.Results = append(
		r.Results,
		engine.Result{ID: "titler/running", Container: "titler", App: "Titler", Status: pack.OK, Say: "Titler is fine."},
		engine.Result{ID: "titler/reaches-series-manager@finder", Container: "titler", App: "Titler", Peer: "finder", Status: pack.OK, Say: "Titler can reach Finder."},
		engine.Result{ID: "titler/sees-mount@mounter", Container: "titler", App: "Titler", Place: "mounter", Status: pack.OK, Say: "Titler sees the mount."},
	)
	return r
}

// Films arrive and play without subtitles, so a fault there claims nothing about films.
func TestSubtitlesAreBesideTheChain(t *testing.T) {
	const (
		plays  = "Streamed films and downloaded films still play."
		broken = "Subtitles, Broken at Fetch: Fetch (Broken)"
		works  = "Subtitles, Working: Fetch"
	)
	tests := []struct {
		name                 string
		change               func(*engine.Report)
		headline, note, last string
	}{
		{
			"working", func(*engine.Report) {},
			"Everything Croft checked is working.", "That includes reading part of a real film from each source.", works,
		},
		{
			"it stopped", func(r *engine.Report) { fail(r, "titler/running", "Titler stopped.") },
			"Titler stopped.", plays, broken,
		},
		{
			"its key is wrong", func(r *engine.Report) {
				fail(r, "titler/reaches-series-manager@finder", "Titler's key for Finder is wrong.")
				set(r, "titler/reaches-series-manager@finder", func(res *engine.Result) { res.Down = false })
			},
			"Titler's key for Finder is wrong.", plays, broken,
		},
		{
			"it can't see the mount", func(r *engine.Report) { fail(r, "titler/sees-mount@mounter", "Titler can't see the mount.") },
			"Titler can't see the mount.", plays, broken,
		},
		{
			"a small problem with films matters more", func(r *engine.Report) {
				fail(r, "titler/running", "Titler stopped.")
				fail(r, "finder/running", "Finder has a problem with one episode.")
				set(r, "finder/running", func(res *engine.Result) { res.Down = false })
			},
			"Finder has a problem with one episode.", plays + " There is 1 more problem below.", broken,
		},
		{
			"every film source is broken", func(r *engine.Report) { fail(r, "player/running", "Player stopped.") },
			"Films won't play. Player stopped.", "", works,
		},
		{
			"nobody asked to play a film", func(r *engine.Report) {
				for _, id := range []string{"player/plays", "player/plays@mounter"} {
					set(r, id, func(res *engine.Result) { res.Status, res.Played = pack.Unknown, false })
				}
			},
			"No problems found, but playback isn't tested.", "", works,
		},
		{
			"it shares a VPN with one source", func(r *engine.Report) {
				r.Apps = append(r.Apps, engine.App{Container: "tunnel", Name: "Tunnel", Job: pack.VPN})
				for i := range r.Apps {
					if r.Apps[i].Container == "titler" || r.Apps[i].Container == "loader" {
						r.Apps[i].NetworkOf = "tunnel"
					}
				}
				r.Results = append(r.Results, engine.Result{ID: "tunnel/connected", Container: "tunnel", App: "Tunnel", Status: pack.Broken, Down: true, Say: "The VPN is down."})
			},
			"New films won't arrive. The VPN is down.", plays, broken,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := withSubtitles()
			tt.change(&r)
			o := overview.Build(r, stopped)
			if got := strings.Join(o.Headline, " "); got != tt.headline {
				t.Errorf("headline %q, want %q", got, tt.headline)
			}
			if o.Note != tt.note {
				t.Errorf("note %q, want %q", o.Note, tt.note)
			}
			got := chains(o)
			if len(got) != 3 || got[2] != tt.last {
				t.Errorf("chains %q, want the last to be %q", got, tt.last)
			}
		})
	}
}

// A subtitle app and its VPN are all that Croft knows. There is no chain to show.
func TestOnlySubtitles(t *testing.T) {
	r := engine.Report{Apps: []engine.App{
		{Container: "titler", Name: "Titler", Job: pack.Subtitles, NetworkOf: "tunnel"},
		{Container: "tunnel", Name: "Tunnel", Job: pack.VPN},
	}}
	o := overview.Build(r, stopped)
	if got := chains(o); !slices.Equal(got, []string{"Subtitles, Working: Fetch"}) {
		t.Errorf("got %q", got)
	}
	if o.Note != "Croft found no media server, so it didn't test playback." {
		t.Errorf("note %q", o.Note)
	}
}

// Films arrive without these, so they get a line of their own.
func TestAppsBesideTheChain(t *testing.T) {
	for _, tt := range []struct {
		job  pack.Job
		name string
	}{{pack.Statistics, "Statistics"}, {pack.ReverseProxy, "Reverse proxy"}, {pack.ChallengeSolver, "Challenge solver"}, {pack.Scraper, "Scrapers"}, {pack.OwnChain, "Separate streaming apps"},
		{pack.MusicManager, "New music"}, {pack.MusicServer, "Music"}, {pack.BookManager, "New books"}, {pack.BookServer, "Books"},
		{pack.Tunnel, "Remote access"}, {pack.SignInPage, "Sign-in"}, {pack.ProxyManager, "Proxy settings"}, {pack.DatabaseAdmin, "Database pages"},
		{pack.AdultManager, "Adult videos"}, {pack.LibraryCleaner, "Library cleaner"}, {pack.Helper, "Helpers"}} {
		r := stack()
		r.Apps = append(r.Apps, engine.App{Container: "extra", Name: "Extra", Job: tt.job})
		r.Results = append(r.Results, engine.Result{ID: "extra/running", Container: "extra", App: "Extra", Status: pack.OK, Say: "Extra is running."})
		if got, want := chains(overview.Build(r, stopped)), tt.name+", Working: Run"; len(got) != 3 || got[2] != want {
			t.Errorf("chains %q, want the last to be %q", got, want)
		}
		fail(&r, "extra/running", "Extra stopped.")
		o := overview.Build(r, stopped)
		if got, want := chains(o), tt.name+", Broken: Run (Broken)"; got[2] != want || strings.Contains(got[0], "Broken") {
			t.Errorf("chains %q, want only the last to be broken, as %q", got, want)
		}
		if got := strings.Join(o.Headline, " ") + " " + o.Note; got != "Extra stopped. Streamed films and downloaded films still play." {
			t.Errorf("Croft says %q", got)
		}
	}
}

// An app for something else than films can share the apps that find and download them.
func TestOtherKindsShareApps(t *testing.T) {
	for _, job := range []pack.Job{pack.MusicManager, pack.BookManager, pack.AdultManager} {
		shared := func() engine.Report {
			r := stack()
			r.Apps = append(r.Apps, engine.App{Container: "extra", Name: "Extra", Job: job}, engine.App{Container: "seeker", Name: "Seeker", Job: pack.IndexerManager})
			r.Results = append(
				r.Results,
				engine.Result{ID: "extra/reaches@loader", Container: "extra", App: "Extra", Peer: "loader", Status: pack.OK, Say: "Extra can reach Loader."},
				engine.Result{ID: "seeker/reaches@extra", Container: "seeker", App: "Seeker", Peer: "extra", Status: pack.OK, Say: "Seeker can reach Extra."},
			)
			return r
		}
		for _, tt := range []struct{ broken, say, last string }{
			{"extra/reaches@loader", "Extra can't reach Loader.", "Broken: Run (Broken)"},
			{"seeker/reaches@extra", "Seeker can't reach Extra.", "Working: Run"},
		} {
			r := shared()
			fail(&r, tt.broken, tt.say)
			set(&r, tt.broken, func(res *engine.Result) { res.Down = false })
			o := overview.Build(r, stopped)
			if got := chains(o); len(got) != 3 || !strings.HasSuffix(got[2], tt.last) || strings.Contains(got[0]+got[1], "Broken") {
				t.Errorf("%s: %q, want %q at the end and no problem before it", tt.broken, got, tt.last)
			}
			if got := strings.Join(o.Headline, " ") + " " + o.Note; got != tt.say+" Streamed films and downloaded films still play." {
				t.Errorf("Croft says %q", got)
			}
		}
	}
}

// Without an app that finds films, what stops has nothing to do with films.
func TestNoFilms(t *testing.T) {
	for _, job := range []pack.Job{pack.MusicManager, pack.AdultManager} {
		r := engine.Report{
			Apps: []engine.App{
				{Container: "extra", Name: "Extra", Job: job},
				{Container: "seeker", Name: "Seeker", Job: pack.IndexerManager},
				{Container: "loader", Name: "Loader", Job: pack.DownloadClient, Source: pack.Torrents},
			},
			Results: []engine.Result{
				{ID: "loader/running", Container: "loader", App: "Loader", Status: pack.OK, Say: "Loader is running."},
				{ID: "seeker/running", Container: "seeker", App: "Seeker", Status: pack.OK, Say: "Seeker is running."},
			},
		}
		for id, say := range map[string]string{"loader/running": "Loader stopped.", "seeker/running": "Seeker stopped."} {
			broken := r
			broken.Results = slices.Clone(r.Results)
			fail(&broken, id, say)
			if got := strings.Join(overview.Build(broken, stopped).Headline, " "); got != say {
				t.Errorf("%s: Croft says %q, want %q", job, got, say)
			}
		}
	}
}

// A database that an app uses is part of what the app does. Otherwise it is on its own.
func TestDatabaseBesideTheChain(t *testing.T) {
	for _, used := range []bool{true, false} {
		r := stack()
		r.Apps = append(r.Apps, engine.App{Container: "tables", Name: "Tables", Job: pack.Database})
		r.Results = append(r.Results, engine.Result{ID: "tables/running", Container: "tables", App: "Tables", Status: pack.OK, Say: "Tables is running."})
		say, last := "Tables stopped.", "Database, Broken: Run (Broken)"
		if used {
			for i := range r.Apps {
				if r.Apps[i].Container == "finder" {
					r.Apps[i].DataIn = "tables"
				}
			}
			say, last = "New episodes won't be found. Tables stopped.", ""
		}
		fail(&r, "tables/running", "Tables stopped.")
		o := overview.Build(r, stopped)
		if got := strings.Join(o.Headline, " "); got != say {
			t.Errorf("Croft says %q, want %q", got, say)
		}
		got := chains(o)
		if used && (len(got) != 2 || !strings.Contains(got[0], "Broken at Find") || !strings.Contains(got[1], "Broken at Find")) || !used && (len(got) != 3 || got[2] != last) {
			t.Errorf("used is %v, and the chains are %q", used, got)
		}
	}
}
