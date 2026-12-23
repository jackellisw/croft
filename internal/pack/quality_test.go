package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// keeping is an app that gives others their quality profiles.
var keeping = strings.NewReplacer(
	"session: {call: enter, value: Croft, token: token, end: leave, taken: 403}", "session: {call: enter, cookie: sid, end: leave, taken: 303, closed: true, first_page: /first}",
	"      same: [{at: ready, is: true}]\n", "",
	"list: keys, each: ., same: [{at: name, is: Croft}], at: key}", "at: made.key}",
	"other: {call: add, undo: remove}", "other: {call: add}",
	"  enter: {post: /enter,", "  settings: {get: /settings, page: true, effect: none}\n  save: {post: /settings, query: {/save: \"\"}, page: true, body: {a: \"{answer a}\", wait: false}, effect: change, why: Saves.}\n  enter: {post: /enter, page: true,",
).Replace(claimed) + `
quality:
  choices:
    - {id: best, name: Best, say: The best., size: A lot., profile: A, usual: true}
    - {id: small, name: Small, say: Small., size: Little., profile: B}
  from: {call: status, each: sources}
  before: {call: settings, must: {at: wait, is: false}, save: save}
  state: {call: status, each: apps}
  busy: {at: status, is: busy}
  failed: {at: status, is: failed}
  done: {at: last, exists: true}
  parts:
    - {what: the profiles, at: profiles, new: {at: count, is: 0}, save: save, sync: save}
profiles: {call: status, each: ., name: name, waits: {call: status, each: ., zero: [wait]}}
`

func TestParseQuality(t *testing.T) {
	p, err := pack.Parse([]byte(keeping))
	if err != nil {
		t.Fatal(err)
	}
	if !p.KeepsQuality() || p.Quality.Usual().ID != "best" {
		t.Errorf("got %+v", p.Quality)
	}
	for id, want := range map[string]string{"": "A", "best": "A", "small": "B", "huge": ""} {
		if c, ok := p.Quality.Choice(id); c.Profile != want || ok != (want != "") {
			t.Errorf("%q is %+v, %t", id, c, ok)
		}
	}
	for name, tt := range map[string]struct{ old, new, want string }{
		"no usual choice":            {", usual: true", "", "exactly one is usual"},
		"two usual choices":          {"profile: B", "profile: B, usual: true", "exactly one is usual"},
		"two choices with one ID":    {"id: small", "id: best", "each only once"},
		"a choice without a size":    {"size: Little., ", "", "needs name, say, size and profile"},
		"a choice without a profile": {", profile: B", "", "needs name, say, size and profile"},
		"no parts":                   {"  parts:\n    - {what: the profiles, at: profiles, new: {at: count, is: 0}, save: save, sync: save}\n", "", "needs busy, failed, done and parts"},
		"a part that isn't sent":     {", sync: save}", "}", `no call named ""`},
		"a part that reads":          {", sync: save}", ", sync: status}", `"status" must have effect change`},
		"a setting that isn't read":  {"before: {call: settings,", "before: {call: save,", "quality.before needs a get call"},
		"a wait without a time":      {", zero: [wait]", "", "profiles.waits needs zero"},
		"a check that reads a page":  {"from: {call: status,", "from: {call: settings,", "only a step can read one"},
		"a page that is a form too":  {"settings: {get: /settings, page: true,", "settings: {get: /settings, page: true, text: true,", "page is only for a get or post"},
		"a cookie and a token":       {"cookie: sid,", "cookie: sid, token: t,", "takes the place of token"},
		"a cookie that is no name":   {"cookie: sid,", "cookie: \"a=b\",", "cookie is a name"},
		"a first page that is none":  {"first_page: /first", "first_page: first", "first_page is a path"},
		"taken without a first page": {", first_page: /first", "", "the HTTP status that means taken"},
	} {
		if !strings.Contains(keeping, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(keeping, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}
}
