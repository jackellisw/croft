package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// known is an app that starts with a login that everybody can look up, and that
// takes the new one in a form on its page.
var known = strings.NewReplacer(
	`    - {ask: login, call: add-login, list: items, each: ., same: [{at: name, is: "{login.name}"}], undo: remove, ours: [{at: made, is: croft}]}`,
	`    - ask: login
      call: change-login
      list: feed
      each: .
      session: {call: enter, closed: true, known: {name: admin, password: admin}}`,
	"  add: {post: /links", `  feed: {get: /feed, effect: none}
  enter: {get: /feed, basic: {name: "{login.name}", password: "{login.password}"}, effect: none}
  change-login: {post: /me, sheet: /me, headers: {X-Name: "{login.email}"}, body: {password: "{login.password}"}, effect: change, why: Changes the login.}
  add: {post: /links`,
).Replace(good)

func TestParseAKnownLogin(t *testing.T) {
	p, err := pack.Parse([]byte(known))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Claims() {
		t.Error("Croft doesn't make its first login")
	}
	for name, tt := range map[string]struct{ old, new, want string }{
		"half a login":               {"{name: admin, password: admin}", "{name: admin}", "session.known needs closed, a name and a password"},
		"no closed":                  {"closed: true, ", "", "session is for a login with same"},
		"a sign-in without a login":  {`basic: {name: "{login.name}", password: "{login.password}"}, `, "", "session needs a post call, or a get call with basic"},
		"a page with a query":        {"sheet: /me", "sheet: /me?a=b", "sheet is the path of a page"},
		"a page and nothing to send": {`, body: {password: "{login.password}"}`, "", "sheet is the path of a page"},
		"a login in another call":    {"{get: /feed, effect", "{get: /feed, headers: {X-Name: a}, effect", "headers are for the login of an app"},
	} {
		if !strings.Contains(known, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(known, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, tt.want)
		}
	}
}

// An app can need a file from the internet, and a call after its first library.
func TestParseWhatAnAppNeedsFirst(t *testing.T) {
	const sum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	ready := strings.NewReplacer("\nrun:\n", `
first:
  - {call: add-library, what: your library, list: feed, each: ., same: [{at: name, is: a}], folder: library/music, then: scan}
run:
  makes: [library/books]
  gives: [{path: library/books/a.db, what: an empty library, from: "https://example.test/a.db", sha256: `+sum+`}]
`, "  feed: {get", `  add-library: {post: /libraries, body: {name: a}, effect: change, why: Adds a library.}
  scan: {post: "/libraries/{id}/scan", effect: change, why: Looks through it.}
  feed: {get`).Replace(known)
	if _, err := pack.Parse([]byte(ready)); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct{ old, new, want string }{
		"another folder":       {"path: library/books/", "path: library/films/", "a path in one of run.makes"},
		"a way out":            {"path: library/books/", "path: library/books/../", "a path in one of run.makes"},
		"no encryption":        {"https://example.test", "http://example.test", "starts with https://"},
		"no sum":               {sum, "abc", "sha256 with 64 hex digits"},
		"two conditions":       {"folder: library/music", "folder: library/music, with: other", "with and folder don't go together"},
		"a scan of everything": {"/libraries/{id}/scan", "/scan", "then must be a post call with one placeholder"},
	} {
		if !strings.Contains(ready, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(ready, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, tt.want)
		}
	}
}
