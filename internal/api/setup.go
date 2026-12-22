package api

import "net/http"

// A Wanted is the stack that a person puts together on the page.
type Wanted struct {
	Folder string   `json:"folder"`
	Apps   []string `json:"apps"`
	// Typed holds the files that the person hands over, by app. They can hold
	// keys. So they must not get into a log, a plan or an answer.
	Typed map[string]string `json:"typed"`
}

// Choices is what a person can choose from.
type Choices struct {
	// Why says why Croft can't build a stack here. It is empty if it can.
	Why string `json:"why"`
	// Folder is where the stack goes if the person doesn't mind, and Room how much fits there.
	Folder string   `json:"folder"`
	Room   string   `json:"room"`
	Apps   []Choice `json:"apps"`
}

// A Choice is one app.
type Choice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Job  string `json:"job"`
	// Source is how films arrive through it, for a download client.
	Source string `json:"source"`
	Short  string `json:"short"`
	Say    string `json:"say"`
	// Usual is true for the app that Croft suggests for the job.
	Usual bool   `json:"usual"`
	Takes *Takes `json:"takes"`
}

// Takes is a file that the app needs from the person.
type Takes struct {
	Name string `json:"name"`
	Say  string `json:"say"`
	File string `json:"file"`
}

// A Review says in short what a new stack is made of. The steps of the plan have it all.
type Review struct {
	Apps    []string `json:"apps"`
	Folders []Place  `json:"folders"`
	Compose string   `json:"compose"`
	Links   []string `json:"links"`
	Access  []string `json:"access"`
	Open    []string `json:"open"`
}

// A Place is a folder, and what it is for.
type Place struct {
	Path string `json:"path"`
	Say  string `json:"say"`
}

func choices(mux *http.ServeMux, desk Desk) {
	mux.HandleFunc("GET /api/setup", func(w http.ResponseWriter, r *http.Request) {
		found, err := desk.Choices(r.Context())
		answer(w, found, err)
	})
}
