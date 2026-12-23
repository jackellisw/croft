// Package door decides who may open Croft's page. By default that is only a
// person on this machine. See docs/decisions/0038-open-from-other-devices.md.
package door

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
)

const (
	// lasts is how long somebody stays signed in.
	lasts = 7 * 24 * time.Hour
	// every is how often Croft looks whether it is still open to the right
	// addresses. The router can give this machine another one.
	every = 2 * time.Second
)

// These are the reasons for not answering somebody at all.
const (
	notAtHome api.Stranger = "Croft only answers devices at home."
	otherName api.Stranger = "Croft doesn't know this address as its own. To allow a name, run on the server: croft access on NAME"
)

// A Setting is what a person chose. It outlives a restart.
type Setting struct {
	On bool `json:"on"`
	// Names are the ones that Croft answers to, besides the machine's own.
	Names []string `json:"names,omitempty"`
	// Turn is another one each time that access goes on, so a session from
	// before doesn't come back to life.
	Turn string `json:"turn,omitempty"`
}

// Switch turns access on or off.
func (s Setting) Switch(on bool) Setting {
	if on && !s.On {
		s.Turn = rand.Text()
	}
	s.On = on
	return s
}

// A Door knows who has signed in, and listens on the home network while a person
// wants that. The one on this machine is always open, and isn't its business.
type Door struct {
	Load func() (Setting, error)
	Save func(Setting) error
	// Password is the file that holds the password, and Guesses counts the wrong ones.
	Password string
	Guesses  *approval.Guesses
	// Name is what this machine is called, and Port is where the page is.
	Name string
	Port int
	// Home finds the addresses of this machine on the home network.
	Home func() ([]netip.Addr, error)
	// Serve answers what comes in, until the listener closes.
	Serve func(net.Listener)
	Now   func() time.Time

	// switching keeps two changes of the setting apart, tending does that for two
	// looks at it, and mu guards the rest.
	switching sync.Mutex
	tending   sync.Mutex
	mu        sync.Mutex
	sessions  map[sum]session
	open      map[netip.Addr]net.Listener
	address   string
	problem   string
}

type sum = [sha256.Size]byte

// A session has two halves. The browser sends the cookie to everything on this
// machine, whatever its port, so other apps get to see it. Only Croft's own page
// can read the key.
type session struct {
	key   sum
	era   string
	until time.Time
}

// era returns the names that Croft answers to, and a word that changes with every
// new password and every time that access goes on. It is empty while access is
// off, which it also is without a password.
func (d *Door) era() (names []string, era string, err error) {
	s, err := d.Load()
	if err != nil || !s.On {
		return nil, "", err
	}
	stamp, err := approval.Stamp(d.Password)
	if err != nil || stamp == "" {
		return nil, "", err
	}
	return s.Names, stamp + s.Turn, nil
}

// Enter finds out who sent a request. It tells this machine from others by the
// address that the connection came in on, which nobody can make up. A proxy on
// this machine looks the same as a person here, so while access is on, that
// person has to sign in as well.
func (d *Door) Enter(r *http.Request) (context.Context, error) {
	ctx := r.Context()
	at := arrived(r)
	from, _ := netip.ParseAddrPort(r.RemoteAddr) // Without one, from is an address that isn't at home.
	// Some routing settings let another machine reach 127.0.0.1 as well.
	here := at == loopback && from.Addr().IsLoopback()
	host := strings.ToLower(api.HostName(r.Host))
	names, era, err := d.era()
	if era == "" {
		if !here || !api.Local(host) || passedOn(r) {
			return ctx, api.OnlyHere
		}
		return ctx, err
	}
	if !atHome(from.Addr()) || forStranger(r.Header) {
		return ctx, notAtHome
	}
	known := here && api.Local(host) || host == at.String() || slices.Contains(d.names(names), host)
	if !known {
		return ctx, otherName
	}
	if id, ok := d.session(r, era); ok {
		return approval.As(ctx, approval.Who{Name: "session " + string(id[:])}), nil
	}
	// Whoever guesses through a proxy must not make the person at this machine wait.
	who := approval.Who{Name: from.Addr().Unmap().String(), Stranger: !here || passedOn(r)}
	if here {
		who.Name = "this machine" // A program here can call from any address in 127.0.0.0/8.
	}
	return approval.As(ctx, who), api.ErrSignIn
}

// names adds the machine's own names. Nobody can point one of these at another
// address from the internet, because no such name is for sale.
func (d *Door) names(allowed []string) []string {
	own, _, _ := strings.Cut(strings.ToLower(d.Name), ".")
	if own == "" {
		return allowed
	}
	return append([]string{own, own + ".local"}, allowed...)
}

func (d *Door) session(r *http.Request, era string) (sum, bool) {
	key := sha256.Sum256([]byte(r.Header.Get(api.KeyHeader)))
	d.mu.Lock()
	defer d.mu.Unlock()
	// Another app on this machine can leave a cookie with the same name.
	for _, c := range r.CookiesNamed(api.SessionCookie) {
		id := sha256.Sum256([]byte(c.Value))
		s, ok := d.sessions[id]
		if ok && s.era == era && d.Now().Before(s.until) && subtle.ConstantTimeCompare(s.key[:], key[:]) == 1 {
			return id, true
		}
	}
	return sum{}, false
}

