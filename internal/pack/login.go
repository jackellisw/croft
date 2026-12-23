package pack

import (
	"regexp"
	"slices"
	"strings"
)

// A Session is for the first login of a new app, which whoever comes first can
// make. Croft signs in with it to see whether the login that is there is the
// person's own, and to get what a person gets after they sign in.
type Session struct {
	// Call signs in. Value is what goes in the API's header for it, if the app
	// wants to know who calls.
	Call  string `yaml:"call"`
	Value string `yaml:"value"`
	// Header takes the place of the API's header there.
	Header string `yaml:"header"`
	// Closed means that the app shuts strangers out of the account's List once it
	// has a login. It takes the place of the account's Same.
	Closed bool `yaml:"closed"`
	// FirstPage is where a closed app sends everybody while it has no login.
	FirstPage string `yaml:"first_page"`
	// Token is where the answer has what takes the place of a key, and End the
	// call that makes it worthless again.
	Token string `yaml:"token"`
	End   string `yaml:"end"`
	// Cookie is the name of the cookie that has it, for an app that puts it there.
	Cookie string `yaml:"cookie"`
	// Taken is the HTTP status of the call that makes the login, if there is one.
	Taken int `yaml:"taken"`
	// Known is the login that the app starts with. Everybody can look that up, so
	// Croft changes it, and then makes sure that it opens nothing any more. The
	// account's List is what Croft asks for with it.
	Known *Basic `yaml:"known"`
}

// A NewKey says how Croft makes its own key in an app that has none to read. List
// shows the keys, Same finds Croft's, and At is where that entry has it. Without
// List, the app shows a key only once, and At is where the answer of Call has it.
type NewKey struct {
	Call string `yaml:"call"`
	List string `yaml:"list"`
	Each string `yaml:"each"`
	Same []Test `yaml:"same"`
	At   string `yaml:"at"`
}

var cookieName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// MakesKey reports whether Croft makes the key for the app's API itself.
func (p Pack) MakesKey() bool {
	return p.Run != nil && slices.ContainsFunc(p.Run.Accounts, func(a Account) bool { return a.Key != nil })
}

// Claims reports whether p has a first login for Croft to make.
func (p Pack) Claims() bool {
	return p.Run != nil && slices.ContainsFunc(p.Run.Accounts, func(a Account) bool { return a.Session != nil })
}

// LoginFirst reports whether Croft can't get into p before it has a login.
func (p Pack) LoginFirst() bool {
	return p.Claims() || p.Run != nil && slices.ContainsFunc(p.Run.Accounts, func(a Account) bool { return a.Opens })
}

// TakesCode reports whether p starts with a code that only a person can get.
func (p Pack) TakesCode() bool {
	return p.Run != nil && p.Run.Takes != nil && p.Run.Takes.Format == Code
}

// Triable reports whether somebody can try p next to the media server they have.
func (p Pack) Triable() bool {
	return p.Starts() && p.Run.Choice != nil && p.Run.Choice.Try != nil && p.Run.Ready != nil && (p.Claims() || p.TakesCode())
}

// claim checks the parts of an account that belong to the first login of an app.
func (c *checker) claim(where string, a Account) {
	s := a.Session
	c.require(a.Ask == Login || a.Taken == 0 && len(a.Now) == 0 && a.Refuses == nil && !a.Opens, "%s: taken, now, refuses and opens are for a login", where)
	c.require(!a.NewKey || a.Ask == Login && a.Refuses != nil, "%s: new_key is for a login with refuses", where)
	c.tests(where+".now", a.Now)
	if a.Code != nil {
		c.require(a.Ask == Login && s == nil && a.Code.File != "", "%s: code is a file, for a login without a session", where)
		c.source(where+".code", *a.Code)
	}
	if r := a.Refuses; r != nil {
		c.uses(where+".refuses", r.Call, None)
		c.require(c.pack.Calls[r.Call].Get != "" && !c.pack.Calls[r.Call].ReadsMedia && (r.To == "" || strings.HasPrefix(r.To, "/")), "%s.refuses needs a get call that reads no media, and to is a path", where)
	}
	for _, name := range slices.Concat(a.Before, a.Then) {
		c.uses(where+".before or then", name, Change)
		c.require(c.pack.Calls[name].Get+c.pack.Calls[name].Post != "", "%s: before and then take get and post calls", where)
	}
	if s == nil {
		c.require(a.Key == nil && (a.Ask == Login || a.Through == "" && len(a.Before)+len(a.Then) == 0), "%s: before, then, key and through need session", where)
		c.require(a.Through == "" || a.Refuses == nil && a.Taken == 0, "%s: a login for another app has no refuses and no taken", where)
		c.require(a.Taken == 0 || a.Taken >= 400 && a.Taken < 500, "%s: taken must be an HTTP status from 400 to 499", where)
		return
	}
	c.require(a.Taken == 0 && len(a.Now) == 0, "%s: a session has its own taken, and no now", where)
	c.require(a.Ask == Login && a.Try == nil && a.Undo == "" && (len(a.Same) > 0) != s.Closed && c.pack.API != nil && (c.pack.API.Header != "" || a.Key == nil && s.Token+s.Cookie+s.Value+s.Header == ""), "%s: session is for a login with same, or closed in its place, and without try and undo, in an app with a header for its key", where)
	enter := c.pack.Calls[s.Call]
	if enter.Basic == nil {
		c.uses(where+".session.call", s.Call, Change)
	}
	c.require(enter.Post != "" || enter.Get != "" && enter.Basic != nil, "%s.session needs a post call, or a get call with basic", where)
	c.require((s.Taken >= 400 || s.Taken >= 300 && s.FirstPage != "") && s.Taken < 600 || s.Taken == 0 && s.Known != nil, "%s.session needs the HTTP status that means taken", where)
	c.require(s.Known == nil || s.Closed && s.Known.Name != "" && s.Known.Password != "", "%s.session.known needs closed, a name and a password", where)
	c.require(s.FirstPage == "" || s.Closed && cleanAbsolute(s.FirstPage), "%s.session.first_page is a path, and needs closed", where)
	c.require(s.Cookie == "" || s.Token == "" && cookieName.MatchString(s.Cookie), "%s.session: cookie is a name, and takes the place of token", where)
	c.require(!strings.ContainsAny(s.Value, "{}\n"), "%s.session.value can't have placeholders", where)
	c.require(s.End == "" || s.Token+s.Cookie != "", "%s.session.end needs token or cookie", where)
	if s.End != "" {
		c.uses(where+".session.end", s.End, Change)
	}
	if k := a.Key; k != nil {
		c.uses(where+".key.call", k.Call, Change)
		listed := k.List != "" && k.Each != "" && len(k.Same) > 0
		if k.List != "" {
			c.uses(where+".key.list", k.List, None)
		}
		c.require(c.pack.Calls[k.Call].Post != "" && (listed || k.List+k.Each == "" && len(k.Same) == 0) && k.At != "" && (s.Token+s.Cookie != "" || c.pack.Calls[k.Call].Basic != nil), "%s.key needs a post call, each, same, at, and a session with a token or a call with basic", where)
		c.require(!slices.ContainsFunc(c.pack.API.Key, func(from KeySource) bool { return from.File != "" }), "%s.key is for an app whose key Croft can't read", where)
		c.tests(where+".key.same", k.Same)
	}
}
