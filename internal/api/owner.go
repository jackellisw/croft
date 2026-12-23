package api

import (
	"context"
	"net/http"
)

// An Owners lets a person sign in at an app's maker, so that Croft can make the app
// theirs and finish the setup. It only asks. The changes go through a Desk, as a plan
// of KindOwner. See decision 48.
type Owners interface {
	// Owner is the app that waits for somebody to sign in, or nil.
	Owner(ctx context.Context) (*Owner, error)
	// OpenOwner begins a sign-in, and AskOwner says how it goes. Croft calls the app's
	// maker only then.
	OpenOwner(ctx context.Context) (OwnerVisit, error)
	AskOwner(ctx context.Context, visit string) (OwnerVisit, error)
	// Connected says which connections between the apps are there now.
	Connected(ctx context.Context) ([]Connected, error)
}

// An Owner is an app that belongs to a person's account at its maker.
type Owner struct {
	Container string `json:"container"`
	Pack      string `json:"pack"`
	Name      string `json:"name"`
	// Button and Say are what the person reads before they sign in.
	Button string `json:"button"`
	Say    string `json:"say"`
	// Parts are the lines about what Croft does then.
	Parts []string `json:"parts"`
	// Signed means that the app is theirs already, and only the rest is left.
	Signed bool `json:"signed"`
	// Code is the other way: a code that the person copies at the maker.
	Code OwnerCode `json:"code"`
}

// An OwnerCode describes the field for a code. It never has one in it.
type OwnerCode struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Note string `json:"note"`
	Link string `json:"link"`
	// Pattern is what a code looks like. Wrong is what to say about anything else,
	// and Late what a plan says if the app didn't take the code.
	Pattern string `json:"pattern"`
	Wrong   string `json:"wrong"`
	Late    string `json:"late"`
}

// An OwnerVisit is one sign-in. The page never gets a code or a token.
type OwnerVisit struct {
	Visit string `json:"visit"`
	// Page is where the person signs in. Only OpenOwner has it.
	Page string `json:"page,omitempty"`
	// State is one of the states in internal/owner.
	State string `json:"state"`
}

// Connected is what one app is connected to. Croft has just asked the app.
type Connected struct {
	App string `json:"app"`
	// To names the containers that it knows, and Missing those that it should.
	To      []string `json:"to"`
	Missing []string `json:"missing"`
	// Added names what Croft put into the app, such as its libraries.
	Added []string `json:"added"`
	// Shortcut is something that the person may want to change in there.
	Shortcut *Shortcut `json:"shortcut"`
}

// A Shortcut is a page of an app.
type Shortcut struct {
	Say  string `json:"say"`
	Path string `json:"path"`
}

func owners(mux *http.ServeMux, o Owners) {
	mux.HandleFunc("GET /api/owner", show(o.Owner))
	mux.HandleFunc("GET /api/connected", show(o.Connected))
	mux.HandleFunc("POST /api/owner/open", func(w http.ResponseWriter, r *http.Request) {
		visit, err := o.OpenOwner(r.Context())
		answer(w, visit, err)
	})
	mux.HandleFunc("POST /api/owner/ask", func(w http.ResponseWriter, r *http.Request) {
		var ask struct{ Visit string }
		if read(w, r, &ask) {
			visit, err := o.AskOwner(r.Context(), ask.Visit)
			answer(w, visit, err)
		}
	})
}
