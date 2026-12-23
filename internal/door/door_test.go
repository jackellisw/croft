package door_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/door"
	"github.com/jackellisw/croft/internal/overview"
)

const (
	password = "a good one"
	lan      = "192.168.1.5"
	laptop   = "192.168.1.20:50000"
)

// A house is a Croft with a door, and what a browser in it holds.
type house struct {
	*door.Door
	http.Handler
	set  door.Setting
	fail error
	now  time.Time
}

func newHouse(t *testing.T, on bool) *house {
	h := &house{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	h.set = door.Setting{Names: []string{"croft.example"}}.Switch(on)
	file := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, file, password)
	h.Door = &door.Door{
		Load:     func() (door.Setting, error) { return h.set, h.fail },
		Save:     func(s door.Setting) error { h.set, h.fail = s, nil; return nil },
		Password: file, Guesses: &approval.Guesses{}, Name: "Beelink.example", Port: 4747,
		Home:  func() ([]netip.Addr, error) { return nil, nil },
		Serve: func(net.Listener) {}, Now: func() time.Time { return h.now },
	}
	h.Handler = api.Handler(nil, func(context.Context, bool) (overview.Picture, error) {
		return overview.Picture{Headline: "a secret"}, nil
	}, nil, nil, h.Door, fstest.MapFS{"index.html": {Data: []byte("the page")}})
	return h
}

// A call is a request, as the machine sees it. The rest is from a laptop at home.
type call struct {
	method, path, body string
	// at is the address of the machine that it came in on.
	at, from, host string
	proto          string
	header         map[string]string
	cookies        []*http.Cookie
	key            string
}

func (h *house) do(t *testing.T, c call) *httptest.ResponseRecorder {
	t.Helper()
	or := func(s *string, usual string) {
		if *s == "" {
			*s = usual
		}
	}
	or(&c.method, "POST")
	or(&c.path, "/api/picture")
	or(&c.body, "{}")
	or(&c.at, lan)
	or(&c.from, laptop)
	or(&c.host, c.at+":4747")
	ctx := context.WithValue(t.Context(), http.LocalAddrContextKey, net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(c.at), 4747)))
	r := httptest.NewRequestWithContext(ctx, c.method, c.path, strings.NewReader(c.body))
	r.Host, r.RemoteAddr = c.host, c.from
	if c.proto != "" {
		r.Proto = c.proto
		r.ProtoMajor, r.ProtoMinor, _ = http.ParseHTTPVersion(c.proto)
	}
	for name, value := range c.header {
		r.Header.Set(name, value)
	}
	for _, cookie := range c.cookies {
		r.AddCookie(cookie)
	}
	if c.key != "" {
		r.Header.Set(api.KeyHeader, c.key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK && strings.Contains(w.Body.String(), "a secret") {
		t.Errorf("%+v: a refusal tells a secret", c)
	}
	return w
}

// signIn returns a call from the laptop with a session.
func (h *house) signIn(t *testing.T, c call) call {
	t.Helper()
	c.path, c.body = "/api/signin", `{"password": "`+password+`"}`
	w := h.do(t, c)
	if w.Code != http.StatusOK {
		t.Fatalf("signing in: %d %q", w.Code, w.Body)
	}
	c.path, c.body, c.cookies, c.key = "", "", w.Result().Cookies(), keyIn(t, w.Body) //nolint:bodyclose // It has none.
	return c
}

func keyIn(t *testing.T, body io.Reader) string {
	t.Helper()
	var said struct{ Key string }
	if err := json.NewDecoder(body).Decode(&said); err != nil {
		t.Fatal(err)
	}
	return said.Key
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, say string) {
	t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), say) {
		t.Errorf("got %d %q, want %d with %q", w.Code, w.Body, status, say)
	}
}

const (
	here     = "127.0.0.1"
	onlyHere = "only answers on this machine"
	signIn   = "Sign in first"
	notHome  = "only answers devices at home"
	notName  = "doesn't know this address"
)

