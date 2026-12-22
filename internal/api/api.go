// Package api serves Croft's web page and the one call the page makes.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"slices"
	"sync"

	"github.com/jackellisw/croft/internal/overview"
)

// A Check looks at the stack. It reads from a mount only if readMedia is true.
type Check func(ctx context.Context, readMedia bool) (overview.Overview, error)

// Handler serves page and answers POST /api/check.
//
// It is for this machine only. Any website open in the user's browser can also
// reach this machine, so Handler refuses requests that come from one.
func Handler(check Check, page fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(page))
	var one sync.Mutex // Two checks at once would only slow each other down.
	mux.HandleFunc("POST /api/check", func(w http.ResponseWriter, r *http.Request) {
		var ask struct {
			ReadMedia bool `json:"read_media"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&ask); err != nil {
			reply(w, http.StatusBadRequest, map[string]string{"error": "Croft didn't understand the request."})
			return
		}
		one.Lock()
		defer one.Unlock()
		if r.Context().Err() != nil {
			return // The page has gone, so don't check for nobody.
		}
		found, err := check(r.Context(), ask.ReadMedia)
		if errors.Is(err, context.Canceled) {
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "Croft is stopping."})
			return
		}
		if err != nil {
			log.Print("check failed: ", err)
			reply(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		reply(w, http.StatusOK, found)
	})
	return onlyThisMachine(http.NewCrossOriginProtection().Handler(mux))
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
