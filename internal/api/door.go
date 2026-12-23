package api

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

// A Door decides who may ask Croft something. See docs/decisions/0038-open-from-other-devices.md.
type Door interface {
	// Enter finds out who sent a request, and always returns the context to
	// answer it in. The error is a Stranger if Croft answers nothing at all, and
	// ErrSignIn if that sender has to sign in first.
	Enter(r *http.Request) (context.Context, error)
	// Access says whether other devices at home can open Croft.
	Access() (Access, error)
	// SetAccess turns that on or off. Turning it on needs the password, and signs
	// in whoever does it.
	SetAccess(ctx context.Context, on bool, password string) (*http.Cookie, string, error)
	// SignIn returns a cookie and a key. The page needs both. They are nil and
	// empty if nobody has to sign in.
	SignIn(ctx context.Context, password string) (*http.Cookie, string, error)
	// SignOut ends the session of this request.
	SignOut(r *http.Request) *http.Cookie
}

// Access is whether other devices at home can open Croft. While it is on, whoever
// asks has signed in.
type Access struct {
	On bool `json:"on"`
	// Address is where they find it. It is empty while Croft listens nowhere.
	Address string `json:"address"`
	// Problem says why Croft is on and still can't be reached. It can be empty.
	Problem string `json:"problem"`
}

// A Stranger is the reason why Croft doesn't answer somebody.
type Stranger string

func (s Stranger) Error() string { return string(s) }

// ErrSignIn means that the page has to ask for the password first.
var ErrSignIn = errors.New("sign in first")

// OnlyHere is what a request from elsewhere gets.
const OnlyHere Stranger = "Croft only answers on this machine. Open it at http://localhost."

// KeyHeader carries the key that the page got when it signed in.
const KeyHeader = "X-Croft-Key"

// HostName returns the name in a Host header, without the port.
func HostName(header string) string {
	host, _, err := net.SplitHostPort(header)
	if err != nil {
		host = header
	}
	return strings.Trim(host, "[]")
}

// Local reports whether a name means the machine itself.
func Local(host string) bool {
	return slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, host)
}

// patience is how long somebody who hasn't signed in may take to send a request.
const patience = 10 * time.Second

const (
	pagePattern   = "GET /"
	signInPattern = "POST /api/signin"
)

// guard lets nobody past who may not come in. Whoever still has to sign in gets
// only the page's own files, which hold nothing about this server, and the
// sign-in. Everything else is closed, also what somebody adds to calls later.
func guard(door Door, calls *http.ServeMux, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		asks := strings.HasPrefix(r.URL.Path, "/api/")
		ctx, err := enter(door, r)
		if err != nil {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(patience))
		}
		if no, ok := errors.AsType[Stranger](err); ok {
			if asks {
				reply(w, http.StatusForbidden, map[string]string{"error": string(no)})
			} else {
				http.Error(w, string(no), http.StatusForbidden)
			}
			return
		}
		_, pattern := calls.Handler(r)
		switch {
		case err == nil, pattern == pagePattern && !asks, pattern == signInPattern:
			next.ServeHTTP(w, r.WithContext(ctx))
		case errors.Is(err, ErrSignIn):
			reply(w, http.StatusUnauthorized, map[string]string{"error": "Sign in first."})
		default:
			answer(w, nil, err)
		}
	})
}

// enter asks the door. Without one, only this machine may come in. A website can
// point its own name at 127.0.0.1, and the browser would then let it read the answers.
func enter(door Door, r *http.Request) (context.Context, error) {
	if door != nil {
		return door.Enter(r)
	}
	if !Local(HostName(r.Host)) {
		return r.Context(), OnlyHere
	}
	return r.Context(), nil
}

// access adds the calls about coming in.
func access(mux *http.ServeMux, door Door) {
	mux.HandleFunc("GET /api/access", func(w http.ResponseWriter, _ *http.Request) {
		found, err := door.Access()
		answer(w, found, err)
	})
	mux.HandleFunc("POST /api/access", func(w http.ResponseWriter, r *http.Request) {
		var wish struct {
			On       bool
			Password string
		}
		if read(w, r, &wish) {
			cookie, key, err := door.SetAccess(r.Context(), wish.On, wish.Password)
			admit(w, cookie, key, err)
		}
	})
	mux.HandleFunc(signInPattern, func(w http.ResponseWriter, r *http.Request) {
		var given struct{ Password string }
		if !read(w, r, &given) {
			return
		}
		cookie, key, err := door.SignIn(r.Context(), given.Password)
		if errors.Is(err, ErrWrongPassword) {
			log.Print("croft refused a wrong password at the sign-in from ", r.RemoteAddr) //nolint:gosec // The server fills it in, not the sender.
			reply(w, http.StatusForbidden, map[string]string{"error": "That isn't the Croft password."})
			return
		}
		admit(w, cookie, key, err)
	})
	mux.HandleFunc("POST /api/signout", func(w http.ResponseWriter, r *http.Request) {
		admit(w, door.SignOut(r), "", nil)
	})
}

// admit gives the page the two halves of a session. An empty key means that the
// page needs none.
func admit(w http.ResponseWriter, cookie *http.Cookie, key string, err error) {
	if cookie != nil && err == nil {
		http.SetCookie(w, cookie)
	}
	answer(w, map[string]string{"key": key}, err)
}

// SessionCookie is the name of the cookie that a signed-in browser has.
const SessionCookie = "croft_session"
