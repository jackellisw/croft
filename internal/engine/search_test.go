package engine_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

const (
	fourth       = `{"key":4,"number":4,"title":"Fourth & Läst","year":2004,"wanted":true}`
	fourthFailed = `[{"of":4,"state":"failed"}]`
)

// The page offers a search only where one can help.
func TestTraceOffersASearch(t *testing.T) {
	for _, tt := range []struct {
		name, title, queue, want string
	}{
		{"nothing found", "fourth last", `[]`, "keeping/4"},
		{"its download failed", "fourth last", fourthFailed, "keeping/4"},
		{"it is downloading", "fourth last", `[{"of":4,"state":"moving"}]`, ""},
		{"its download is stuck", "fourth last", `[{"of":4,"state":"stuck"}]`, ""},
		{"nobody looks for it", "fifth", `[]`, ""},
		{"it waits for a yes", "third film", `[]`, ""},
		{"it is here", "odd film", `[]`, ""},
		{"nobody has it", "no such film", `[]`, ""},
	} {
		c := newChain()
		c.keeper.answers["/queue"] = tt.queue
		if got := c.trace(t, tt.title).Search; got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestSearchFor(t *testing.T) {
	for _, tt := range []struct {
		name, of string
		fault    func(*chain)
		// refusal is empty if there is something to do.
		refusal string
	}{
		{name: "nothing found", of: "keeping/4"},
		{name: "its download failed", of: "keeping/4", fault: func(c *chain) { c.keeper.answers["/queue"] = fourthFailed }},
		{name: "it downloads by now", of: "keeping/4", fault: func(c *chain) { c.keeper.answers["/queue"] = `[{"of":4,"state":"moving"}]` },
			refusal: "Fourth & Läst (2004) is downloading now. Croft doesn't search again now"},
		{name: "nobody wants it any more", of: "keeping/4", fault: func(c *chain) {
			c.keeper.answers["/films/4"] = strings.Replace(fourth, "true", "false", 1)
		}, refusal: "Keeper isn't looking for Fourth & Läst (2004)."},
		{name: "it is here by now", of: "keeping/4", fault: func(c *chain) {
			c.keeper.answers["/films/4"] = strings.Replace(fourth, "{", `{"file":{"path":"/library/b.mkv"},`, 1)
		}, refusal: "Its file is on disk. Croft doesn't search again now"},
		{name: "it is gone", of: "keeping/4", fault: func(c *chain) { delete(c.keeper.answers, "/films/4") }, refusal: "Keeper doesn't have it any more"},
		{name: "another film answers", of: "keeping/4", fault: func(c *chain) { c.keeper.answers["/films/4"] = strings.Replace(fourth, `"key":4`, `"key":5`, 1) },
			refusal: "doesn't understand an answer from Keeper"},
		{name: "the app is broken", of: "keeping/4", fault: func(c *chain) { c.keeper.faulty = "/films/4" }, refusal: "Keeper"},
		{name: "the app stopped", of: "keeping/4", fault: func(c *chain) { c.player.containers[3]["State"] = map[string]any{"ExitCode": 1} }, refusal: "Keeper isn't running"},
		{name: "no key", of: "keeping/4", fault: func(c *chain) { c.keeper.key = "" }, refusal: "Croft needs a key for Keeper"},
		{name: "an app that finds nothing", of: "films/4", refusal: "knows no app here"},
		{name: "no such app", of: "elsewhere/4", refusal: "knows no app here"},
		{name: "no item", of: "keeping", refusal: "knows no app here"},
		{name: "a number that is a path", of: "keeping/../queue", refusal: "knows no app here"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := newChain()
			c.keeper.answers["/films/4"] = fourth
			if tt.fault != nil {
				tt.fault(c)
			}
			step, err := engine.SearchFor(t.Context(), c.config(t), tt.of)
			for _, call := range slices.Concat(c.desk.calls, c.keeper.calls, c.player.calls) {
				if !strings.HasPrefix(call, "GET ") {
					t.Errorf("a plan sent %s", call)
				}
			}
			if tt.refusal != "" {
				if _, ok := errors.AsType[engine.Refusal](err); !ok || !strings.Contains(err.Error(), tt.refusal) {
					t.Errorf("got %v, want %q", err, tt.refusal)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			s := step.Search
			body, _ := json.Marshal(s.Body)
			if step.Do != engine.Seek || step.Container != "keeping" || step.Say() != "Ask Keeper to search again." || s.Item != "Fourth & Läst (2004)" || string(body) != `{"list":[4],"name":"Find"}` {
				t.Errorf("got %+v and %s", step, body)
			}
			if !strings.Contains(step.Command(), `POST /jobs to container keeping, with {"list":[4],"name":"Find"}`) {
				t.Errorf("the plan doesn't show what Croft sends: %s", step.Command())
			}
			if !s.Still(decode(t, fourth)) || s.Still(decode(t, strings.Replace(fourth, `"number":4`, `"number":9`, 1))) || s.Still(decode(t, `{}`)) {
				t.Error("Croft can't tell the film from another one with its number")
			}
			if ok, _ := s.Accepted(decode(t, `{"jobs":{"4":{"waits":true}}}`)); !ok {
				t.Error("the app took it")
			}
			if ok, why := s.Accepted(decode(t, `{"jobs":{"4":{"why":"Switched off"}}}`)); ok || why != "Switched off" {
				t.Errorf("the app refused it: %q", why)
			}
		})
	}
}

func decode(t *testing.T, text string) any {
	t.Helper()
	var doc any
	numbers := json.NewDecoder(strings.NewReader(text))
	numbers.UseNumber()
	if err := numbers.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	return doc
}
