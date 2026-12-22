// Package api serves Croft's web page and the calls that the page makes.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/jackellisw/croft/internal/overview"
)

// A Look checks the stack and says what it found. It reads from a mount only if
// readMedia is true.
type Look[T any] func(ctx context.Context, readMedia bool) (T, error)

// Handler serves page and answers its calls. Without a desk, it can only look.
// Without pages, it answers only the calls about checks and changes.
//
// It is for this machine only. Any website open in the user's browser can also
// reach this machine, so Handler refuses requests that come from one.
func Handler(check Look[overview.Overview], picture Look[overview.Picture], desk Desk, pages Pages, page fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(page))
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
	}
	return onlyThisMachine(http.NewCrossOriginProtection().Handler(mux))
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

// onlyThisMachine refuses a request addressed to any other name. A website can
// point its own name at 127.0.0.1, and the browser would then let it read the answers.
func onlyThisMachine(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !slices.Contains([]string{"localhost", "127.0.0.1", "::1", "[::1]"}, host) {
			http.Error(w, "Croft only answers on this machine. Open it at http://localhost.", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}
