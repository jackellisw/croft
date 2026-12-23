package api

import (
	"context"
	"net/http"
)

// A Mover answers what the page shows about a container that holds several
// apps. It only looks. The move itself goes through a Desk.
type Mover interface {
	// Several looks for such a container by the names of its files. It calls no app.
	Several(ctx context.Context) (Several, error)
	// Move says what can move out of it. It asks the apps what they use.
	Move(ctx context.Context) (Move, error)
}

// Several is a container that holds several apps, or that did.
type Several struct {
	// Container is empty if Croft found none.
	Container string `json:"container"`
	Apps      int    `json:"apps"`
	// Moved means that its apps have moved, and that it is still there.
	Moved bool `json:"moved"`
	// Unsure means that Croft couldn't look into some folders, so there can still be one.
	Unsure bool `json:"unsure"`
}

// A Move is what can move out of such a container, or what did.
type Move struct {
	// Container is empty if Croft found none.
	Container string `json:"container"`
	// Moved means that the apps have moved. Gone means that the old container isn't
	// there any more, so nobody can go back.
	Moved bool `json:"moved"`
	Gone  bool `json:"gone"`
	// Apps move, and Stay lists the others that Croft saw.
	Apps []MoveApp `json:"apps"`
	Stay []MoveApp `json:"stay"`
	// Unseen are folders that Croft couldn't look into, so there can be more apps in them.
	Unseen []string `json:"unseen"`
	// Folder is where the new apps keep their settings, and Room how much fits there.
	Folder string `json:"folder"`
	Room   string `json:"room"`
	// Why says why nothing can move. Command helps, if there is one that does.
	Why     string `json:"why"`
	Command string `json:"command"`
}

// A MoveApp is one app in the old container.
type MoveApp struct {
	Pack string `json:"pack"`
	Name string `json:"name"`
	// What says in a few words what the app is for.
	What string `json:"what"`
	// Container is its new one, once it has moved.
	Container string `json:"container,omitempty"`
	// Why says why it stays.
	Why string `json:"why,omitempty"`
}

func move(mux *http.ServeMux, m Mover) {
	mux.HandleFunc("GET /api/several", func(w http.ResponseWriter, r *http.Request) {
		found, err := m.Several(r.Context())
		answer(w, found, err)
	})
	mux.HandleFunc("GET /api/move", func(w http.ResponseWriter, r *http.Request) {
		found, err := m.Move(r.Context())
		answer(w, found, err)
	})
}