func TestWhoMayAsk(t *testing.T) {
	local := call{at: here, from: here + ":50000", host: "localhost:4747"}
	from := func(c call, change func(*call)) call { change(&c); return c }
	proxied := func(name, value string) call {
		return from(local, func(c *call) { c.header = map[string]string{name: value} })
	}
	tests := []struct {
		name   string
		on     bool
		call   call
		status int
		say    string
	}{
		{"off, here", false, local, 200, "a secret"},
		{"off, a laptop", false, call{}, 403, onlyHere},
		{"off, a laptop that says it is local", false, call{host: "localhost:4747"}, 403, onlyHere},
		{"off, a laptop asks for the page", false, call{method: "GET", path: "/"}, 403, onlyHere},
		{"off, a laptop signs in", false, call{path: "/api/signin", body: `{"password": "a good one"}`}, 403, onlyHere},
		{"off, a proxy here", false, proxied("X-Forwarded-For", "192.168.1.20"), 403, onlyHere},
		{"off, a proxy here that says little", false, proxied("Via", "1.1 proxy"), 403, onlyHere},
		{"off, a proxy here asks for the page", false, from(proxied("X-Real-IP", "192.168.1.20"), func(c *call) { c.method, c.path = "GET", "/" }), 403, onlyHere},
		{"off, a proxy here that only speaks an old HTTP", false, from(local, func(c *call) { c.proto = "HTTP/1.0" }), 403, onlyHere},
		{"off, a laptop that gets to 127.0.0.1", false, from(local, func(c *call) { c.from = laptop }), 403, onlyHere},
		{"off, an allowed name", false, from(local, func(c *call) { c.host = "croft.example" }), 403, onlyHere},

		{"on, a laptop", true, call{}, 401, signIn},
		{"on, here", true, local, 401, signIn},
		{"on, a proxy here that hides itself", true, local, 401, signIn},
		{"on, a proxy here", true, proxied("X-Forwarded-For", "192.168.1.20"), 401, signIn},
		{"on, a laptop says that it is this machine", true, call{header: map[string]string{"X-Forwarded-For": "127.0.0.1"}}, 401, signIn},
		{"on, the setting", true, call{method: "GET", path: "/api/access"}, 401, signIn},
		{"on, turning it off", true, call{path: "/api/access", body: `{"on": false}`}, 401, signIn},
		{"on, a call that isn't there", true, call{path: "/api/nothing"}, 401, signIn},
		{"on, a question that isn't there", true, call{method: "GET", path: "/api/nothing"}, 401, signIn},
		{"on, a crooked path", true, call{path: "//api/picture"}, 401, signIn},
		{"on, a crooked path with dots", true, call{path: "/x/../api/picture"}, 401, signIn},
		{"on, an encoded path", true, call{path: "/%61pi/picture"}, 401, signIn},
		{"on, the page", true, call{method: "GET", path: "/"}, 200, "the page"},
		{"on, a file that isn't there", true, call{method: "GET", path: "/../password.json"}, 0, ""},

		{"the machine's name", true, call{host: "beelink:4747"}, 401, signIn},
		{"the machine's name in capitals", true, call{host: "BEELINK.local"}, 401, signIn},
		{"a name that a person allowed", true, call{host: "croft.example"}, 401, signIn},
		{"a name that points here", true, call{host: "evil.example:4747"}, 403, notName},
		{"a name that points here asks for the page", true, call{host: "evil.example:4747", method: "GET", path: "/"}, 403, notName},
		{"a name that points here from here", true, from(local, func(c *call) { c.host = "evil.example:4747" }), 403, notName},
		{"another address", true, call{host: "192.168.1.6:4747"}, 403, notName},
		{"localhost from a laptop", true, call{host: "localhost:4747"}, 403, notName},
		{"no name", true, call{host: ":4747"}, 403, notName},

		{"a public address", true, call{from: "203.0.113.9:50000"}, 403, notHome},
		{"a public address asks for the page", true, call{from: "203.0.113.9:50000", method: "GET", path: "/"}, 403, notHome},
		{"a public address in IPv6", true, call{from: "[2001:db8::9]:50000"}, 403, notHome},
		{"a public address in disguise", true, call{from: "[::ffff:203.0.113.9]:50000"}, 403, notHome},
		{"a neighbour at the same provider", true, call{from: "100.64.0.9:50000"}, 403, notHome},
		{"a proxy for a public address", true, proxied("X-Forwarded-For", "192.168.1.20, 203.0.113.9"), 403, notHome},
		{"a proxy for a public address, the other way", true, proxied("Forwarded", `proto=https;for="[2001:db8::9]:4711"`), 403, notHome},
		{"a proxy for a public address with a port", true, proxied("X-Forwarded-For", "203.0.113.9:4711"), 403, notHome},

		{"another website", true, call{path: "/api/signin", header: map[string]string{"Origin": "http://evil.example"}}, 403, "cross-origin"},
		{"another app on this machine", true, call{path: "/api/signin", header: map[string]string{"Origin": "http://192.168.1.5:8080"}}, 403, "cross-origin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newHouse(t, tt.on).do(t, tt.call)
			if tt.status == 0 {
				tt.status = w.Code // Any answer will do, if it isn't the file.
				if w.Code == http.StatusOK {
					t.Error("got a file")
				}
			}
			expect(t, w, tt.status, tt.say)
			for name, want := range map[string]string{
				"Content-Security-Policy": "frame-ancestors 'none'", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer",
			} {
				if !strings.Contains(w.Header().Get(name), want) {
					t.Errorf("%s is %q", name, w.Header().Get(name))
				}
			}
		})
	}
}

