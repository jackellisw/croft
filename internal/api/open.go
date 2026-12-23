package api

import (
	"context"
	"net/http"
)

// An Opener says which apps other devices at home can open.
// See docs/decisions/0047-one-login.md.
type Opener interface {
	Open(ctx context.Context) (Opening, error)
}

// Opening is what Croft can do about the apps that open only on the server.
type Opening struct {
	// Why says why Croft can't open any app. It is empty if it can.
	Why string `json:"why"`
	// Apps are the ones that Croft can open together, once they have a login.
	Apps []OpenApp `json:"apps"`
	// Stay are the ones that stay on the server, each with its reason.
	Stay []OpenApp `json:"stay"`
}

// An OpenApp is an app that opens only on the server.
type OpenApp struct {
	Container string `json:"container"`
	Pack      string `json:"pack"`
	Name      string `json:"name"`
	Why       string `json:"why,omitempty"`
}

func open(mux *http.ServeMux, o Opener) { mux.HandleFunc("GET /api/open", show(o.Open)) }
