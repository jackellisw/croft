package api

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackellisw/croft/internal/pack"
)

// Pages answers what the pages show besides a check. It only looks. What a
// person can change goes through a Desk. The shapes are in web/src/model.ts.
type Pages interface {
	// Activity lists what Croft changed, with the newest first.
	Activity(ctx context.Context) ([]Event, error)
	// Catalog lists every app that Croft knows, installed or not.
	Catalog(ctx context.Context) ([]CatalogApp, error)
	// Storage says where the stack keeps its films, and how much room there is.
	Storage(ctx context.Context) (Storage, error)
	// Settings says whether there is a password, and which apps have a key. It never holds either.
	Settings(ctx context.Context) (Settings, error)
	// Requests lists what somebody asked for, with what is still to come first.
	Requests(ctx context.Context) (Requests, error)
	// Request follows one film, series, album or book to the media server. It
	// never reads it. The kind can be empty.
	Request(ctx context.Context, kind pack.Kind, title string) (Journey, error)
	// Performance says what Croft knows about speed. It measures nothing.
	Performance(ctx context.Context) (Performance, error)
	// TestSpeed reads parts of a film, which can cost the user money. It stops
	// when ctx ends.
	TestSpeed(ctx context.Context) (Performance, error)
	Warmer
	Mover
	Trier
	Teller
	Owners
	Opener
}

// Health is how something is doing. Unknown means that Croft didn't check, and
// it must never look like OK.
type Health string

// The kinds of health.
const (
	OK      Health = "ok"
	Warning Health = "warning"
	Broken  Health = "broken"
	Unknown Health = "unknown"
)

// An Event is one change that Croft made.
type Event struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	// App is the container that it is about, and Pack the app in it. Both can be empty.
	App     string    `json:"app"`
	Pack    string    `json:"pack"`
	Started time.Time `json:"started"`
	// Result is one of the results in internal/history.
	Result string `json:"result"`
	Say    string `json:"say"`
	// CanUndo is true only for the change that croft undo would take back.
	CanUndo bool        `json:"can_undo"`
	Steps   []EventStep `json:"steps"`
}

// An EventStep is one step of a change, and whether Croft got that far.
type EventStep struct {
	Say     string `json:"say"`
	Command string `json:"command"`
	Done    bool   `json:"done"`
}

// A CatalogApp is one app that Croft knows.
type CatalogApp struct {
	Pack      string     `json:"pack"`
	Name      string     `json:"name"`
	What      string     `json:"what"`
	Group     pack.Group `json:"group"`
	Installed bool       `json:"installed"`
	Support   Support    `json:"support"`
	// Usual is true if Croft suggests the app for its job in a new stack.
	Usual bool `json:"usual"`
}

// Support is what Croft can do for an app.
type Support string

// The kinds of support.
const (
	SetsUp     Support = "sets up"
	ChecksOnly Support = "checks only"
)

// Storage is the disks behind the shared folders, and those folders.
type Storage struct {
	Disks   []Disk   `json:"disks"`
	Folders []Folder `json:"folders"`
}

// A Disk is a filesystem that Croft could measure, in bytes.
type Disk struct {
	Path string `json:"path"`
	Used uint64 `json:"used"`
	Free uint64 `json:"free"`
}

// A Folder is one that several apps share.
type Folder struct {
	Path string `json:"path"`
	Name string `json:"name"`
	// Disk is the path of its disk. It is empty for streamed films.
	Disk   string `json:"disk"`
	Health Health `json:"health"`
	Line   string `json:"line"`
	// Apps are the containers that use it.
	Apps []string `json:"apps"`
}

// Settings is what a person can change about Croft itself.
type Settings struct {
	// Password is true if somebody has set one.
	Password bool     `json:"password"`
	Keys     []AppKey `json:"keys"`
}

// An AppKey says how Croft gets on with an app's key.
type AppKey struct {
	// App is the container.
	App  string `json:"app"`
	Pack string `json:"pack"`
	Name string `json:"name"`
	// State is one of the states in internal/engine.
	State string `json:"state"`
	// Where says where to get one.
	Where string `json:"where"`
}

// Requests is what the apps know that somebody wants.
type Requests struct {
	// Why says which apps couldn't tell, and why. It is empty if they all could.
	Why string `json:"why"`
	// Kinds are the ones that an app here finds, in the order of the page.
	Kinds   []pack.Kind `json:"kinds"`
	Items   []Request   `json:"items"`
	Unnamed []Unnamed   `json:"unnamed"`
}