func TestSession(t *testing.T) {
	h := newHouse(t, true)
	in := h.signIn(t, call{})
	expect(t, h.do(t, in), 200, "a secret")
	if c := in.cookies[0]; !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.MaxAge <= 0 || c.Domain != "" || strings.Contains(c.String(), in.key) {
		t.Errorf("the cookie is %q", c)
	}
	other := h.signIn(t, call{})
	if other.key == in.key || other.cookies[0].Value == in.cookies[0].Value {
		t.Error("two sessions are the same")
	}

	half := in
	half.key = ""
	expect(t, h.do(t, half), 401, signIn) // What another app on this machine would have.
	half.key = other.key
	expect(t, h.do(t, half), 401, signIn)
	half.key, half.cookies = in.key, nil
	expect(t, h.do(t, half), 401, signIn)
	half.cookies = []*http.Cookie{{Name: api.SessionCookie, Value: "made-up"}} //nolint:gosec // A browser sends only these two.
	expect(t, h.do(t, half), 401, signIn)
	half.cookies = append(half.cookies, in.cookies...)
	expect(t, h.do(t, half), 200, "a secret") // Another app's cookie is in the way.

	stolen := in
	stolen.host = "evil.example"
	expect(t, h.do(t, stolen), 403, notName)
	stolen = in
	stolen.from = "203.0.113.9:50000"
	expect(t, h.do(t, stolen), 403, notHome)
	stolen = in
	stolen.header = map[string]string{"Origin": "http://evil.example"}
	expect(t, h.do(t, stolen), 403, "cross-origin")

	out := in
	out.path = "/api/signout"
	w := h.do(t, out)
	if gone := w.Result().Cookies(); len(gone) != 1 || gone[0].MaxAge >= 0 { //nolint:bodyclose // It has none.
		t.Errorf("signing out leaves %v", gone)
	}
	expect(t, h.do(t, in), 401, signIn)
	expect(t, h.do(t, other), 200, "a secret")
}

func TestSessionEnds(t *testing.T) {
	tests := []struct {
		name   string
		happen func(*testing.T, *house, call)
		status int
		say    string
	}{
		{"after a week", func(_ *testing.T, h *house, _ call) { h.now = h.now.Add(7*24*time.Hour + time.Second) }, 401, signIn},
		{"with a new password", func(t *testing.T, h *house, _ call) {
			if err := approval.Set(h.Password, password, password); err != nil {
				t.Fatal(err)
			}
		}, 401, signIn},
		{"without a password", func(t *testing.T, h *house, _ call) {
			if err := os.Remove(h.Password); err != nil {
				t.Fatal(err)
			}
		}, 403, onlyHere},
		{"when the password file is broken", func(t *testing.T, h *house, _ call) {
			if err := os.WriteFile(h.Password, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, 403, onlyHere},
		{"when the setting is broken", func(_ *testing.T, h *house, _ call) { h.fail = errors.New("broken") }, 403, onlyHere},
		{"when access goes off on the page", func(t *testing.T, h *house, in call) {
			in.path, in.body = "/api/access", `{"on": false}`
			expect(t, h.do(t, in), 200, `"key":""`)
		}, 403, onlyHere},
		{"when access goes off in a terminal", func(_ *testing.T, h *house, _ call) { h.set = h.set.Switch(false) }, 403, onlyHere},
		{"when access goes off and on", func(_ *testing.T, h *house, _ call) { h.set = h.set.Switch(false).Switch(true) }, 401, signIn},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newHouse(t, true)
			in := h.signIn(t, call{})
			tt.happen(t, h, in)
			expect(t, h.do(t, in), tt.status, tt.say)
		})
	}
}

