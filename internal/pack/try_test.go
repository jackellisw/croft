package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// coded is an app that somebody can try. It starts with a code.
var coded = strings.NewReplacer(
	"  folders: {config: /config}\n", `  folders: {config: /config}
  choice: {short: Easy, say: Easy to share., try: {line: On every TV, logins: Everyone gets a new one}}
  ready: {call: items, each: ., only: [{at: kind, is: job}], must: {at: state, is: done}, until: look, start: [add]}
  takes: {name: A code, say: Get one., file: code, format: code, pattern: '^c-[a-z]+$', link: https://example.org/code, late: Too old., path: /config/code, env: {CODE: /config/code}}
`,
	"backup:", "people: {call: items, each: ., name: name, owner: [{at: id, is: 1}]}\nbackup:",
).Replace(good)

// copier is an app that copies watch history.
var copier = strings.NewReplacer(
	"  add: {post: /links", `  direct: {patch: "/items/{id}", items: [{key: reads, value: "{reads}"}], effect: change, why: Says where it goes.}
  add: {post: /links`,
	"backup:", `history:
  servers: items
  each: .
  id: name
  reads: reads
  writes: writes
  direct: direct
  read: {calls: [add], done: [{at: read, exists: true}]}
  write: {calls: [add], done: [{at: copied, exists: true}]}
  hourly: [add]
backup:`,
).Replace(good)

func TestParseWhatATrialNeeds(t *testing.T) {
	p, err := pack.Parse([]byte(coded))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Triable() || !p.TakesCode() {
		t.Error("nobody can try it")
	}
	if p, err = pack.Parse([]byte(good)); err != nil || p.Triable() || p.TakesCode() {
		t.Errorf("an ordinary app is one to try: %v", err)
	}
	if _, err = pack.Parse([]byte(copier)); err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct{ pack, old, new, want string }{
		"no words for the logins":         {coded, ", logins: Everyone gets a new one", "", "choice.try needs line and logins"},
		"a start that changes nothing":    {coded, "start: [add]", "start: [status]", `"status" must have effect change`},
		"a filter without a list":         {coded, "each: ., only: [{at: kind", "only: [{at: kind", "only needs each"},
		"a code of any kind":              {coded, "'^c-[a-z]+$'", "'c-'", "a code needs a whole pattern"},
		"a code from an unsafe page":      {coded, "https://example.org/code", "http://example.org/code", "a code needs"},
		"nothing to say about a late one": {coded, "late: Too old., ", "", "late"},
		"another kind of thing to take":   {coded, "format: code", "format: picture", "format must be"},
		"people without a name":           {coded, "each: ., name: name, owner", "each: ., owner", "people needs"},
		"people of nobody":                {coded, ", owner: [{at: id, is: 1}]", "", "people needs"},
		"a copy that nobody can check":    {copier, "{calls: [add], done: [{at: copied, exists: true}]}", "{calls: [add]}", "needs calls and done"},
		"a direction that adds":           {copier, "direct: direct", "direct: add", "must be a patch call"},
		"servers by a change":             {copier, "servers: items", "servers: add", `"add" must have effect none`},
		"nothing every hour":              {copier, "  hourly: [add]\n", "", "hourly"},
		"items next to a body":            {copier, `items: [{key: reads, value: "{reads}"}]`, `body: {a: 1}, items: [{key: reads, value: "{reads}"}]`, "not with a body"},
	} {
		if !strings.Contains(tt.pack, tt.old) {
			t.Fatalf("%s: the pack has no %q", name, tt.old)
		}
		if _, err := pack.Parse([]byte(strings.Replace(tt.pack, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", name, err, tt.want)
		}
	}
}
