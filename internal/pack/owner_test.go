package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// owned is an app that belongs to an account at its maker.
var owned = strings.NewReplacer(
	"needs:\n", `  takes: {format: code, name: a code, say: Get one there., file: code, path: /config/code, pattern: "^claim-[a-z]{8,}$", link: "https://maker.example/claim", late: It works for 4 minutes.}
  shortcut: {say: Change language, path: /settings}
  owner:
    button: Sign in
    say: Opens a new tab
    paste: {name: Or paste a code, say: It works for 4 minutes., wrong: That isn't a code.}
    headers: {X-Client: "{client}"}
    ask: {post: "https://maker.example/pins", id: id, code: code}
    page: "https://maker.example/auth#{client}&{code}"
    look: {get: "https://maker.example/pins/{id}", token: token}
    trade: {get: "https://maker.example/token", header: X-Token, code: token}
    call: claim
    list: who
    same: [{at: claimed, is: true}]
    mine: settings
first:
  - {call: save, list: settings, what: the address, each: ., same: [{at: home, is: "{home}"}], chosen: {at: home, not_in: [""]}, note: It reads a little of each file.}
needs:
`,
	"  add: {post: /links", `  who: {get: /who, effect: none, open: true}
  settings: {get: /settings, effect: none}
  save: {put: /settings, query: {home: "{home}"}, effect: change, why: Saves a setting.}
  claim: {post: /claim, query: {code: "{owner.code}"}, effect: change, why: Makes it yours.}
  add: {post: /links`,
).Replace(good)

func TestParseAnOwner(t *testing.T) {
	p, err := pack.Parse([]byte(owned))
	if err != nil {
		t.Fatal(err)
	}
	if !p.HasOwner() || !p.First[0].UsesHome(p.Calls["save"]) || p.First[0].UsesHome(p.Calls["claim"]) {
		t.Errorf("the owner or the address at home got lost: %+v", p.First)
	}
	if p, err = pack.Parse([]byte(good)); err != nil || p.HasOwner() {
		t.Errorf("an ordinary app has no owner elsewhere: %v", err)
	}
	for name, tt := range map[string]struct{ old, new, want string }{
		"no encryption":             {"post: \"https://maker.example/pins\"", "post: \"http://maker.example/pins\"", "run.owner.ask must be a full https address"},
		"a host that is filled in":  {"https://maker.example/pins/{id}", "https://{id}/pins", "run.owner.look must be a full https address"},
		"a login in the address":    {"https://maker.example/token", "https://a:b@maker.example/token", "run.owner.trade must be a full https address"},
		"a secret for the maker":    {"&{code}", "&{key}", "run.owner.page can't have {key}"},
		"no code to paste":          {"wrong: That isn't a code.", "wrong: \"\"", "run.owner.paste needs name, say and wrong"},
		"no words on the button":    {"button: Sign in", "button: \"\"", "needs button and say"},
		"no token":                  {", token: token}", "}", "look {id} and token"},
		"a claim without the code":  {"{code: \"{owner.code}\"}", "{code: x}", "needs a post call with {owner.code}"},
		"a look that needs a key":   {", open: true", "", "must be a call that needs no key"},
		"no way to see it is owned": {"    same: [{at: claimed, is: true}]\n", "", "needs no key, with same"},
		"a claim that only looks":   {"    call: claim", "    call: who", `"who" must have effect change`},
		"a shortcut elsewhere":      {"path: /settings}", "path: //other.example}", "run.shortcut needs say and a path"},
		"an entry's own address":    {"put: /settings", "put: \"/settings/{id}\"", "without placeholders in its path"},
	} {
		if !strings.Contains(owned, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(owned, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}
}
