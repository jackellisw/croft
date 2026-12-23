package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// Seek makes an app search for a download of one item again.
const Seek Action = "search"

// A Search is one new search in an app. It names the item by the app's own
// number, because a title is only text from other people.
type Search struct {
	App string `json:"app"`
	// Item is what a person calls it, and Text what Croft asks.
	Item string `json:"item"`
	Text string `json:"text"`
	// Read is the call that gives the item. Its answer passes every test in Same
	// as long as the number still means the same item.
	Read string      `json:"read"`
	Same []pack.Test `json:"same"`
	// Path and Body are the call that starts the search.
	Path string `json:"path"`
	Body any    `json:"body"`
	// Took is true for an answer that says that the app will search. Refusal
	// finds the reason in an answer that doesn't.
	Took    pack.Test `json:"took"`
	Refusal string    `json:"refusal,omitempty"`
}

func (s Search) command(container string) string {
	return fmt.Sprintf("%s %s to container %s, with %s. Croft sends this once.", http.MethodPost, s.Path, container, raw(s.Body))
}

// Still reports whether the answer to Read is the item that the person saw.
func (s Search) Still(answer any) bool {
	return !slices.ContainsFunc(s.Same, func(t pack.Test) bool { return test(&t, answer) != yes })
}

// Accepted reports whether the app says that it will search. If it doesn't, why
// is the reason that it gave, if any.
func (s Search) Accepted(answer any) (ok bool, why string) {
	return test(&s.Took, answer) == yes, clean(textAt(answer, s.Refusal))
}

// ownNumber is what an app's number for an item can look like. It becomes a
// part of an address, and of a path into an answer.
var ownNumber = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// searchFor names the item for SearchFor. It is empty if a new search can't
// help an item that stopped here.
func (a app) searchFor(how *pack.Follow, entry any, s standing) string {
	if how.Search == nil || !s.Search {
		return ""
	}
	id := first(entry, how.Search.ID)
	if !ownNumber.MatchString(id) {
		return ""
	}
	return a.container.Name + "/" + id
}

// SearchFor describes a new search for one item, as a Journey names it. It
// looks the item up by its number, and refuses if a search can't help it now.
func SearchFor(ctx context.Context, cfg Config, of string) (Step, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Step{}, err
	}
	name, id, _ := strings.Cut(of, "/")
	i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == name && a.searches() != nil })
	if i < 0 || !ownNumber.MatchString(id) {
		return Step{}, Refusal("Croft knows no app here that can search for that")
	}
	for _, a := range p.apps {
		if a.pack.API != nil {
			p.clients[a.container.Name] = p.newClient(a) // Its queue can name another app.
		}
	}
	a := p.apps[i]
	if !a.container.State.Running {
		return Step{}, Refusal(a.name + " isn't running")
	}
	how := a.searches()
	about := map[string]any{"id": id}
	entry, failed := p.clients[name].askAbout(ctx, a.pack.Calls[how.Search.One], about)
	switch {
	case failed != nil && failed.status == http.StatusNotFound:
		return Step{}, Refusal(a.name + " doesn't have it any more")
	case failed != nil:
		return Step{}, Refusal(strings.TrimSuffix(p.clients[name].noList(failed).say, "."))
	}
	f := read(entry, how)
	if len(f.names) == 0 || first(entry, how.Search.ID) != id {
		return Step{}, Refusal("Croft doesn't understand an answer from " + a.name)
	}
	t := tracer{planner: p, kind: how.Kind, found: map[string][]item{name: {f}}, silent: map[string]*answer{}}
	label := t.label(f)
	hops := t.hide(t.through(ctx, a, f, label))
	if err := ctx.Err(); err != nil {
		return Step{}, err // The calls it cut short would look like faults.
	}
	if last := hops[len(hops)-1]; last.search != of {
		return Step{}, Refusal(last.Say + " Croft doesn't search again now")
	}
	return a.seek(how, entry, id, label)
}

// searches returns how the app can search for one item again, or nil.
func (a app) searches() *pack.Follow {
	for i := range a.pack.Follow {
		if a.pack.Follow[i].Search != nil {
			return &a.pack.Follow[i]
		}
	}
	return nil
}

func (a app) seek(how *pack.Follow, entry any, id, label string) (Step, error) {
	about := map[string]any{"id": id}
	read, err := fillPath(a.pack.Calls[how.Search.One].Get, about)
	if err != nil {
		return Step{}, err
	}
	number, _ := lookup(entry, how.Search.ID)
	call := a.pack.Calls[how.Search.Call]
	path, err := fillPath(call.Post, about)
	if err != nil {
		return Step{}, err
	}
	body := replaceIn(call.Body, func(text string) any {
		if text == "{id}" {
			return number // It stays a number if it is one.
		}
		return text
	})
	took := *how.Search.Took
	took.At = fill(took.At, about)
	step := a.step(Seek)
	step.Search = &Search{
		App: a.name, Item: label, Text: how.Search.Say, Read: read, Same: same(how, entry),
		Path: path, Body: body, Took: took, Refusal: fill(how.Search.Refusal, about),
	}
	return step, nil
}

// same tells an item from another one that got the same number later. The
// numbers in the catalogues do that. Only plain paths fit in a test.
func same(how *pack.Follow, entry any) []pack.Test {
	at := []string{how.Search.ID}
	for _, catalogue := range slices.Sorted(maps.Keys(how.IDs)) {
		at = append(at, how.IDs[catalogue].At)
	}
	var tests []pack.Test
	for _, path := range at {
		switch value, _ := lookup(entry, path); value := value.(type) {
		case string, json.Number:
			tests = append(tests, pack.Test{At: path, Is: value})
		}
	}
	return tests
}
