package setup_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// The copier copies between players. A new player has no key before it has a login.
var copier = made("copier", "helper", run("copier", "  any_user: true\n  ports: {web: 8000}\n  folders: {config: /config}\n")+
	"needs:\n  - {job: media-server, many: true}\n"+strings.Replace(api, "calls: {info: {get: /info, effect: none}}", `calls:
  info: {get: /info, effect: none}
  servers: {get: /servers, effect: none, blank: true}
  people: {post: /people, body: {url: "http://{peer.host}:{peer.port}", token: "{peer.key}"}, effect: none}
  add: {post: /servers, body: {url: "http://{peer.host}:{peer.port}", token: "{peer.key}", user: "{found id}"}, effect: change, why: Adds a player.}
  remove: {delete: "/servers/{id}", effect: change, why: Removes a player.}`, 1)+`links:
  - {job: media-server, call: servers, each: ., name: name, url: url, key: token}
connect:
  player: {call: add, undo: remove, look: {call: people, each: ., only: [{at: admin, is: true}]}}
`)

// Croft connects the two if it makes the player's login, and right after that.
// Otherwise it leaves that to the person.
func TestConnectAfterTheLogin(t *testing.T) {
	p, err := pack.Parse([]byte(copier))
	if err != nil {
		t.Fatal(err)
	}
	all := append(claimable(t), p)
	connects := func(typed map[string]string) (steps []engine.Step) {
		s, err := setup.Read([]byte(wanted("player, copier", "")), all)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Take(typed, nil); err != nil {
			t.Fatal(err)
		}
		work, err := s.Work(nil, empty())
		if err != nil {
			t.Fatal(err)
		}
		login := false
		for _, step := range work.Steps {
			if step.Entry != nil && step.Container == "croft-copier" {
				steps = append(steps, step)
				if !login {
					t.Errorf("Croft would do this before the player has a key: %s", step.Say())
				}
			}
			login = login || step.Entry != nil && step.Entry.Login != nil
		}
		return steps
	}
	if steps := connects(nil); len(steps) != 0 {
		t.Errorf("without a login: %+v", steps)
	}
	steps := connects(owner())
	if len(steps) != 1 || steps[0].Do != engine.Add || steps[0].Container != "croft-copier" {
		t.Fatalf("with one: %+v", steps)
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
