package pack

import (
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
	// Token is where the answer has what takes the place of a key, and End the
	// call that makes it worthless again.
	Token string `yaml:"token"`
	End   string `yaml:"end"`
	// Taken is the HTTP status of the call that makes the login, if there is one.
	Taken int `yaml:"taken"`
}

// A NewKey says how Croft makes its own key in an app that has none to read. List
// shows the keys, Same finds Croft's, and At is where that entry has it.
type NewKey struct {
	Call string `yaml:"call"`
	List string `yaml:"list"`
	Each string `yaml:"each"`
	Same []Test `yaml:"same"`
	At   string `yaml:"at"`
}

// MakesKey reports whether Croft makes the key for the app's API itself.
func (p Pack) MakesKey() bool {
	return p.Run != nil && slices.ContainsFunc(p.Run.Accounts, func(a Account) bool { return a.Key != nil })
}

// Claims reports whether p has a first login for Croft to make.
func (p Pack) Claims() bool {
	return p.Run != nil && slices.ContainsFunc(p.Run.Accounts, func(a Account) bool { return a.Session != nil })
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
	if s == nil {
		c.require(len(a.Before)+len(a.Then) == 0 && a.Key == nil && a.Through == "", "%s: before, then, key and through need session", where)
		return
	}
	c.require(a.Ask == Login && a.Try == nil && a.Undo == "" && (len(a.Same) > 0) != s.Closed && c.pack.API != nil && c.pack.API.Header != "", "%s: session is for a login with same, or closed in its place, and without try and undo, in an app with a header for its key", where)
	c.uses(where+".session.call", s.Call, Change)
	c.require(c.pack.Calls[s.Call].Post != "" && s.Taken >= 400 && s.Taken < 600, "%s.session needs a post call, and the HTTP status that means taken", where)
	c.require(!strings.ContainsAny(s.Value, "{}\n"), "%s.session.value can't have placeholders", where)
	c.require(s.End == "" || s.Token != "", "%s.session.end needs token", where)
	if s.End != "" {
		c.uses(where+".session.end", s.End, Change)
	}
	for _, name := range slices.Concat(a.Before, a.Then) {
		c.uses(where+".before or then", name, Change)
		c.require(c.pack.Calls[name].Get+c.pack.Calls[name].Post != "", "%s: before and then take get and post calls", where)
	}
	if k := a.Key; k != nil {
		c.uses(where+".key.call", k.Call, Change)
		c.uses(where+".key.list", k.List, None)
		c.require(c.pack.Calls[k.Call].Post != "" && k.Each != "" && len(k.Same) > 0 && k.At != "" && s.Token != "", "%s.key needs a post call, each, same, at, and a session with a token", where)
		c.require(len(c.pack.API.Key) == 0, "%s.key is for an app whose key Croft can't read", where)
		c.tests(where+".key.same", k.Same)
	}
}
