package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

const moving = `moves:
  files: [app.json, data/app.db]
  to: /config
  version: {call: status, at: version}
  folders: [{call: status, paths: keeps, shared: true}]
  joins:
    - {call: items, each: ., name: name, url: address, own: mine, save: {call: save}}
    - {call: items, each: ., only: [{at: "on", is: true}], name: name, host: host, port: port}
  welcome: {call: items, each: ., add: welcome}
`

const movingCalls = `calls:
  save: {put: "/items/{id}", effect: change, why: Changes it.}
  welcome: {post: /names, form: true, body: {value: "{names}"}, effect: change, why: Answers to one more name.}
`

func TestParseMoves(t *testing.T) {
	text := strings.Replace(good, "calls:\n", movingCalls, 1) + moving
	p, err := pack.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if p.Moves == nil || len(p.Moves.Joins) != 2 || p.Moves.Joins[0].Own != "mine" || !p.Moves.Folders[0].Shared {
		t.Errorf("moves is %+v", p.Moves)
	}
	for _, tt := range []struct{ old, new, want string }{
		{"files: [app.json, data/app.db]", "files: []", "moves.files is empty"},
		{"files: [app.json, data/app.db]", "files: [../app.json]", "must be a path inside the settings folder"},
		{"to: /config", "to: /elsewhere", "moves.to must be a folder in run.folders"},
		{"version: {call: status, at: version}", "version: {call: nothing, at: version}", `no call named "nothing"`},
		{"version: {call: status, at: version}", "version: {call: status}", "moves.version: at is missing"},
		{"paths: keeps, ", "", "moves.folders[0]: paths is missing"},
		{"url: address, own", "url: address, host: host, port: port, own", "moves.joins[0]: set host and port, or url"},
		{"own: mine, save: {call: save}", "own: mine", "own needs save"},
		{"save: {call: save}", "save: {call: items}", `"items" must have effect change`},
		{"add: welcome", "add: save", "moves.welcome needs each"},
		{`body: {value: "{names}"}`, "body: {value: x}", "moves.welcome needs each"},
		{"api:\n", "apis:\n", "apis"},
	} {
		if !strings.Contains(text, tt.old) {
			t.Fatalf("the pack has no %q", tt.old)
		}
		_, err := pack.Parse([]byte(strings.Replace(text, tt.old, tt.new, 1)))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("with %q instead of %q, the error is %v, want %q", tt.new, tt.old, err, tt.want)
		}
	}
}
