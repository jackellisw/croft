package engine

import (
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// ShareQuality lets one app give its quality profiles to another.
const ShareQuality Action = "share"

// MostSyncs is how often Croft asks an app to send the same thing. The first time
// can fail for reasons that are gone the second time.
const MostSyncs = 3

// A Sharing says how an app gives its quality profiles to another one. It goes
// with an Entry, which says how to find that one in the app's list. Like an Entry,
// it never holds a key or a password. See docs/decisions/0049-quality.md.
type Sharing struct {
	// Login has the calls that sign in and out again.
	Login Login `json:"login"`
	// From is where the profiles come from.
	From Among `json:"from"`
	// Before is a setting that has to be right before Add adds the other app.
	Before *Before `json:"before,omitempty"`
	Add    Request `json:"add"`
	// State says how far each of Parts is. Busy, Failed and Done read that.
	State  Among         `json:"state"`
	Busy   pack.Test     `json:"busy"`
	Failed pack.Test     `json:"failed"`
	Done   pack.Test     `json:"done"`
	Parts  []SharingPart `json:"parts"`
	// Has is where the other app lists its profiles, and Name what one is called.
	Has  Among  `json:"has"`
	Name string `json:"name"`
	// Profiles are the ones that it gets, and Chosen the one that the person picked.
	Profiles []string `json:"profiles"`
	Chosen   string   `json:"chosen"`
	// Waits finds how long the other app waits before it downloads anything, at the
	// paths in Zero.
	Waits *Among   `json:"waits,omitempty"`
	Zero  []string `json:"zero,omitempty"`
}

// Among is a list in an app's answer, and the entries that count.
type Among struct {
	Path string      `json:"path"`
	Each string      `json:"each"`
	Only []pack.Test `json:"only,omitempty"`
}

// Find returns the first entry that counts, or nil if there is none.
func (p Among) Find(answer any) (any, error) { return Entry{Each: p.Each}.find(answer, p.Only) }

// Before is a setting that has to pass Must. Save changes only that one, with the
// values of the others from the answer to Read.
type Before struct {
	Read Request   `json:"read"`
	Must pack.Test `json:"must"`
	Save Request   `json:"save"`
}

// Right reports whether the setting is as it has to be.
func (b Before) Right(answer any) (bool, error) {
	switch test(&b.Must, answer) {
	case yes:
		return true, nil
	case no:
		return false, nil
	default:
		return false, errNotUnderstood
	}
}

// A SharingPart is one of the things that the other app gets.
type SharingPart struct {
	What string `json:"what"`
	// At is where the entry from State has it, and New tells that nobody has
	// chosen anything for it.
	At   string    `json:"at"`
	New  pack.Test `json:"new"`
	Save Request   `json:"save"`
	Sync Request   `json:"sync"`
}

// A Progress is how far a part is.
type Progress struct{ New, Busy, Failed, Done bool }

// Progress finds the app with this number in the answer to State, and says how far
// a part is.
func (s Sharing) Progress(answer any, id string, part SharingPart) (Progress, error) {
	in := s.State
	in.Only = append(slices.Clone(in.Only), pack.Test{At: "id", Is: id})
	item, err := in.Find(answer)
	if err != nil {
		return Progress{}, err
	}
	about, ok := lookup(item, part.At)
	if !ok || test(&part.New, about) == missing {
		return Progress{}, errNotUnderstood
	}
	is := func(t pack.Test) bool { return test(&t, about) == yes }
	return Progress{New: is(part.New), Busy: is(s.Busy), Failed: is(s.Failed), Done: is(s.Done)}, nil
}

// Lacks returns the first of these profiles that isn't in the other app's list.
func (s Sharing) Lacks(answer any, profiles []string) (string, error) {
	items, ok := list(answer, s.Has.Each)
	if !ok {
		return "", errNotUnderstood
	}
	for _, name := range profiles {
		if !slices.ContainsFunc(items, func(item any) bool { return textAt(item, s.Name) == name }) {
			return name, nil
		}
	}
	return "", nil
}

// Delay is how long the other app waits before it downloads anything, or "" if it doesn't.
func (s Sharing) Delay(answer any) (string, error) {
	item, err := s.Waits.Find(answer)
	if err != nil || item == nil {
		return "", err
	}
	for _, at := range s.Zero {
		value, ok := lookup(item, at)
		if !ok {
			return "", errNotUnderstood
		}
		if text := fmt.Sprint(value); text != "0" {
			return clean(text), nil
		}
	}
	return "", nil
}

// IDOf is the number that an app gave an entry.
func IDOf(item any) (string, error) {
	if id := textAt(item, "id"); id != "" {
		return id, nil
	}
	return "", errNotUnderstood
}

// For fills in the number of an entry in the path of a call.
func (r Request) For(id string) Request {
	r.Path = strings.ReplaceAll(r.Path, "{id}", url.PathEscape(id))
	return r
}

func (s Sharing) say(e Entry) string {
	return fmt.Sprintf("Let %s give %s its quality profiles, once both answer.", e.App, e.What)
}

func (s Sharing) command(e Entry, container string) string {
	calls := []Request{s.Login.Enter}
	if b := s.Before; b != nil {
		calls = append(calls, b.Read, b.Save)
	}
	calls = append(calls, s.Add)
	for _, p := range s.Parts {
		calls = append(calls, p.Save, p.Sync)
	}
	if s.Login.Leave != nil {
		calls = append(calls, *s.Login.Leave)
	}
	say := "To container " + container + ":"
	for _, r := range calls {
		say += "\n   " + r.String()
	}
	say += fmt.Sprintf("\n   Croft sends these the way that the pages of %[1]s do, and what is in braces comes from what %[1]s answers.", e.App)
	say += fmt.Sprintf(" Croft skips what is there already, so what %s has for an app that it knows stays.", e.App)
	say += fmt.Sprintf(" It asks for the same thing at most %d times, and then reads the profiles in container %s.", MostSyncs, e.KeyOf)
	return say + fmt.Sprintf(" Croft fills in the password that you typed, and the key from the settings of container %s. It doesn't show them, or keep them in its history.", e.KeyOf)
}
