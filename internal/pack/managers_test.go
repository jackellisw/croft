package pack_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/pack"
)

// This app gets something from another one, before and after they are connected.
const giver = `  sync: {post: "/links/{id}/sync", effect: change, why: Fetches the links again.}
  forget: {post: /forget, effect: change, why: Forgets a link.}
  tune: {patch: /status, effect: change, why: Changes a setting.}
first:
  - {call: tune, what: a category, list: status, each: ., same: [{at: name, is: a}], with: other, when: early}
  - {call: sync, what: the links, list: items, each: ., of: [{at: url, is: b}], same: [{at: synced, exists: true}], with: other, when: last}
  - {call: add, what: a link, list: items, each: ., same: [{at: url, is: b}], with: other, undo: forget, says: 'version \d'}
`

func TestParseFirstWithAnotherApp(t *testing.T) {
	whole := strings.Replace(good, "checks:\n", giver+"checks:\n", 1)
	if _, err := pack.Parse([]byte(whole)); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ name, old, new, want string }{
		{"a place that Croft doesn't know", "when: early", "when: soon", "when must be early or last"},
		{"a place without another app", "with: other, when: early", "when: early", "when must be early or last, and needs with"},
		{"a call about an entry that nobody finds", "of: [{at: url, is: b}], ", "", "of goes with a post call that has a placeholder"},
		{"an entry for a call that needs none", "same: [{at: name, is: a}]", "same: [{at: name, is: a}], of: [{at: name, is: a}]", "of goes with a post call that has a placeholder"},
		{"words that Croft can't look for", `version \d`, `version (`, "says must be a pattern"},
		{"words without a way back", "undo: forget, says", "undo: remove, says", "says must be a pattern, and needs an undo with a post call"},
		{"a way back that needs a number", "forget: {post: /forget,", `forget: {post: "/forget/{id}",`, "undo must be a delete call with one placeholder, or a post call without"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(whole, tt.old) {
				t.Fatalf("the good pack doesn't contain %q", tt.old)
			}
			if _, err := pack.Parse([]byte(strings.Replace(whole, tt.old, tt.new, 1))); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one containing %q", err, tt.want)
			}
		})
	}
}

func TestParseLoginOfAnotherApp(t *testing.T) {
	const account = `{ask: login, call: add-login, list: items, each: ., same: [{at: name, is: "{login.name}"}], undo: remove, ours: [{at: made, is: croft}]}`
	with := func(change string) error {
		_, err := pack.Parse([]byte(strings.Replace(good, account, change, 1)))
		return err
	}
	for name, text := range map[string]string{
		"for another app": `{ask: login, through: other, call: add-login, list: items, each: ., same: [{at: name, is: a}]}`,
		"with a new key":  `{ask: login, call: add-login, list: items, each: ., same: [{at: name, is: a}], refuses: {call: items}, new_key: true}`,
	} {
		if err := with(text); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for text, want := range map[string]string{
		`{ask: login, through: other, call: add-login, list: items, each: ., same: [{at: name, is: a}], refuses: {call: items}}`: "a login for another app has no refuses",
		`{ask: login, call: add-login, list: items, each: ., same: [{at: name, is: a}], new_key: true}`:                          "new_key is for a login with refuses",
	} {
		if err := with(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}

// Croft connects an app that can't keep new downloads away from a client only if
// the pack says so, because the plan has to say it too.
func TestParseNoHold(t *testing.T) {
	with := func(link string) error {
		_, err := pack.Parse([]byte(strings.Replace(good, "connect:\n", "links: ["+link+"]\nconnect:\n", 1)))
		return err
	}
	if err := with("{job: download-client, call: items, each: ., name: name, url: url, no_hold: true}"); err != nil && strings.Contains(err.Error(), "hold") {
		t.Error(err)
	}
	if err := with("{job: film-manager, call: items, each: ., name: name, url: url, no_hold: true}"); err == nil || !strings.Contains(err.Error(), "no_hold is only for a download client") {
		t.Errorf("got %v", err)
	}
}