// A Request is one film, series, album or book, also if it is here already.
type Request struct {
	Kind  pack.Kind `json:"kind"`
	Title string    `json:"title"`
	Year  int       `json:"year"`
	// Health is OK only if Croft saw it in an app that shows it.
	Health Health `json:"health"`
	// Line is a few words, such as "2 episodes missing".
	Line string `json:"line"`
	// Waiting means that some of it is still to come. What Croft can't be sure of can be here all the same.
	Waiting bool `json:"waiting"`
	// Added is a time, or empty if no app says it.
	Added string `json:"added"`
	Stops []Mark `json:"stops"`
}

// A Mark is one stop on the way, without words about it.
type Mark struct {
	Name   string `json:"name"`
	Health Health `json:"health"`
}

// Unnamed counts requests that Croft can't name, because that would take a call
// for each to a server on the internet.
type Unnamed struct {
	Kind   pack.Kind `json:"kind"`
	Count  int       `json:"count"`
	Health Health    `json:"health"`
	Line   string    `json:"line"`
	// App is the container that has them.
	App string `json:"app"`
}

// A Journey is how far one item got.
type Journey struct {
	// Kind and Title are empty if Croft doesn't know which item is meant.
	Kind   pack.Kind `json:"kind"`
	Title  string    `json:"title"`
	Health Health    `json:"health"`
	Say    string    `json:"say"`
	// App is the container that says why it got no further, or that shows it. It can be empty.
	App string `json:"app"`
	// Problem is the ID of the problem that explains it. It can be empty.
	Problem string `json:"problem"`
	// Search names the item for a plan of the kind search, if a new search can
	// help it. It is the container and the app's own number, or empty.
	Search string `json:"search"`
	// Choices are what the title could mean, if there are several.
	Choices []Candidate `json:"choices"`
	Stops   []Stop      `json:"stops"`
	// Missing names the newest missing parts, such as episodes, and MissingTotal counts all of them.
	Missing      []Part `json:"missing"`
	MissingTotal int    `json:"missing_total"`
}

// A Candidate is one item that a title could mean.
type Candidate struct {
	Kind  pack.Kind `json:"kind"`
	Title string    `json:"title"`
}

// A Part is one missing part of an item, such as an episode.
type Part struct {
	Name   string `json:"name"`
	Health Health `json:"health"`
	Line   string `json:"line"`
}

// A Stop is one step of a journey.
type Stop struct {
	Name string `json:"name"`
	// App is the container, and Pack the app in it.
	App    string `json:"app"`
	Pack   string `json:"pack"`
	Health Health `json:"health"`
	Say    string `json:"say"`
}

// Performance is how fast films play here. The page shows these words as they
// are, and never adds a judgement of its own.
type Performance struct {
	// TestedAt is nil if nobody has run the test, or if the last one failed.
	TestedAt *time.Time `json:"tested_at"`
	Film     string     `json:"film"`
	// Running is true while a test runs.
	Running bool `json:"running"`
	// Problem says why the last test gave no numbers. It can be empty.
	Problem string `json:"problem"`
	// CantTest says why there is nothing to test with. It can be empty.
	CantTest string `json:"cant_test"`
	// Costs says what a test can use.
	Costs    string    `json:"costs"`
	Measures []Measure `json:"measures"`
	// Saw explains what was measured.
	Saw     []string `json:"saw"`
	Plays   []Play   `json:"plays"`
	Tips    []Tip    `json:"tips"`
	Machine []Fact   `json:"machine"`
	// Speed is nil if no app has a setting for it.
	Speed *Speed `json:"speed"`
}

// CustomPace means that somebody chose values of their own.
const CustomPace = "custom"

// Speed is how much of the server the apps may use.
type Speed struct {
	// Now is one of the paces in internal/pack, or CustomPace. It is empty if
	// Croft can't tell.
	Now string `json:"now"`
	// Fits is the pace that suits this server. It is empty if Croft can't tell.
	Fits string `json:"fits"`
	// Changes means that Croft can change something.
	Changes bool       `json:"changes"`
	Rows    []SpeedRow `json:"rows"`
}

