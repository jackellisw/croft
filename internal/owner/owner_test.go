package owner_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/owner"
	"github.com/jackellisw/croft/internal/pack"
)

const token = "token-of-sam"

// A maker is a pretend one. Every connection that Croft makes ends up here, and
// hosts tells where it wanted to go.
type maker struct {
	mu            sync.Mutex
	calls, hosts  []string
	clients       map[string]bool
	look, trade   string
	status        map[string]int
	server        *httptest.Server
	offline       bool
	stranger      []string
	redirectsAway bool
}

func newMaker(t *testing.T) *maker {
	t.Helper()
	m := &maker{clients: map[string]bool{}, status: map[string]int{}, look: `{"token": null}`, trade: `{"code": "claim-abcdefgh"}`}
	m.server = httptest.NewTLSServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.server.Close)
	return m
}

func (m *maker) serve(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	call := r.Method + " " + r.URL.Path
	m.calls = append(m.calls, call)
	m.clients[r.Header.Get("X-Client")] = true
	for name := range r.Header {
		if !slices.Contains([]string{"Accept", "Accept-Encoding", "Content-Length", "User-Agent", "X-Client", "X-Token"}, name) {
			m.stranger = append(m.stranger, name)
		}
	}
	if r.UserAgent() != "Croft" {
		m.stranger = append(m.stranger, r.UserAgent())
	}
	if status := m.status[call]; status != 0 {
		if m.redirectsAway {
			w.Header().Set("Location", "https://elsewhere.example/")
		}
		w.WriteHeader(status)
		return
	}
	switch call {
	case "POST /pins":
		if r.URL.RawQuery != "strong=true" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id": 1234567890123, "code": "a-pin"}`))
	case "GET /pins/1234567890123":
		_, _ = w.Write([]byte(m.look))
	case "GET /trade":
		if r.Header.Get("X-Token") != token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(m.trade))
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (m *maker) set(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

func (m *maker) transport() http.RoundTripper {
	return &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // The pretend maker made its own certificate.
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.hosts = append(m.hosts, address)
			if m.offline {
				return nil, errors.New("no network")
			}
			return (&net.Dialer{}).DialContext(ctx, network, m.server.Listener.Addr().String())
		},
	}
}

// app is the server at home.
type app struct {
	owned, mine bool
	err         error
}

func (a *app) Owned(context.Context) (bool, error) { return a.owned, a.err }
func (a *app) Mine(_ context.Context, given string) (bool, error) {
	return a.mine && given == token, a.err
}

func thePack() pack.Pack {
	return pack.Pack{Name: "Player", Run: &pack.Run{
		Takes: &pack.Takes{Pattern: `^claim-[a-z]{8}$`},
		Owner: &pack.Owner{
			Headers: map[string]string{"Accept": "application/json", "X-Client": "{client}"},
			Ask:     pack.MakerCall{Post: "https://maker.example/pins", Query: map[string]string{"strong": "true"}, ID: "id", Code: "code"},
			Page:    "https://page.example/in#?client={client}&code={code}",
			Look:    pack.MakerCall{Get: "https://maker.example/pins/{id}", Token: "token"},
			Trade:   pack.MakerCall{Get: "https://maker.example/trade", Header: "X-Token", Code: "code"},
		},
	}}
}

type test struct {
	*maker
	desk *owner.Desk
	at   time.Time
	app  *app
	id   string
}

func begin(t *testing.T) *test {
	t.Helper()
	s := &test{maker: newMaker(t), at: time.Now(), app: &app{}}
	s.desk = &owner.Desk{Transport: s.transport(), Now: func() time.Time { return s.at }}
	id, page, err := s.desk.Open(t.Context(), thePack())
	if err != nil {
		t.Fatal(err)
	}
	s.id = id
	start, client, _ := strings.Cut(strings.TrimSuffix(page, "&code=a-pin"), "client=")
	if start != "https://page.example/in#?" || !s.clients[client] || len(client) < 20 {
		t.Errorf("the person goes to %s", page)
	}
	return s
}

func (s *test) ask(t *testing.T, want owner.State) {
	t.Helper()
	s.at = s.at.Add(2 * time.Second)
	if state, err := s.desk.Ask(t.Context(), s.id, s.app); err != nil || state != want {
		t.Errorf("got %q and %v, want %q", state, err, want)
	}
}

func TestSignIn(t *testing.T) {
	s := begin(t)
	s.ask(t, owner.Waiting)
	if _, err := s.desk.Take(s.id); !errors.Is(err, owner.ErrGone) {
		t.Errorf("Croft has something before the person signed in: %v", err)
	}
	s.set(func() { s.look = `{"token": "` + token + `"}` })
	s.ask(t, owner.Done)
	for range 2 { // The password can be wrong the first time.
		if typed, err := s.desk.Take(s.id); err != nil || len(typed) != 1 || typed[engine.OwnerCode] != "claim-abcdefgh" {
			t.Errorf("got %v and %v", typed, err)
		}
	}
	calls := len(s.calls)
	s.ask(t, owner.Done)
	if len(s.calls) != calls {
		t.Error("Croft asked again after the end")
	}
	if len(s.stranger) != 0 || len(s.clients) != 1 {
		t.Errorf("Croft told the maker %q, and is %v", s.stranger, s.clients)
	}
	for _, host := range s.hosts {
		if host != "maker.example:443" {
			t.Errorf("Croft called %s", host)
		}
	}
	s.desk.Forget(s.id)
	if _, err := s.desk.Take(s.id); !errors.Is(err, owner.ErrGone) {
		t.Errorf("Croft still has it: %v", err)
	}
	s.ask(t, owner.Late)
}

