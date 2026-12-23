package engine

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// The actions for trying another media server. See docs/decisions/0046-try-another-media-server.md.
const (
	// Send makes the calls of a Round.
	Send Action = "send"
	// TryFilm reads the start of a film through a media server, and stops the plan
	// if that doesn't work.
	TryFilm Action = "try film"
	// Wipe deletes the settings of an app that is gone. Nothing brings them back.
	Wipe Action = "wipe"
)

// A FilmTest names the app that has to play a film.
type FilmTest struct {
	App string `json:"app"`
}

// A Round is one or more calls to an app, such as those that make it copy watch
// history. It can go again from the start at any time.
type Round struct {
	App  string `json:"app"`
	Text string `json:"text"`
	// Send are the calls. If one is about an entry of the app, List and Each say
	// where that is, Same finds it, and About names it.
	Send  []Request   `json:"send,omitempty"`
	List  string      `json:"list,omitempty"`
	Each  string      `json:"each,omitempty"`
	Same  []pack.Test `json:"same,omitempty"`
	About string      `json:"about,omitempty"`
	// Others is what every other entry has to pass before Croft sends anything,
	// and Name the field that names one.
	Others []pack.Test `json:"others,omitempty"`
	Name   string      `json:"name,omitempty"`
	// Done is what the entry passes afterwards. If it does before, Croft sends
	// nothing but Then, which comes last. Long means that this can take a while.
	Done []pack.Test `json:"done,omitempty"`
	Then []Request   `json:"then,omitempty"`
	Long bool        `json:"long,omitempty"`
	// Late is what to say if the app has no key of its own by now.
	Late string `json:"late,omitempty"`
}

// Entry finds the entry that the round is about.
func (r Round) Entry(answer any) (any, error) {
	item, err := Entry{Each: r.Each}.find(answer, r.Same)
	if err == nil && item == nil {
		err = fmt.Errorf("%s has nothing for %s", r.App, r.About)
	}
	return item, err
}

// Finished reports whether the entry is as it has to be afterwards.
func (r Round) Finished(item any) bool { return len(r.Done) > 0 && all(r.Done, item) == yes }

// Safe returns an error if another entry isn't as the round needs it. It isn't
// safe either if the app's answer doesn't say.
func (r Round) Safe(answer any) error {
	if len(r.Others) == 0 {
		return nil
	}
	items, ok := list(answer, r.Each)
	if !ok {
		return errNotUnderstood
	}
	for _, item := range items {
		if all(r.Same, item) != yes && all(r.Others, item) != yes {
			name, _ := lookup(item, r.Name)
			return fmt.Errorf("%s may also write to %.40q, so Croft doesn't start a copy", r.App, fmt.Sprint(name))
		}
	}
	return nil
}

// On fills in the path of a call from the entry.
func (r Request) On(item any) (Request, error) {
	path, err := fillPath(r.Path, item)
	r.Path = path
	return r, err
}

// WithKey fills in the app's own key, for an app that wants it in the path.
func (r Request) WithKey(key string) (Request, error) {
	if !strings.Contains(r.Path, ownKey) {
		return r, nil
	}
	if key == "" {
		return r, errors.New("croft can't read the key of the app")
	}
	r.Path = strings.ReplaceAll(r.Path, ownKey, url.PathEscape(key))
	return r, nil
}

func (r Round) command(container string) string {
	if len(r.Send) == 0 {
		return "Croft looks for the key of container " + container + ". This changes nothing."
	}
	lines := []string{}
	if len(r.Done) > 0 {
		lines = append(lines, "GET "+r.List+". If it is like this already, Croft skips "+calls(len(r.Send))+".")
	}
	for _, call := range slices.Concat(r.Send, r.Then) {
		lines = append(lines, call.String())
	}
	say := "To container " + container + ":\n   " + strings.Join(lines, "\n   ")
	if slices.ContainsFunc(r.Send, func(call Request) bool { return strings.Contains(call.Path, ownKey) }) {
		say += "\n   Croft fills in the key from the app's own settings."
	}
	if len(r.Others) > 0 {
		say += "\n   Croft looks first whether " + r.App + " writes to any other server, and stops if it does."
	}
	return say
}

func calls(n int) string {
	if n == 1 {
		return "the next call"
	}
	return fmt.Sprintf("the next %d calls", n)
}

func (f FilmTest) say() string { return "Check that " + f.App + " plays a film." }

func (f FilmTest) command(container string) string {
	return "Croft reads about 1 MB of a film through container " + container + ". A paid provider counts that."
}