// A SpeedRow is one setting of one app.
type SpeedRow struct {
	Pack      string `json:"pack"`
	App       string `json:"app"`
	Container string `json:"container"`
	Name      string `json:"name"`
	// Now is the value in words. It is empty if Croft can't see it.
	Now string `json:"now"`
	// Wants is the value at each pace, and Fits names the ones that it has now.
	Wants map[string]string `json:"wants"`
	Fits  []string          `json:"fits"`
	// Why says why Croft can't change it. It is empty if Croft can.
	Why string `json:"why"`
}

// A Measure is one thing that a person waits for.
type Measure struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Line string `json:"line"`
	// Value is empty if there is no number.
	Value string `json:"value"`
	// Compare is nil until somebody has measured the machine to compare with.
	Compare *Compare `json:"compare"`
	// Parts add up to the value.
	Parts []Share `json:"parts"`
	So    string  `json:"so"`
}

// A Compare puts a measure next to the same one on another machine.
type Compare struct {
	Machine string `json:"machine"`
	Value   string `json:"value"`
	// Score is between 0 and 1, where 1 is at least as fast as that machine.
	Score float64 `json:"score"`
	Fast  bool    `json:"fast"`
}

// A Share is a part of a time. The shares of all parts add up to 1.
type Share struct {
	Name  string  `json:"name"`
	Share float64 `json:"share"`
	Value string  `json:"value"`
}

// A Play is what a device played the last time that Croft saw it.
type Play struct {
	Device string `json:"device"`
	App    string `json:"app"`
	Title  string `json:"title"`
	// Way is one of the ways in internal/engine.
	Way string    `json:"way"`
	Why string    `json:"why"`
	At  time.Time `json:"at"`
}

// A Tip is something that would make films play better, and that Croft can prove.
type Tip struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Line  string `json:"line"`
	// Helps names the measure that it helps. It can be empty.
	Helps string `json:"helps"`
	// Provider is the address of a usenet provider, if the tip asks how many
	// connections the plan with it allows. Name is what the person calls it, and
	// Pack an app that uses it.
	Provider string `json:"provider,omitempty"`
	Name     string `json:"name,omitempty"`
	Pack     string `json:"pack,omitempty"`
}

// A Fact is something about this server.
type Fact struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// speed adds the calls about speed. media is locked while something reads a
// film, because a second reader would spoil the numbers.
func speed(mux *http.ServeMux, pages Pages, media *sync.Mutex) {
	var running atomic.Bool
	mux.HandleFunc("GET /api/performance", func(w http.ResponseWriter, r *http.Request) {
		found, err := pages.Performance(r.Context())
		found.Running = running.Load()
		answer(w, found, err)
	})
	mux.HandleFunc("POST /api/speed", func(w http.ResponseWriter, r *http.Request) {
		var ask struct {
			ReadMedia bool `json:"read_media"`
		}
		if !read(w, r, &ask) {
			return
		}
		if !ask.ReadMedia {
			answer(w, nil, Refusal("A speed test reads part of a film. Allow that first."))
			return
		}
		if !media.TryLock() {
			answer(w, nil, Refusal("Croft is reading a film already. Wait until it's done."))
			return
		}
		defer media.Unlock()
		running.Store(true)
		defer running.Store(false)
		found, err := pages.TestSpeed(r.Context())
		if errors.Is(err, context.Canceled) {
			err = Refusal("The test was stopped.")
		}
		answer(w, found, err)
	})
}

// shelf adds the calls that fill the pages.
func shelf(mux *http.ServeMux, pages Pages) {
	mux.HandleFunc("GET /api/activity", show(pages.Activity))
	mux.HandleFunc("GET /api/catalog", show(pages.Catalog))
	mux.HandleFunc("GET /api/storage", show(pages.Storage))
	mux.HandleFunc("GET /api/settings", show(pages.Settings))
	mux.HandleFunc("GET /api/requests", show(pages.Requests))
	mux.HandleFunc("POST /api/request", func(w http.ResponseWriter, r *http.Request) {
		var wanted struct {
			Kind  pack.Kind
			Title string
		}
		if read(w, r, &wanted) {
			found, err := pages.Request(r.Context(), wanted.Kind, wanted.Title)
			answer(w, found, err)
		}
	})
}

// show answers a call that has nothing to ask.
func show[T any](find func(context.Context) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		found, err := find(r.Context())
		answer(w, found, err)
	}
}