// Access says whether other devices at home can open Croft, and where.
func (d *Door) Access() (api.Access, error) {
	_, era, err := d.era()
	if err != nil || era == "" {
		return api.Access{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return api.Access{On: true, Address: d.address, Problem: d.problem}, nil
}

// SetAccess turns access on or off. Turning it on needs the password. Then this
// machine asks for a sign-in too, so whoever turns it on gets one at once.
func (d *Door) SetAccess(ctx context.Context, on bool, password string) (*http.Cookie, string, error) {
	stamp := ""
	if on {
		var err error
		// If the password changes meanwhile, the session is for the old one, and is worth nothing.
		if stamp, err = approval.Stamp(d.Password); err != nil {
			return nil, "", err
		}
		if err := d.check(ctx, password); err != nil {
			return nil, "", err
		}
	}
	d.switching.Lock()
	defer d.switching.Unlock()
	s, err := d.Load()
	if err != nil && on { // Turning it off has to work also if the file is broken.
		return nil, "", err
	}
	s = s.Switch(on)
	if err := d.Save(s); err != nil {
		return nil, "", err
	}
	d.Tend()
	if !on {
		return ended(), "", nil
	}
	cookie, key := d.admit(stamp + s.Turn)
	return cookie, key, nil
}

// SignIn starts a session for somebody who knows the password.
func (d *Door) SignIn(ctx context.Context, password string) (*http.Cookie, string, error) {
	_, era, err := d.era()
	if err != nil || era == "" {
		return nil, "", err
	}
	if err := d.check(ctx, password); err != nil {
		return nil, "", err
	}
	cookie, key := d.admit(era)
	return cookie, key, nil
}

func (d *Door) check(ctx context.Context, password string) error {
	err := d.Guesses.Try(ctx, d.Now(), func() error { return approval.Check(d.Password, password) })
	if errors.Is(err, approval.ErrNoPassword) {
		return api.Refusal("There is no Croft password yet. Set one first.")
	}
	return api.AboutPassword(err)
}

// admit makes a session. Croft keeps only the hashes, and only in memory.
func (d *Door) admit(era string) (*http.Cookie, string) {
	id, key := rand.Text(), rand.Text()
	d.mu.Lock()
	defer d.mu.Unlock()
	for old, s := range d.sessions {
		if s.era != era || !d.Now().Before(s.until) {
			delete(d.sessions, old)
		}
	}
	if d.sessions == nil {
		d.sessions = map[sum]session{}
	}
	d.sessions[sha256.Sum256([]byte(id))] = session{sha256.Sum256([]byte(key)), era, d.Now().Add(lasts)}
	return cookie(id, int(lasts.Seconds())), key
}

// SignOut ends the session of this request.
func (d *Door) SignOut(r *http.Request) *http.Cookie {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range r.CookiesNamed(api.SessionCookie) {
		delete(d.sessions, sha256.Sum256([]byte(c.Value)))
	}
	return ended()
}

func ended() *http.Cookie { return cookie("", -1) }

func cookie(value string, seconds int) *http.Cookie {
	//nolint:gosec // It can't be Secure, because a browser would then not send it: there is no TLS.
	return &http.Cookie{
		Name: api.SessionCookie, Value: value, Path: "/api/", MaxAge: seconds,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

// Run tends the door until Croft stops.
func (d *Door) Run(ctx context.Context) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			d.Tend()
		}
	}
}

// Tend listens on the home network if a person wants that, and nowhere else. A
// person can change it in a terminal, and the password file can disappear.
func (d *Door) Tend() {
	d.tending.Lock()
	defer d.tending.Unlock()
	_, era, err := d.era()
	var want []netip.Addr
	if era != "" {
		want, err = d.Home()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.address, d.problem = "", ""
	if era == "" {
		clear(d.sessions)
	}
	if err != nil {
		d.problem = "Croft can't tell which networks this server is on."
	} else if era != "" && len(want) == 0 {
		d.problem = "Croft found no home network on this server."
	}
	for at, l := range d.open {
		if !slices.Contains(want, at) {
			_ = l.Close()
			delete(d.open, at)
		}
	}
	for _, at := range want {
		where := net.JoinHostPort(at.String(), strconv.Itoa(d.Port))
		if d.open[at] == nil && !d.listen(at, where) {
			d.problem = "Croft can't use " + where + "."
			continue
		}
		if d.address == "" {
			d.address = "http://" + where
		}
	}
	if d.address != "" {
		d.problem = "" // One way in is enough.
	}
}

// listen opens one address. mu is locked.
func (d *Door) listen(at netip.Addr, where string) bool {
	l, err := net.Listen("tcp", where) //nolint:noctx // It returns at once.
	if err != nil {
		return false
	}
	if d.open == nil {
		d.open = map[netip.Addr]net.Listener{}
	}
	d.open[at] = l
	go func() {
		d.Serve(l)
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.open[at] == l { // It broke, so the next look opens it again.
			delete(d.open, at)
		}
	}()
	return true
}
