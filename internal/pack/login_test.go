package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// claimed is an app whose first login Croft makes, with a key for itself.
var claimed = strings.NewReplacer(
	`    - {ask: login, call: add-login, list: items, each: ., same: [{at: name, is: "{login.name}"}], undo: remove, ours: [{at: made, is: croft}]}`,
	`    - ask: login
      before: [first]
      call: claim
      then: [close]
      list: status
      each: .
      same: [{at: ready, is: true}]
      session: {call: enter, value: Croft, token: token, end: leave, taken: 403}
      key: {call: new-key, list: keys, each: ., same: [{at: name, is: Croft}], at: key}`,
	"  key:\n    - {file: /config/app.json, format: json, at: key}\n", "  ask: Paste a key.\n",
	"  add: {post: /links", `  first: {get: /first, effect: change, why: Makes the first user.}
  claim: {post: /first, body: {password: "{login.password}"}, effect: change, why: Makes the login.}
  close: {post: /close, effect: change, why: Closes the first pages.}
  enter: {post: /enter, body: {password: "{login.password}"}, effect: change, why: Signs in.}
  leave: {post: /leave, effect: change, why: Signs out.}
  keys: {get: /keys, effect: none}
  new-key: {post: /keys, effect: change, why: Makes a key.}
  add: {post: /links`,
).Replace(good)

func TestParseAFirstLogin(t *testing.T) {
	p, err := pack.Parse([]byte(claimed))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Claims() || !p.MakesKey() {
		t.Error("Croft doesn't make its first login or key")
	}
	if p, err = pack.Parse([]byte(good)); err != nil || p.Claims() || p.MakesKey() {
		t.Errorf("an ordinary account isn't a first login: %v", err)
	}
	for name, tt := range map[string]struct{ old, new, want string }{
		"no session":               {"      session: {call: enter, value: Croft, token: token, end: leave, taken: 403}\n", "", "need session"},
		"no way to see it is done": {"      same: [{at: ready, is: true}]\n", "", "session is for a login with same"},
		"no status for taken":      {", taken: 403", "", "the HTTP status that means taken"},
		"a status that is fine":    {"taken: 403", "taken: 200", "the HTTP status that means taken"},
		"a secret in the header":   {"value: Croft", `value: "{login.password}"`, "session.value can't have placeholders"},
		"a call with no effect":    {"call: enter", "call: status", `"status" must have effect change`},
		"an unknown call before":   {"before: [first]", "before: [nothing]", `no call named "nothing"`},
		"a key without a token":    {"token: token, end: leave, ", "", "a session with a token"},
		"a key that isn't found":   {", at: key}", "}", "key needs a post call"},
		"a key that Croft reads":   {"  ask: Paste a key.\n", "  key:\n    - {file: /config/app.json, format: json, at: key}\n", "whose key Croft can't read"},
		"no header":                {"  header: X-Key\n  value: \"{key}\"\n", "  param: key\n", "a header for its key"},
	} {
		if !strings.Contains(claimed, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(claimed, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}
}

func TestParseLook(t *testing.T) {
	with := func(look string) error {
		_, err := pack.Parse([]byte(strings.NewReplacer("  add: {post: /links", "  look: {post: /look, effect: none}\n  add: {post: /links",
			"other: {call: add, undo: remove}", "other: {call: add, undo: remove, look: "+look+"}").Replace(good)))
		return err
	}
	if err := with("{call: look, each: profiles, only: [{at: name, is: Good}], or_first: true}"); err != nil {
		t.Error(err)
	}
	for _, wrong := range []string{"{call: add, each: profiles, only: [{at: name, is: Good}]}", "{call: items, each: profiles, only: [{at: name, is: Good}]}", "{call: look, each: profiles}"} {
		if err := with(wrong); err == nil || !strings.Contains(err.Error(), "other.look") {
			t.Errorf("%s: %v", wrong, err)
		}
	}
}

// guarded is an app whose login Croft sets through its settings, and that sends
// a stranger to a page.
var guarded = strings.NewReplacer(
	`    - {ask: login, call: add-login, list: items, each: ., same: [{at: name, is: "{login.name}"}], undo: remove, ours: [{at: made, is: croft}]}`,
	`    - ask: login
      call: set-login
      list: status
      each: .
      same: [{at: method, not_in: [none]}]
      now: [{at: name, is: "{login.name}"}]
      refuses: {call: front, to: /login}
      finish: Open it at {page} to choose a login.`,
	"  add: {post: /links", `  set-login: {put: /host, body: {password: "{login.password}"}, effect: change, why: Sets the login.}
  front: {get: /, effect: none}
  add: {post: /links`,
).Replace(good)

func TestParseALoginInTheSettings(t *testing.T) {
	p, err := pack.Parse([]byte(guarded))
	if err != nil {
		t.Fatal(err)
	}
	if p.Claims() {
		t.Error("Croft would take this for the first login of an app")
	}
	for name, tt := range map[string]struct{ old, new, want string }{
		"nothing to change":            {"      list: status\n", "", "list"},
		"a put for something else":     {"ask: login\n      call: set-login", "ask: usenet_provider\n      call: set-login", "Only a login without a session can have put"},
		"a proof that changes the app": {"refuses: {call: front", "refuses: {call: set-login", "effect none"},
		"a page that isn't a path":     {"to: /login", "to: login", "to is a path"},
		"a status that is fine":        {"      each: .\n      same: [{at: method", "      each: .\n      taken: 200\n      same: [{at: method", "from 400 to 499"},
		"a body in another put":        {"call: set-login", "call: add", "only post and patch can have a body"},
	} {
		if !strings.Contains(guarded, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(guarded, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}
	// An app can also say only with a status that it has a login.
	silent := strings.NewReplacer("      list: status\n      each: .\n      same: [{at: method, not_in: [none]}]\n      now: [{at: name, is: \"{login.name}\"}]\n", "      taken: 403\n", "set-login: {put:", "set-login: {post:").Replace(guarded)
	if _, err := pack.Parse([]byte(silent)); err != nil {
		t.Error(err)
	}
}
