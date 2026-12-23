// Package overview turns a report into what a person sees: one sentence, then
// the chain from request to playback for each source.
//
// The terminal and the web page both use it, so they can't disagree.
package overview

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// An Overview is the whole picture.
type Overview struct {
	Status pack.Status `json:"status"`
	// Headline is one or two short lines that say how things are.
	Headline []string `json:"headline"`
	// Note adds what still works, or what was proved. It can be empty.
	Note      string    `json:"note"`
	CheckedAt time.Time `json:"checked_at"`
	Sources   []Source  `json:"sources"`
	// NotChecked names the containers that Croft doesn't know.
	NotChecked []string `json:"not_checked"`
}

// A Source is one way films arrive, and its chain.
type Source struct {
	Name    string      `json:"name"`
	Status  pack.Status `json:"status"`
	Summary string      `json:"summary"`
	Steps   []Step      `json:"steps"`
	kind    kind
}

// A Step is one link in a chain.
type Step struct {
	Name   string      `json:"name"`
	Apps   []string    `json:"apps"`
	Status pack.Status `json:"status"`
	// Word says what is wrong, such as "Stopped". It is empty when the step works.
	Word    string   `json:"word"`
	Details []Detail `json:"details"`
	stage   stage
	// containers are where the apps run, in the same order.
	containers []string
	results    []engine.Result
	causes     []engine.Result
	// waits holds the IDs of the problems that keep Croft from checking more here.
	waits []string
	// players names the media servers that just read a film here and have no problem.
	players []string
	// warnings is how many things apps say about themselves here.
	warnings int
}

// A Detail explains a step.
type Detail struct {
	Title    string      `json:"title"`
	Stopped  *time.Time  `json:"stopped,omitempty"`
	Text     string      `json:"text"`
	Evidence []string    `json:"evidence,omitempty"`
	Fix      *engine.Fix `json:"fix,omitempty"`
	// Problem is the ID to ask a plan for, if Croft can fix this itself.
	Problem string `json:"problem,omitempty"`
	// Notes are things to know about apps that work.
	Notes []string `json:"notes,omitempty"`
	// Test is true when the user can ask Croft to test playback here.
	Test bool `json:"test,omitempty"`
}

// A kind describes a source in words.
type kind struct {
	source pack.Source
	name   string
	// films is how a sentence names what comes from it.
	films string
	// adjective goes before "playback" or "film".
	adjective string
	// from finishes "New films from" when only this source has a problem. It can be empty.
	from string
	// mounted is true when films are read through a mount instead of from disk.
	mounted bool
	// own is true for films in the mount of an app that is a chain of its own.
	own bool
	// beside is the job of an app that films don't need. No films come from there.
	// It is empty for a way that films arrive.
	beside pack.Job
}

// Croft can't tell which app fetched a film on disk, so every source that saves
// films to disk calls them downloaded.
var kinds = map[pack.Source]kind{
	pack.UsenetStreamed:   {name: "Usenet, streamed", films: "streamed films", adjective: "streamed", mounted: true},
	pack.UsenetDownloaded: {name: "Usenet, downloaded", films: "downloaded films", adjective: "downloaded"},
	pack.Debrid:           {name: "Debrid", films: "debrid films", adjective: "debrid", mounted: true},
	pack.Torrents:         {name: "Torrents", films: "downloaded films", adjective: "downloaded", from: "torrents"},
}

// These describe films when Croft doesn't know the app that fetched them.
var (
	unknownMount = kind{name: "From a mount", films: "streamed films", adjective: "streamed", mounted: true}
	ownMount     = kind{name: "From a separate app", films: "streamed films", adjective: "streamed", mounted: true, own: true}
	unknownDisk  = kind{name: "On disk", films: "films on disk", adjective: "disk"}
	newMusic     = kind{name: "New music", beside: pack.MusicManager}
	music        = kind{name: "Music", beside: pack.MusicServer}
	newBooks     = kind{name: "New books", beside: pack.BookManager}
	books        = kind{name: "Books", beside: pack.BookServer}
	subtitles    = kind{name: "Subtitles", beside: pack.Subtitles}
	statistics   = kind{name: "Statistics", beside: pack.Statistics}
	proxy        = kind{name: "Reverse proxy", beside: pack.ReverseProxy}
	solver       = kind{name: "Challenge solver", beside: pack.ChallengeSolver}
	scrapers     = kind{name: "Scrapers", beside: pack.Scraper}
	ownChains    = kind{name: "Separate streaming apps", beside: pack.OwnChain}
	tunnel       = kind{name: "Remote access", beside: pack.Tunnel}
	signIn       = kind{name: "Sign-in", beside: pack.SignInPage}
	proxyManager = kind{name: "Proxy settings", beside: pack.ProxyManager}
	databaseUI   = kind{name: "Database pages", beside: pack.DatabaseAdmin}
	adult        = kind{name: "Adult videos", beside: pack.AdultManager}
	cleaner      = kind{name: "Library cleaner", beside: pack.LibraryCleaner}
	helpers      = kind{name: "Helpers", beside: pack.Helper}
	// No app that Croft knows uses these.
	unusedDatabase = kind{name: "Database", beside: pack.Database}
	unusedVPN      = kind{name: "VPN", beside: pack.VPN}
)