// Croft must not guess that nobody has to sign in.
func TestABrokenSettingOnThisMachine(t *testing.T) {
	h := newHouse(t, true)
	h.fail = errors.New("the setting is broken")
	expect(t, h.do(t, call{at: here, from: here + ":50000", host: "localhost"}), 500, "the setting is broken")
}

func TestTurningItOn(t *testing.T) {
	local := call{at: here, from: here + ":50000", host: "localhost:4747", path: "/api/access"}
	turn := func(body string) call { c := local; c.body = body; return c }

	h := newHouse(t, false)
	expect(t, h.do(t, turn(`{"on": true}`)), 403, "isn't the Croft password")
	expect(t, h.do(t, turn(`{"on": true, "password": "a guess"}`)), 403, "isn't the Croft password")
	if h.set.On {
		t.Fatal("it went on without the password")
	}
	w := h.do(t, turn(`{"on": true, "password": "a good one"}`))
	expect(t, w, 200, "key")
	if !h.set.On || len(h.set.Names) != 1 {
		t.Errorf("the setting is %+v", h.set)
	}
	in := local
	in.method, in.cookies, in.key = "GET", w.Result().Cookies(), keyIn(t, w.Body) //nolint:bodyclose // It has none.
	expect(t, h.do(t, in), 200, `"on":true`)
	expect(t, h.do(t, call{at: here, from: here + ":50001", host: "localhost"}), 401, signIn)

	h = newHouse(t, false)
	if err := os.Remove(h.Password); err != nil {
		t.Fatal(err)
	}
	expect(t, h.do(t, turn(`{"on": true, "password": ""}`)), 409, "no Croft password yet")
	if h.set.On {
		t.Error("it went on when there is no password")
	}
}

func TestGuessingAtTheDoor(t *testing.T) {
	h := newHouse(t, true)
	in := h.signIn(t, call{})
	guess := call{path: "/api/signin", body: `{"password": "a guess"}`, from: "192.168.1.66:1"}
	for range 5 {
		expect(t, h.do(t, guess), 403, "isn't the Croft password")
	}
	guess.body = `{"password": "a good one"}`
	expect(t, h.do(t, guess), 409, "Wait half a minute")
	guess.from = "192.168.1.66:2" // Another connection is still the same device.
	guess.header = map[string]string{"X-Forwarded-For": "192.168.1.67"}
	expect(t, h.do(t, guess), 409, "Wait half a minute")

	// The owner comes in all the same: signed in, here, and with another device.
	expect(t, h.do(t, in), 200, "a secret")
	h.signIn(t, call{at: here, from: here + ":50000", host: "localhost"})
	h.signIn(t, call{from: "192.168.1.21:50000"})
	h.now = h.now.Add(31 * time.Second)
	h.signIn(t, call{from: "192.168.1.66:3"})
}

// A program on this machine can call from 127.0.0.2, 127.0.0.3 and so on.
func TestGuessingFromManyLocalAddresses(t *testing.T) {
	h := newHouse(t, true)
	guess := call{at: here, host: "localhost", path: "/api/signin", body: `{"password": "a guess"}`}
	for i := range 5 {
		guess.from = fmt.Sprintf("127.0.0.%d:50000", i+1)
		expect(t, h.do(t, guess), 403, "isn't the Croft password")
	}
	guess.from = "127.0.0.9:50000"
	expect(t, h.do(t, guess), 409, "Wait half a minute")
}

// Everybody behind a proxy on this machine has the same address as the person here.
func TestGuessingThroughAProxy(t *testing.T) {
	h := newHouse(t, true)
	local := call{at: here, from: here + ":50000", host: "localhost", path: "/api/signin"}
	guess := local
	guess.body, guess.header = `{"password": "a guess"}`, map[string]string{"X-Forwarded-For": "192.168.1.66"}
	for range 5 {
		expect(t, h.do(t, guess), 403, "isn't the Croft password")
	}
	expect(t, h.do(t, guess), 409, "Wait half a minute")
	h.signIn(t, local)
}

