package api

import (
	"context"
	"net/http"
	"sync"
)

// A Teller writes down a problem for the AI agent of the person. It only looks.
// See docs/decisions/0050-hand-a-problem-to-an-agent.md.
type Teller interface {
	// TellProblem is about a problem of a Picture. It checks the stack first.
	TellProblem(ctx context.Context, id string) (Handoff, error)
	// TellJob is about a job that failed.
	TellJob(ctx context.Context, job Job) (Handoff, error)
}

// A Handoff is what the person copies.
type Handoff struct {
	// Text is Markdown, without secrets.
	Text string `json:"text"`
	// Note is for the person to read before they share the text. It can be empty.
	Note string `json:"note"`
}

// handoff adds the call for the text. A page asks for it when somebody opens the
// dialog, and never by itself, because it takes a whole check. desk can be nil.
func handoff(mux *http.ServeMux, teller Teller, desk Desk, one *sync.Mutex) {
	mux.HandleFunc("POST /api/handoff", func(w http.ResponseWriter, r *http.Request) {
		// Problem is the ID of a problem, or Job the plan of the job.
		var ask struct{ Problem, Job string }
		if !read(w, r, &ask) {
			return
		}
		var job *Job
		if ask.Job != "" && desk != nil {
			job = desk.Job()
		}
		switch {
		case (ask.Problem == "") == (ask.Job == ""):
			answer(w, nil, Refusal("Choose one problem or one job."))
			return
		case ask.Job != "" && (job == nil || job.Plan != ask.Job):
			answer(w, nil, Refusal("Croft doesn't have this job any more. Activity shows how it went."))
			return
		}
		one.Lock()
		defer one.Unlock()
		if r.Context().Err() != nil {
			return // The person closed the dialog.
		}
		if job != nil {
			text, err := teller.TellJob(r.Context(), *job)
			answer(w, text, err)
			return
		}
		text, err := teller.TellProblem(r.Context(), ask.Problem)
		answer(w, text, err)
	})
}