// Each sign-in has another name, so that nobody can tell that they belong together.
func TestEachSignInIsNew(t *testing.T) {
	s := begin(t)
	first := s.id
	if _, _, err := s.desk.Open(t.Context(), thePack()); err != nil {
		t.Fatal(err)
	}
	if len(s.clients) != 2 {
		t.Errorf("Croft called itself %v", s.clients)
	}
	if state, _ := s.desk.Ask(t.Context(), first, s.app); state != owner.Late {
		t.Errorf("the first one is %q", state)
	}
}

func TestSignInStates(t *testing.T) {
	signed := func(s *test) { s.look = `{"token": "` + token + `"}` }
	for _, tt := range []struct {
		name   string
		before func(s *test)
		want   owner.State
	}{
		{"nobody knows it yet", func(s *test) { s.status["GET /pins/1234567890123"] = 404 }, owner.Waiting},
		{"the maker says no", func(s *test) { s.status["GET /pins/1234567890123"] = 403 }, owner.Refused},
		{"the maker is down", func(s *test) { s.status["GET /pins/1234567890123"] = 503 }, owner.Offline},
		{"the maker wants fewer calls", func(s *test) { s.status["GET /pins/1234567890123"] = 429 }, owner.Offline},
		{"it makes no sense", func(s *test) { s.look = `<html>` }, owner.Refused},
		{"the token is odd", func(s *test) { s.look = `{"token": "a\r\nb: c"}` }, owner.Refused},
		{"it sends Croft elsewhere", func(s *test) { s.status["GET /pins/1234567890123"], s.redirectsAway = 302, true }, owner.Refused},
		{"there is no code", func(s *test) { signed(s); s.status["GET /trade"] = 404 }, owner.Paste},
		{"nobody gets a code", func(s *test) { signed(s); s.status["GET /trade"] = 401 }, owner.Paste},
		{"the code is odd", func(s *test) { signed(s); s.trade = `{"code": "claim-abcdefgh&x=y"}` }, owner.Paste},
		{"the code is missing", func(s *test) { signed(s); s.trade = `{}` }, owner.Paste},
		{"no code for now", func(s *test) { signed(s); s.status["GET /trade"] = 500 }, owner.Offline},
		{"it is theirs already", func(s *test) { signed(s); s.app.owned, s.app.mine = true, true }, owner.Done},
		{"it is somebody else's", func(s *test) { signed(s); s.app.owned = true }, owner.Other},
		{"the app still starts", func(s *test) { signed(s); s.app.err = errors.New("not yet") }, owner.Waiting},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := begin(t)
			s.set(func() { tt.before(s) })
			s.ask(t, tt.want)
			typed, err := s.desk.Take(s.id)
			if tt.want == owner.Done && (err != nil || typed[engine.OwnerIsMe] == "" || typed[engine.OwnerCode] != "") {
				t.Errorf("Croft has %v and %v", typed, err)
			}
			if tt.want != owner.Done && err == nil {
				t.Errorf("Croft has %v", typed)
			}
			for _, host := range s.hosts {
				if host != "maker.example:443" {
					t.Errorf("Croft called %s", host)
				}
			}
			if tt.want != owner.Offline && tt.want != owner.Waiting {
				return
			}
			// It can still work.
			s.set(func() { clear(s.status); signed(s); s.app.err = nil })
			s.ask(t, owner.Done)
		})
	}
}

func TestSignInTakesTooLong(t *testing.T) {
	s := begin(t)
	s.at = s.at.Add(owner.Longest)
	calls := len(s.calls)
	s.ask(t, owner.Late)
	if len(s.calls) != calls {
		t.Error("Croft asked the maker after the end")
	}
}

func TestCodeGetsTooOld(t *testing.T) {
	s := begin(t)
	s.set(func() { s.look = `{"token": "` + token + `"}` })
	s.ask(t, owner.Done)
	s.at = s.at.Add(owner.Fresh)
	if typed, err := s.desk.Take(s.id); !errors.Is(err, owner.ErrGone) {
		t.Errorf("got %v and %v", typed, err)
	}
}

// A page can ask as often as it wants, and the maker gets one call a second.
func TestAsksSlowly(t *testing.T) {
	s := begin(t)
	for range 10 {
		if state, _ := s.desk.Ask(t.Context(), s.id, s.app); state != owner.Waiting {
			t.Errorf("got %q", state)
		}
	}
	if len(s.calls) != 2 {
		t.Errorf("Croft did %v", s.calls)
	}
}

// Nothing that Croft can log has an address or a secret in it.
func TestSignInWithoutTheMaker(t *testing.T) {
	m := newMaker(t)
	m.offline = true
	desk := &owner.Desk{Transport: m.transport()}
	_, _, err := desk.Open(t.Context(), thePack())
	if !errors.Is(err, owner.ErrOffline) || strings.Contains(err.Error(), "maker.example") {
		t.Errorf("got %v", err)
	}
	m.set(func() { m.offline = false; m.status["POST /pins"] = 400 })
	if _, _, err := desk.Open(t.Context(), thePack()); err == nil || errors.Is(err, owner.ErrOffline) || strings.Contains(err.Error(), "maker.example") {
		t.Errorf("got %v", err)
	}
	if _, _, err := desk.Open(t.Context(), pack.Pack{Name: "Player"}); err == nil {
		t.Error("Croft began a sign-in that the pack doesn't have")
	}
}
