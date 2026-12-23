// Package api serves Croft's web page and the calls that the page makes.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"sync"

	"github.com/jackellisw/croft/internal/overview"
)

// A Look checks the stack and says what it found. It reads from a mount only if
// readMedia is true.
type Look[T any] func(ctx context.Context, readMedia bool) (T, error)

// Handler serves page and answers its calls. Without a desk, it can only look.
// Without pages, it answers only the calls about checks and changes. Without a
// door, it is for this machine only.
//
// Any website open in the user's browser can also reach this machine, so Handler
// refuses requests that come from one.
func Handler(check Look[overview.Overview], picture Look[overview.Picture], desk Desk, pages Pages, door Door, page fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle(pagePattern, http.FileServerFS(page))
	var one, media sync.Mutex // Two checks at once would only slow each other down.
	mux.HandleFunc("POST /api/check", looking(&one, &media, check))
	mux.HandleFunc("POST /api/picture", looking(&one, &media, picture))
	if desk != nil {
		work(mux, desk)
	}
	if pages != nil {
		shelf(mux, pages)
		speed(mux, pages, &media)
		warm(mux, pages)
		move(mux, pages)
		try(mux, pages, &media)
		handoff(mux, pages, desk, &one)
		owners(mux, pages)
		open(mux, pages)
	}
	if door != nil {
		access(mux, door)
	}
	return guard(door, mux, http.NewCrossOriginProtection().Handler(mux))
}

// looking answers a call with what look finds, one call at a time. A call that
// reads a film also waits for whatever else does.
func looking[T any](one, media *sync.Mutex, look Look[T]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var ask struct {
			ReadMedia bool `json:"read_media"`
		}
		if !read(w, r, &ask) {
			return
		}
		if ask.ReadMedia {
			media.Lock()
			defer media.Unlock()
		}
		one.Lock()
		defer one.Unlock()
		if r.Context().Err() != nil {
			return // The page has gone, so don't check for nobody.
		}
		found, err := look(r.Context(), ask.ReadMedia)
		if errors.Is(err, context.Canceled) {
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "Croft is stopping."})
			return
		}
		answer(w, found, err)
	}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
