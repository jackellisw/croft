package pack

import (
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// An Owner says how a new app gets its owner, if that is an account at the app's
// maker. A person signs in there, on the maker's own page, and Croft exchanges that
// for a code that makes the app theirs. Croft calls no address outside the stack but
// the ones in here. See decision 48.
type Owner struct {
	// Button and Say are what the person reads before they go there.
	Button string `yaml:"button"`
	Say    string `yaml:"say"`
	// Paste has the words for the other way: a code that the person gets themselves,
	// from the link in run.takes.
	Paste Paste `yaml:"paste"`
	// Headers go with every call to the maker. {client} is a new random name for each
	// sign-in.
	Headers map[string]string `yaml:"headers"`
	// Ask begins a sign-in, Look tells how it stands, and Trade gets the code.
	Ask   MakerCall `yaml:"ask"`
	Look  MakerCall `yaml:"look"`
	Trade MakerCall `yaml:"trade"`
	// Page is where the person signs in. It can have {client} and {code}.
	Page string `yaml:"page"`
	// Call gives the app the code, as {owner.code}. List shows whether the app
	// belongs to somebody, and Same is true then.
	Call string `yaml:"call"`
	List string `yaml:"list"`
	Same []Test `yaml:"same"`
	// Mine is a call that the app answers only for its owner.
	Mine string `yaml:"mine"`
}

// Paste names the field for a code, says how long one works, and what to say about
// something else.
type Paste struct {
	Name  string `yaml:"name"`
	Say   string `yaml:"say"`
	Wrong string `yaml:"wrong"`
}

// A MakerCall is one call to an app's maker. The rest are places in its answer, or
// the header for the token.
type MakerCall struct {
	Get   string            `yaml:"get"`
	Post  string            `yaml:"post"`
	Query map[string]string `yaml:"query"`
	// ID and Code are what Ask gets. {id} in the address of Look is that ID.
	ID   string `yaml:"id"`
	Code string `yaml:"code"`
	// Token is where Look has the person's token once they have signed in. Trade
	// sends it in Header.
	Token  string `yaml:"token"`
	Header string `yaml:"header"`
}

// Address is the call without a query.
func (m MakerCall) Address() string { return m.Get + m.Post } // Only one of the two is set.

// Method goes with Address.
func (m MakerCall) Method() string {
	if m.Post != "" {
		return "POST"
	}
	return "GET"
}

// HasOwner reports whether p belongs to an account at its maker.
func (p Pack) HasOwner() bool { return p.Run != nil && p.Run.Owner != nil }

// Home is the placeholder for the app's address on the home network.
const Home = "{home}"

// UsesHome reports whether the call sends the app's address on the home network.
func (f First) UsesHome(call Call) bool {
	return slices.ContainsFunc(slices.Collect(maps.Values(call.Query)), func(v string) bool { return strings.Contains(v, Home) })
}

var inBraces = regexp.MustCompile(`\{[^}]*\}`)

// atMaker checks an address outside the stack. Nothing that is filled in may
// decide where a call goes.
func (c *checker) atMaker(where, address string, allowed ...string) {
	at, err := url.Parse(address)
	c.require(err == nil && at.Scheme == "https" && at.Hostname() != "" && at.User == nil && !strings.ContainsAny(at.Host, "{}"), "%s must be a full https address", where)
	for _, name := range inBraces.FindAllString(address, -1) {
		c.require(slices.Contains(allowed, name), "%s can't have %s", where, name)
	}
}

func (c *checker) owner(o *Owner) {
	const where = "run.owner"
	c.require(c.pack.TakesCode() && c.pack.API != nil && c.pack.API.Header != "", "%s needs run.takes with a code, for a person who can't sign in, and an app with a header for its key", where)
	c.require(o.Button != "" && o.Say != "", "%s needs button and say", where)
	c.require(o.Paste.Name != "" && o.Paste.Say != "" && o.Paste.Wrong != "" && c.pack.Run.Takes != nil && c.pack.Run.Takes.Link != "" && c.pack.Run.Takes.Late != "", "%s.paste needs name, say and wrong, and run.takes a link and late", where)
	c.atMaker(where+".ask", o.Ask.Address())
	c.atMaker(where+".look", o.Look.Address(), "{id}")
	c.atMaker(where+".trade", o.Trade.Address())
	c.atMaker(where+".page", o.Page, "{client}", "{code}")
	for _, m := range []MakerCall{o.Ask, o.Look, o.Trade} {
		c.require((m.Get == "") != (m.Post == ""), "%s: set get or post in ask, look and trade", where)
	}
	c.require(o.Ask.ID != "" && o.Ask.Code != "" && strings.Contains(o.Look.Address(), "{id}") && o.Look.Token != "" && o.Trade.Header != "" && o.Trade.Code != "", "%s: ask needs id and code, look {id} and token, and trade header and code", where)
	c.uses(where+".call", o.Call, Change)
	c.uses(where+".list", o.List, None)
	c.uses(where+".mine", o.Mine, None)
	c.require(c.pack.Calls[o.Call].Post != "" && slices.Contains(slices.Collect(maps.Values(c.pack.Calls[o.Call].Query)), "{owner.code}"), "%s.call needs a post call with {owner.code} in its query", where)
	c.require(c.pack.Calls[o.List].Open && len(o.Same) > 0, "%s.list must be a call that needs no key, with same", where)
	c.tests(where+".same", o.Same)
}

// A Shortcut is a page of an app, and the words on the button that leads there.
type Shortcut struct {
	Say  string `yaml:"say"`
	Path string `yaml:"path"`
}