type stage int

const (
	request stage = iota
	find
	fetch
	mount
	play
	aside // for an app that is no part of a chain
)

var stages = []struct {
	stage stage
	name  string
	jobs  []pack.Job
}{
	{request, "Request", []pack.Job{pack.RequestManager}},
	{find, "Find", []pack.Job{pack.SeriesManager, pack.FilmManager, pack.IndexerManager}},
	{fetch, "Fetch", []pack.Job{pack.DownloadClient, pack.Subtitles}},
	{mount, "Mount", []pack.Job{pack.StreamMount}},
	{play, "Play", []pack.Job{pack.MediaServer}},
	{aside, "Run", []pack.Job{pack.MusicManager, pack.MusicServer, pack.BookManager, pack.BookServer, pack.Statistics, pack.ReverseProxy, pack.Database, pack.ChallengeSolver, pack.Scraper, pack.OwnChain, pack.Tunnel, pack.SignInPage, pack.ProxyManager, pack.DatabaseAdmin, pack.AdultManager, pack.LibraryCleaner, pack.Helper}},
}

// Build makes the overview of a report.
func Build(r engine.Report, now time.Time) Overview {
	o := Overview{CheckedAt: now, Sources: []Source{}, NotChecked: r.NotChecked}
	for _, k := range sourcesIn(r) {
		o.Sources = append(o.Sources, build(r, k))
	}
	o.summarise(r)
	return o
}

// sourcesIn returns the sources this stack has.
func sourcesIn(r engine.Report) []kind {
	var found []kind
	has := func(mounted bool) bool {
		return slices.ContainsFunc(found, func(k kind) bool { return k.mounted == mounted })
	}
	for _, source := range pack.Sources {
		if slices.ContainsFunc(r.Apps, func(a engine.App) bool { return a.Source == source }) {
			k := kinds[source]
			k.source = source
			found = append(found, k)
		}
	}
	if !has(true) && slices.ContainsFunc(r.Apps, func(a engine.App) bool { return a.Job == pack.StreamMount }) {
		found = append(found, unknownMount)
	}
	if slices.ContainsFunc(r.Results, func(res engine.Result) bool { return res.Status != pack.Skipped && inOwnMount(r, res) }) {
		found = append(found, ownMount)
	}
	shows := func(k kind) bool {
		return slices.ContainsFunc(r.Apps, func(a engine.App) bool { return belongs(r, a, pack.Jobs, k) })
	}
	// Show films on disk if there are any or Croft can't tell, or if there is
	// nothing else to show an app under.
	onDisk := slices.ContainsFunc(r.Results, func(res engine.Result) bool {
		return res.Place == engine.Disk && slices.Contains([]pack.Status{pack.OK, pack.Broken, pack.Unknown}, res.Status)
	})
	left := slices.ContainsFunc(r.Apps, func(a engine.App) bool {
		return belongs(r, a, pack.Jobs, unknownDisk) && !slices.ContainsFunc(found, func(k kind) bool { return belongs(r, a, pack.Jobs, k) })
	})
	if !has(false) && (onDisk || left) {
		found = append(found, unknownDisk)
	}
	for _, k := range []kind{newMusic, music, newBooks, books, subtitles, statistics, proxy, solver, scrapers, ownChains, tunnel, signIn, proxyManager, databaseUI, adult, cleaner, helpers, unusedDatabase, unusedVPN} {
		if shows(k) {
			found = append(found, k)
		}
	}
	return found
}

// inOwnMount reports whether a result is about the mount of an app that is a chain of its own.
func inOwnMount(r engine.Report, res engine.Result) bool {
	return slices.ContainsFunc(r.Apps, func(a engine.App) bool { return a.Container == res.Place && a.Job == pack.OwnChain })
}

