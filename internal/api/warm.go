package api

import (
	"context"
	"net/http"
)

// A Warmer reads the start of what somebody is likely to play next, as long as
// a person has switched it on. It changes nothing in the stack.
type Warmer interface {
	// Warm says how that is doing. It reads no film.
	Warm(ctx context.Context) (Warm, error)
	// SetWarm switches it on or off. On is a yes to reading films, which can cost
	// the user money.
	SetWarm(ctx context.Context, wish WarmWish) (Warm, error)
}

// A WarmWish is what a person can choose. Limit is in GB a day, and 0 is none.
type WarmWish struct {
	On    bool `json:"on"`
	Limit int  `json:"limit"`
}

// Warm is what the page shows about it.
type Warm struct {
	// Shown is false if no films stream here.
	Shown bool `json:"shown"`
	// Can is false if it can't help. Line then says why.
	Can  bool   `json:"can"`
	Line string `json:"line"`
	WarmWish
	// Used says how much Croft read today.
	Used  string     `json:"used"`
	Films []WarmFilm `json:"films"`
}

// A WarmFilm is one that somebody is likely to play next.
type WarmFilm struct {
	Title string `json:"title"`
	Why   string `json:"why"`
	// Ready is true only if Croft read it, and it can still be at hand.
	Ready bool `json:"ready"`
}

func warm(mux *http.ServeMux, warmer Warmer) {
	mux.HandleFunc("GET /api/warm", show(warmer.Warm))
	mux.HandleFunc("POST /api/warm", func(w http.ResponseWriter, r *http.Request) {
		var wish WarmWish
		if read(w, r, &wish) {
			found, err := warmer.SetWarm(r.Context(), wish)
			answer(w, found, err)
		}
	})
}
