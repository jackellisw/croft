package api

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// A Trier compares two media servers. It only looks. Starting, switching and
// stopping go through a Desk. See docs/decisions/0046-try-another-media-server.md.
type Trier interface {
	// Try says what somebody can try, or how the trial goes.
	Try(ctx context.Context) (Try, error)
	// TryFilm plays the start of a film with the server that somebody tries. That
	// can cost the user money. How it went is in the next answer of Try.
	TryFilm(ctx context.Context) error
}

// Try is what the pages about another media server show.
type Try struct {
	// Of is the media server that was there. It is nil without one.
	Of *Server `json:"of"`
	// Why says why somebody can't try another one here. NeedsKey means that a key
	// for Of would help.
	Why      string `json:"why,omitempty"`
	NeedsKey bool   `json:"needs_key"`
	// Choices are the ones to try. There are none during a trial.
	Choices []TryChoice `json:"choices"`
	// With is the one that somebody tries, and Main means that it is the main one now.
	With *Server `json:"with"`
	Main bool    `json:"main"`
	// Helper is the app that copies watch history, and Managers are the ones that
	// tell a media server about new films.
	Helper   string   `json:"helper"`
	Managers []string `json:"managers"`
	// Requests is the app where people ask for films. It stays with Of.
	Requests string `json:"requests"`
	// People use Of. PeopleUnknown means that Croft couldn't ask.
	People        []TryPerson `json:"people"`
	PeopleUnknown bool        `json:"people_unknown"`
	// Unfinished means that Croft hasn't done the last steps of the trial.
	Unfinished bool `json:"unfinished"`
	// Copied says whether the history of the main person is in With.
	Copied Health `json:"copied"`
}

// A Server is one of the two media servers, and what Croft checked about it.
type Server struct {
	Pack      string `json:"pack"`
	Name      string `json:"name"`
	Container string `json:"container"`
	// Port is where it answers on this machine, or 0.
	Port int `json:"port"`
	// Titles counts its films and series. It is nil if Croft couldn't ask.
	Titles *int `json:"titles"`
	// Told says whether the managers tell it about new films.
	Told Health `json:"told"`
	// Tested is when a person last had Croft play a film with it. Problem says
	// what went wrong then, if anything did.
	Tested  *time.Time `json:"tested"`
	Problem string     `json:"problem,omitempty"`
}

// A TryChoice is a media server that somebody can try.
type TryChoice struct {
	Pack string `json:"pack"`
	Name string `json:"name"`
	Line string `json:"line"`
	// Logins says how people sign in, and Paid names what costs extra, if anything.
	Logins string `json:"logins"`
	Paid   string `json:"paid,omitempty"`
}

// A TryPerson uses the first server. Croft copies the history of the owner only.
type TryPerson struct {
	Name  string `json:"name"`
	Owner bool   `json:"owner"`
	// Joined says whether the server that somebody tries has a person with that
	// name. It is unknown before a trial.
	Joined Health `json:"joined"`
}

func try(mux *http.ServeMux, t Trier, media *sync.Mutex) {
	mux.HandleFunc("GET /api/try", show(t.Try))
	mux.HandleFunc("POST /api/try/film", func(w http.ResponseWriter, r *http.Request) {
		var ask struct {
			ReadMedia bool `json:"read_media"`
		}
		if !read(w, r, &ask) {
			return
		}
		if !ask.ReadMedia {
			answer(w, nil, Refusal("This test reads part of a film. Allow that first."))
			return
		}
		if !media.TryLock() {
			answer(w, nil, Refusal("Croft is reading a film already. Wait until it's done."))
			return
		}
		defer media.Unlock()
		if err := t.TryFilm(r.Context()); err != nil {
			answer(w, nil, err)
			return
		}
		show(t.Try)(w, r)
	})
}