// usersOf returns the apps whose traffic goes through a VPN's container, or
// that keep their data in a database's.
func usersOf(r engine.Report, helper engine.App) []engine.App {
	return slices.DeleteFunc(slices.Clone(r.Apps), func(a engine.App) bool {
		uses := a.NetworkOf
		if helper.Job == pack.Database {
			uses = a.DataIn
		}
		return uses != helper.Container || a.Job == helper.Job
	})
}

// otherKinds lists the jobs that are about something else than films and shows.
var otherKinds = []pack.Job{pack.MusicManager, pack.MusicServer, pack.BookManager, pack.BookServer, pack.AdultManager}

// alone lists the jobs that are never part of the way films arrive.
var alone = append([]pack.Job{pack.Subtitles, pack.Statistics, pack.ReverseProxy, pack.ChallengeSolver, pack.Scraper, pack.OwnChain, pack.Tunnel, pack.SignInPage, pack.ProxyManager, pack.DatabaseAdmin, pack.LibraryCleaner, pack.Helper}, otherKinds...)

// belongs reports whether an app is part of a stage for a source. A VPN or a
// database is part of every stage that has an app which uses it.
func belongs(r engine.Report, a engine.App, jobs []pack.Job, k kind) bool {
	if a.Job == pack.VPN || a.Job == pack.Database {
		users := usersOf(r, a)
		if k.beside == a.Job {
			return len(users) == 0 && (slices.Contains(jobs, a.Job) || a.Job == pack.VPN && slices.Contains(jobs, pack.DownloadClient))
		}
		return slices.ContainsFunc(users, func(user engine.App) bool { return belongs(r, user, jobs, k) })
	}
	if k.beside != "" || slices.Contains(alone, a.Job) {
		return a.Job == k.beside && slices.Contains(jobs, a.Job)
	}
	if k.own && a.Job != pack.MediaServer {
		return false // The app gets its films without the others.
	}
	return slices.Contains(jobs, a.Job) && (a.Source == "" || a.Source == k.source)
}

func build(r engine.Report, k kind) Source {
	s := Source{Name: k.name, Status: pack.OK, Summary: "Working", kind: k}
	notes, spoiled := 0, true
	for _, st := range stages {
		if st.stage == mount && !k.mounted {
			continue
		}
		step := Step{Name: st.name, stage: st.stage}
		var results []engine.Result
		for _, a := range r.Apps {
			if !belongs(r, a, st.jobs, k) {
				continue
			}
			step.Apps, step.containers = append(step.Apps, a.Name), append(step.containers, a.Container)
			for _, res := range r.Results {
				if res.Container != a.Container || elsewhere(r, res, k) || aboutOther(r, res, k) {
					continue
				}
				results = append(results, res)
				spoiled = spoiled && (res.Status != engine.Blocked || otherSpoils(r, res, k))
			}
		}
		if len(step.Apps) == 0 {
			continue
		}
		step.results = results
		step.explain(r, k, results)
		s.Steps = append(s.Steps, step)
		if rank(step.Status) > rank(s.Status) {
			s.Status = step.Status
			s.Summary = summary(step)
		}
		notes += step.warnings
	}
	if s.Status == engine.Blocked && spoiled {
		// What Croft could check works, and the problem is somewhere else.
		s.Summary = "Working, but not fully checked"
	} else if s.Status == pack.OK && notes == 1 {
		s.Summary = "Working, with 1 warning"
	} else if s.Status == pack.OK && notes > 1 {
		s.Summary = fmt.Sprintf("Working, with %d warnings", notes)
	}
	return s
}

// elsewhere reports whether a result is about films in another place than the
// source has them.
func elsewhere(r engine.Report, res engine.Result, k kind) bool {
	if res.Place == "" || k.beside != "" {
		return false
	}
	return (res.Place != engine.Disk) != k.mounted || inOwnMount(r, res) != k.own
}

// aboutOther reports whether a result is about an app that belongs to another
// source, or that has nothing to do with films. What is beside the films has no
// source, so everything that its app says counts.
func aboutOther(r engine.Report, res engine.Result, k kind) bool {
	return k.beside == "" && slices.ContainsFunc(r.Apps, func(a engine.App) bool {
		return a.Container == res.Peer && (a.Source != "" && a.Source != k.source || slices.Contains(otherKinds, a.Job))
	})
}

