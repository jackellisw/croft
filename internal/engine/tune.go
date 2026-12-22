package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// Tune changes one value in an app's own settings, through the app's own API.
const Tune Action = "tune"

// A Tuning is one value in an app's own settings, such as how far ahead it reads.
type Tuning struct {
	App string `json:"app"`
	// Entry names the one that has the value, such as a library. It is empty if
	// the value is for the whole app.
	Entry string `json:"entry,omitempty"`
	// Name is what the setting is called in a sentence.
	Name string `json:"name"`
	// Read is the call that lists the settings. Each is where the entries are in
	// its answer, and Same finds the right one.
	Read string     `json:"read"`
	Each string     `json:"each,omitempty"`
	Same *pack.Test `json:"same,omitempty"`
	// At is where the value is in the answer, or in the entry.
	At string `json:"at"`
	// From and To are the values as the app has them, and Was and Will in words.
	From json.RawMessage `json:"old"`
	To   json.RawMessage `json:"new"`
	Was  string          `json:"was"`
	Will string          `json:"will"`
	// Method, Path and Body are the call that changes it.
	Method string `json:"method"`
	Path   string `json:"path"`
	Body   any    `json:"body"`
	Form   bool   `json:"form,omitempty"`
	// New means that Croft has just built the app. It needs a while before it
	// answers, and a value that is there already is one that a person chose.
	New bool `json:"in_new_app,omitempty"`
}

func (t Tuning) say() string {
	what := t.Name
	if t.Entry != "" {
		what += " for " + t.Entry
	}
	return fmt.Sprintf("In %s, change the %s from %s to %s.", t.App, what, t.Was, t.Will)
}

func (t Tuning) command(container string) string {
	return fmt.Sprintf("%s %s to container %s, with %s changed to %s. Everything else goes back as it was.", t.Method, t.Path, container, t.At, t.To)
}

func (t Tuning) back() Tuning {
	t.From, t.To, t.Was, t.Will = t.To, t.From, t.Will, t.Was
	return t
}

// ErrOther means that a person has given a setting a value of their own.
var ErrOther = errors.New("somebody gave it another value")

// Edit makes the body that changes the value. answer is what the app just
// returned for Read, so everything else in there stays the same.
func (t Tuning) Edit(answer any) ([]byte, error) {
	entry, place, field, err := t.find(answer)
	if err != nil {
		return nil, err
	}
	switch now := raw(place[field]); {
	case bytes.Equal(now, t.To):
		return nil, ErrAlready
	case !bytes.Equal(now, t.From):
		return nil, fmt.Errorf("the %s of %s isn't %s any more: %w", t.Name, t.App, t.Was, ErrOther)
	}
	place[field] = t.To
	var bad error
	body := replaceIn(t.Body, func(text string) any {
		m := placeholder.FindStringSubmatch(text)
		if m == nil || m[0] != text {
			return text
		}
		from, at := entry, m[1]
		if rest, ok := strings.CutPrefix(at, "answer "); ok {
			from, at = answer, rest
		} else if rest, ok := strings.CutPrefix(at, "entry "); ok {
			at = rest
		} else if at == "value" {
			return t.To
		}
		value, ok := lookup(from, at)
		if !ok {
			bad = errNotUnderstood
		}
		return value
	})
	if bad != nil {
		return nil, bad
	}
	return json.Marshal(body)
}

// Done reports whether the answer to Read has the new value.
func (t Tuning) Done(answer any) bool {
	_, place, field, err := t.find(answer)
	return err == nil && bytes.Equal(raw(place[field]), t.To)
}

// find returns the entry with the value, and the part of it that holds the value.
func (t Tuning) find(answer any) (entry any, place map[string]any, field string, err error) {
	entry = answer
	if t.Same != nil {
		items, _ := list(answer, t.Each)
		i := slices.IndexFunc(items, func(item any) bool { return test(t.Same, item) == yes })
		if i < 0 {
			return nil, nil, "", fmt.Errorf("%s has no %s any more", t.App, t.Entry)
		}
		entry = items[i]
	}
	object, ok := entry.(map[string]any)
	if !ok {
		return nil, nil, "", errNotUnderstood
	}
	place, field, err = holder(object, t.At)
	return entry, place, field, err
}

// raw is a value the way that it goes over the wire. Two values are the same if
// these are.
func raw(value any) json.RawMessage {
	data, err := json.Marshal(value)
	if err != nil {
		return nil // Nothing in a pack or in an answer can cause this.
	}
	return data
}
