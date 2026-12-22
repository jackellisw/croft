package api

import "net/http"

// A Scope says which of the stacks on this machine Croft looks after. It looks
// into no other. See docs/decisions/0025-croft-looks-after-one-stack.md.
type Scope struct {
	// Chosen is a name from Stacks, or the name of the stack that Croft builds.
	// It is empty if nobody has chosen yet.
	Chosen string `json:"chosen"`
	// Built is true if there is a stack that Croft built. Croft then looks after that one.
	Built  bool    `json:"built"`
	Stacks []Stack `json:"stacks"`
}

// A Stack is one that the person could choose.
type Stack struct {
	Name string `json:"name"`
	// Apps counts the containers that Croft knows.
	Apps int `json:"apps"`
	// Folder is where its Compose file is. It is empty if there isn't one such folder.
	Folder string `json:"folder"`
}

func scope(mux *http.ServeMux, desk Desk) {
	mux.HandleFunc("GET /api/scope", func(w http.ResponseWriter, r *http.Request) {
		found, err := desk.Scope(r.Context())
		answer(w, found, err)
	})
	mux.HandleFunc("POST /api/scope", func(w http.ResponseWriter, r *http.Request) {
		var choice struct{ Name string }
		if !read(w, r, &choice) {
			return
		}
		if err := desk.Choose(r.Context(), choice.Name); err != nil {
			answer(w, nil, err)
			return
		}
		found, err := desk.Scope(r.Context())
		answer(w, found, err)
	})
}