// otherSpoils reports whether an app can't answer a question about everything it
// uses, only because something that another source uses is broken. What the app
// uses for this source has its own answer, and that one found no problem. It
// can't prove that a login works, so this is less than a full check.
func otherSpoils(r engine.Report, res engine.Result, k kind) bool {
	if res.Status != engine.Blocked || res.Peer != "" {
		return false
	}
	other, works := false, false
	for _, link := range r.Results {
		if link.Container != res.Container || link.Peer == "" {
			continue
		}
		mine := slices.ContainsFunc(r.Apps, func(a engine.App) bool { return a.Container == link.Peer && a.Source != "" && a.Source == k.source })
		switch {
		case link.BlockedBy != res.BlockedBy && link.ID != res.BlockedBy:
			works = works || mine && link.Status == pack.OK
		case !aboutOther(r, link, k):
			return false // The same problem is in the way here.
		default:
			other = true
		}
	}
	return other && works
}

// diskFull is for every step that a full disk stops, not only the one that reports it.
const diskFull = "Disk full"

func summary(s Step) string {
	switch {
	case s.Word == diskFull:
		return diskFull
	case s.Status == pack.Broken && s.stage == mount:
		return "Broken at the mount"
	case s.Status == pack.Broken && s.stage == aside:
		return "Broken" // There is only one step.
	case s.Status == pack.Broken:
		return "Broken at " + s.Name
	case s.stage == play && len(s.players) == 0:
		return "Playback not checked"
	default:
		return "Not fully checked"
	}
}

// rank puts the worst status last. A blocked step matters less than the unknown
// one, because the broken step that blocks it is always shown.
func rank(s pack.Status) int {
	return slices.Index([]pack.Status{pack.OK, engine.Blocked, pack.Unknown, pack.Broken}, s)
}

// explain works out a step's status from its results, and says why.
func (s *Step) explain(r engine.Report, k kind, results []engine.Result) {
	apps := s.Apps[0]
	if last := len(s.Apps) - 1; last > 0 {
		apps = strings.Join(s.Apps[:last], ", ") + " and " + s.Apps[last]
	}
	by := map[pack.Status][]engine.Result{}
	if s.stage == play {
		s.players = players(r, results)
	}
	for _, res := range results {
		by[res.Status] = append(by[res.Status], res)
		if res.Status == engine.Blocked {
			s.waits = append(s.waits, res.BlockedBy)
		}
	}
	switch {
	case len(by[pack.Broken]) > 0:
		s.Status, s.Word, s.causes = pack.Broken, "Broken", by[pack.Broken]
		for _, res := range by[pack.Broken] {
			s.Details = append(s.Details, s.problem(r, res))
			if res.Stopped != nil {
				s.Word = "Stopped"
			}
			if res.FullDisk != "" {
				s.Word = diskFull
			}
		}
	case len(by[engine.Blocked]) > 0:
		s.Status, s.Word = engine.Blocked, "Waiting"
		s.Details = []Detail{s.waiting(r, k, by[engine.Blocked][0])}
		if causeOf(r, by[engine.Blocked][0]).FullDisk != "" {
			s.Word = diskFull
		}
	case len(by[pack.Unknown]) > 0:
		s.Status, s.Word = pack.Unknown, "Not checked"
		for _, res := range by[pack.Unknown] {
			s.Details = append(s.Details, unsure(r, k, res))
		}
	case s.stage == play && len(s.players) < len(appsWith(r, pack.MediaServer)):
		// Something may answer, but nothing has shown that a film plays.
		s.Status, s.Word = pack.Unknown, "Not checked"
		text := "Croft can't tell which films come from this source."
		for _, name := range appsWith(r, pack.MediaServer) {
			if !slices.ContainsFunc(r.Results, func(res engine.Result) bool { return res.App == name && res.Place != "" }) {
				text = "Croft has no way to test whether " + name + " plays a film."
			}
		}
		for _, res := range by[pack.Skipped] {
			if !slices.Contains(s.players, res.App) {
				text = res.Say
			}
		}
		s.Details = []Detail{{Title: "Playback wasn't checked", Text: text}}
	default:
		s.Status = pack.OK
		works := " works"
		if len(s.Apps) > 1 {
			works = " work"
		}
		var says, notes []string
		for _, res := range results {
			if res.Status == pack.OK && !slices.Contains(says, res.Say) {
				says = append(says, res.Say)
			}
			for _, note := range res.Notes {
				notes = append(notes, res.App+" says: "+note)
			}
		}
		s.Details = []Detail{{Title: apps + works, Text: strings.Join(says, " "), Notes: notes}}
		s.warnings = len(notes)
	}
	for _, res := range results {
		if res.Remark != "" {
			s.Details = append(s.Details, Detail{Title: strings.TrimSuffix(res.Say, "."), Notes: []string{res.Remark}})
		}
	}
	s.Details = distinct(s.Details)
}

