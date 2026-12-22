package api

import (
	"context"
	"net/http"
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
	// Films lists the films that the film manager knows, with the newest first.
	Films(ctx context.Context) (Films, error)
	// Film follows one film from a request to the media server. It never reads it.
	Film(ctx context.Context, title string) (Journey, error)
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

// Films is what the film manager knows. Why says why there is no list, and is
// empty if there is one.
type Films struct {
	Why   string `json:"why"`
	Films []Film `json:"films"`
}

// A Film is one line of that list.
type Film struct {
	// Title is what to follow the film by.
	Title string `json:"title"`
	Year  int    `json:"year"`
	// Health is OK if the file is there, and Unknown if it isn't yet.
	Health Health `json:"health"`
	Line   string `json:"line"`
	// Added is a time, or empty if the film manager doesn't say.
	Added string `json:"added"`
}

// A Journey is how far one film got.
type Journey struct {
	// Film is empty if Croft doesn't know which film is meant.
	Film   string `json:"film"`
	Health Health `json:"health"`
	Say    string `json:"say"`
	// Problem is the ID of the problem that explains it. It can be empty.
	Problem string `json:"problem"`
	// Choices are the films that the title could mean, if there are several.
	Choices []string `json:"choices"`
	Stops   []Stop   `json:"stops"`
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

// shelf adds the calls that fill the pages.
func shelf(mux *http.ServeMux, pages Pages) {
	mux.HandleFunc("GET /api/activity", show(pages.Activity))
	mux.HandleFunc("GET /api/catalog", show(pages.Catalog))
	mux.HandleFunc("GET /api/storage", show(pages.Storage))
	mux.HandleFunc("GET /api/settings", show(pages.Settings))
	mux.HandleFunc("GET /api/films", show(pages.Films))
	mux.HandleFunc("POST /api/film", func(w http.ResponseWriter, r *http.Request) {
		var wanted struct{ Title string }
		if read(w, r, &wanted) {
			found, err := pages.Film(r.Context(), wanted.Title)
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