// A stranger that sends a request and never ends it must not keep the connection.
func TestAStallingStranger(t *testing.T) {
	h := newHouse(t, true)
	limit := make(chan time.Time, 1)
	r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/picture", nil)
	h.ServeHTTP(&timed{httptest.NewRecorder(), limit}, r)
	select {
	case at := <-limit:
		if left := time.Until(at); left <= 0 || left > time.Minute {
			t.Errorf("a stranger has %v", left)
		}
	default:
		t.Error("a stranger can take forever")
	}
}

type timed struct {
	*httptest.ResponseRecorder
	limit chan time.Time
}

func (w *timed) SetReadDeadline(at time.Time) error { w.limit <- at; return nil }

// This one has real connections. 127.0.0.2 plays the address at home, so nothing
// outside this machine can ever connect to it.
func TestListening(t *testing.T) {
	h := newHouse(t, false)
	home := netip.MustParseAddr("127.0.0.2")
	h.Home = func() ([]netip.Addr, error) { return []netip.Addr{home}, nil }
	var on atomic.Bool // The door looks at the setting from more than one place.
	h.Load = func() (door.Setting, error) { return door.Setting{On: on.Load(), Turn: "1"}, nil }
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", here+":0")
	if err != nil {
		t.Fatal(err)
	}
	h.Port = l.Addr().(*net.TCPAddr).Port
	server := &http.Server{Handler: h, ReadHeaderTimeout: time.Second}
	h.Serve = func(l net.Listener) { _ = server.Serve(l) }
	go h.Serve(l)
	t.Cleanup(func() { _ = server.Close() })

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	// Each request gets a connection of its own.
	browser := http.Client{Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}}
	key := ""
	post := func(at, path, body string) (int, string) {
		r, err := http.NewRequestWithContext(t.Context(), "POST", at+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set(api.KeyHeader, key)
		w, err := browser.Do(r)
		if _, no := errors.AsType[*url.Error](err); no {
			return 0, ""
		}
		defer func() { _ = w.Body.Close() }()
		said, err := io.ReadAll(w.Body)
		if err != nil {
			t.Fatal(err)
		}
		return w.StatusCode, string(said)
	}
	want := func(at, path, body string, status int) string {
		t.Helper()
		got, said := post(at, path, body)
		if got != status {
			t.Errorf("%s%s: %d %q, want %d", at, path, got, said, status)
		}
		return said
	}
	machine := "http://" + l.Addr().String()
	away := strings.Replace(machine, here, home.String(), 1)

	h.Tend()
	want(machine, "/api/picture", "{}", 200)
	want(away, "/api/picture", "{}", 0)

	on.Store(true)
	h.Tend()
	if a, err := h.Access(); err != nil || !a.On || a.Address != away || a.Problem != "" {
		t.Errorf("%+v, %v; want it at %s", a, err, away)
	}
	want(machine, "/api/picture", "{}", 401)
	want(away, "/api/picture", "{}", 401)
	key = keyIn(t, strings.NewReader(want(away, "/api/signin", `{"password": "a good one"}`, 200)))
	want(away, "/api/picture", "{}", 200)

	on.Store(false)
	h.Tend()
	want(away, "/api/picture", "{}", 0)
	want(machine, "/api/picture", "{}", 200)

	// Somebody else has the port, and then lets it go.
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", strings.TrimPrefix(away, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	on.Store(true)
	h.Tend()
	if a, err := h.Access(); err != nil || !a.On || a.Address != "" || !strings.Contains(a.Problem, "can't use 127.0.0.2") {
		t.Errorf("with the port taken: %+v, %v", a, err)
	}
	if err := taken.Close(); err != nil {
		t.Fatal(err)
	}
	h.Tend()
	want(away, "/api/picture", "{}", 401)

	h.Home = func() ([]netip.Addr, error) { return nil, nil }
	h.Tend()
	want(away, "/api/picture", "{}", 0)
	if a, err := h.Access(); err != nil || a.Address != "" || !strings.Contains(a.Problem, "no home network") {
		t.Errorf("without a network: %+v, %v", a, err)
	}
}
