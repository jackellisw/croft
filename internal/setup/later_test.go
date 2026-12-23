package setup_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// The copier copies between players. A new player has no key before somebody has
// set it up, so the two can't be connected while Croft builds the stack.
var copier = made("copier", "helper", run("copier", "  any_user: true\n  ports: {web: 8000}\n  folders: {config: /config}\n")+
	"needs:\n  - {job: media-server, many: true}\n"+strings.Replace(api, "calls: {info: {get: /info, effect: none}}", `calls:
  info: {get: /info, effect: none}
  servers: {get: /servers, effect: none, blank: true}
  people: {post: /people, body: {url: "http://{peer.host}:{peer.port}", token: "{peer.key}"}, effect: none}
  add: {post: /servers, body: {url: "http://{peer.host}:{peer.port}", token: "{peer.key}", user: "{found id}"}, effect: change, why: Adds a player.}
  remove: {delete: "/servers/{id}", effect: change, why: Removes a player.}`, 1)+`links:
  - {job: media-server, call: servers, each: ., name: name, url: url, key: token}
connect:
  playing: {call: add, undo: remove, later: true, look: {call: people, each: ., only: [{at: admin, is: true}]}}
`)

func TestConnectLater(t *testing.T) {
	all := packs(t)
	for _, text := range []string{copier, strings.Replace(player, "job: media-server\n", "job: media-server\noffers: [playing]\n", 1)} {
		p, err := pack.Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if p.ID == "player" {
			for i := range all {
				if all[i].ID == p.ID {
					all[i] = p
				}
			}
			continue
		}
		all = append(all, p)
	}
	s, err := setup.Read([]byte(wanted("player, copier", "")), all)
	if err != nil {
		t.Fatal(err)
	}
	work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range work.Steps {
		if step.Entry != nil {
			t.Errorf("Croft would do this before the player has a key: %s", step.Say())
		}
	}
	steps, err := s.Later()
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Do != engine.Add || steps[0].Container != "croft-copier" {
		t.Fatalf("later: %+v", steps)
	}
	e := steps[0].Entry
	if got := string(e.Body); got != `{"token":"{peer.key}","url":"http://player:8096","user":"{found id}"}` {
		t.Errorf("Croft would send %s", got)
	}
	want := &engine.Look{Post: "/people", Body: []byte(`{"token":"{peer.key}","url":"http://player:8096"}`), Each: ".", Only: []pack.Test{{At: "admin", Is: true}}}
	if !reflect.DeepEqual(e.Look, want) || e.KeyOf != "croft-player" || !e.Blank || e.Delete != "/servers/{id}" {
		t.Errorf("got %+v, which looks with %+v", e, e.Look)
	}
	// The plan says all that Croft sends, and that the first call only looks.
	if got := steps[0].Command(); !strings.Contains(got, "POST /people to container croft-copier") || !strings.Contains(got, "This changes nothing.") || !strings.Contains(got, "POST /servers") {
		t.Errorf("the plan says %q", got)
	}
}