// players names the media servers that just read a film, and that have nothing
// wrong or unclear in these results.
func players(r engine.Report, results []engine.Result) []string {
	var names []string
	for _, a := range r.Apps {
		played, clear := false, true
		for _, res := range results {
			if res.Container == a.Container {
				played = played || res.Played && res.Status == pack.OK
				clear = clear && (res.Status == pack.OK || res.Status == pack.Skipped)
			}
		}
		if a.Job == pack.MediaServer && played && clear {
			names = append(names, a.Name)
		}
	}
	return names
}

// distinct drops details that say the same as an earlier one. Without a key,
// for example, every check of an app gives the same advice.
func distinct(details []Detail) []Detail {
	var kept []Detail
	for _, d := range details {
		if !slices.ContainsFunc(kept, func(k Detail) bool { return k.Title == d.Title && k.Text == d.Text }) {
			kept = append(kept, d)
		}
	}
	return kept
}

func (s *Step) problem(r engine.Report, res engine.Result) Detail {
	d := Detail{Title: strings.TrimSuffix(res.Say, "."), Stopped: res.Stopped, Evidence: res.Evidence, Fix: res.Fix}
	if res.Fix != nil && len(res.Fix.Steps) > 0 {
		d.Problem = res.ID
	}
	if res.Stopped != nil {
		d.Title = res.App + " stopped"
	}
	if s.stage == mount {
		if players := appsWith(r, pack.MediaServer); len(players) > 0 {
			reads := "reads"
			if len(players) > 1 {
				reads = "read"
			}
			d.Text = fmt.Sprintf("%s %s streamed films through %s, so there is nothing to play.", strings.Join(players, " and "), reads, res.App)
		}
	}
	for _, a := range r.Apps {
		if users := usersOf(r, a); a.Container == res.Container && a.Job == pack.VPN && res.Down && len(users) > 0 {
			var names []string
			for _, user := range users {
				names = append(names, user.Name)
			}
			use := "uses"
			if len(names) > 1 {
				use = "use"
			}
			d.Text = strings.Join(names, " and ") + " " + use + " this VPN, so expect no downloads until it works again. Croft hasn't checked whether anything gets out without it."
		}
	}
	return d
}

// causeOf returns the problem that a blocked result waits for, or the app that isn't ready yet.
func causeOf(r engine.Report, res engine.Result) engine.Result {
	return r.Results[slices.IndexFunc(r.Results, func(c engine.Result) bool { return c.ID == res.BlockedBy })]
}

func (s *Step) waiting(r engine.Report, k kind, res engine.Result) Detail {
	cause := causeOf(r, res)
	if cause.FullDisk != "" {
		return Detail{Title: res.App + " needs a disk that is full", Text: cause.Say}
	}
	if cause.Loading {
		return Detail{Title: res.App + " wasn't fully checked", Text: cause.Say + " " + res.Say}
	}
	if s.stage == play && cause.Container != res.Container {
		return Detail{
			Title: "Playback wasn't checked",
			Text:  fmt.Sprintf("Croft can't test %s until the problem with %s is fixed.", k.films, cause.App),
		}
	}
	return Detail{Title: res.App + " wasn't fully checked", Text: "Another problem has to be fixed first. " + cause.Say}
}

func unsure(r engine.Report, k kind, res engine.Result) Detail {
	if res.NeedsYes {
		return Detail{
			Title: fmt.Sprintf("Can %s play a %s film?", res.App, k.adjective),
			Text:  costs(r) + " Croft only does this when you ask.",
			Test:  true,
		}
	}
	return Detail{Title: res.App + " wasn't fully checked", Text: res.Say, Evidence: res.Evidence, Fix: res.Fix}
}

// costs says what a test of playback reads. One yes covers every place that
// needs it, so it says how many films that is.
func costs(r engine.Report) string {
	reads := 0
	for _, res := range r.Results {
		if res.NeedsYes {
			reads++
		}
	}
	films := "one film"
	if reads > 1 {
		films = fmt.Sprintf("each of %d films", reads)
	}
	return "Croft reads about 1 MB of " + films + " from your provider, which can use data you pay for. Your mount may fetch more."
}

func appsWith(r engine.Report, job pack.Job) []string {
	var names []string
	for _, a := range r.Apps {
		if a.Job == job {
			names = append(names, a.Name)
		}
	}
	return names
}
