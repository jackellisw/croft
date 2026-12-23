package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// A Login makes the first login of a new app. Until somebody does, anyone who can
// open the app's page can. It goes with an Entry, whose call makes the login and
// whose tests tell that the app is set up. See docs/decisions/0044-first-login.md.
type Login struct {
	// Before and Then are what the app wants before and after that call.
	Before []Request `json:"before,omitempty"`
	Then   []Request `json:"then,omitempty"`
	// Enter signs in with the login. Only the person's own gets in. As is what
	// goes in Header for that, and Taken the HTTP status of the entry's call if
	// there is a login already.
	Enter  Request `json:"enter"`
	Header string  `json:"header"`
	As     string  `json:"as,omitempty"`
	Taken  int     `json:"taken"`
	// Token is where the answer has the token that takes the place of the key in
	// Value, and Leave the call that makes the token worthless.
	Token string   `json:"token,omitempty"`
	Value string   `json:"value"`
	Leave *Request `json:"leave,omitempty"`
	// Key makes Croft's own key, if Croft can't read one.
	Key *NewKey `json:"key,omitempty"`
	// Else says what a person does if this doesn't work.
	Else string `json:"else,omitempty"`
}

// A Request is one call to an app. Its body can have placeholders for what the
// person typed.
type Request struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

func (r Request) String() string {
	say := r.Method + " " + r.Path
	if len(r.Body) > 0 {
		say += ", with " + string(r.Body)
	}
	return say
}

// A NewKey is how Croft makes a key and finds it in the app's list of them.
type NewKey struct {
	Make Request     `json:"make"`
	List string      `json:"list"`
	Each string      `json:"each"`
	Same []pack.Test `json:"same"`
	At   string      `json:"at"`
}

// Find returns the key from the app's list, or "" if it isn't there.
func (k NewKey) Find(answer any) (string, error) {
	item, err := Entry{Each: k.Each}.find(answer, k.Same)
	if err != nil || item == nil {
		return "", err
	}
	return TextAt(item, k.At)
}

// TextAt returns the text at a path in an app's answer.
func TextAt(answer any, at string) (string, error) {
	value, _ := lookup(answer, at)
	text, _ := value.(string)
	if text == "" {
		return "", errNotUnderstood
	}
	return text, nil
}

// A Choose is a call that changes nothing, and picks an entry from the answer:
// the first one that passes Same, or else the first of all.
type Choose struct {
	Post string          `json:"post"`
	Body json.RawMessage `json:"body"`
	Each string          `json:"each"`
	Same []pack.Test     `json:"same"`
}

// Pick returns the entry.
func (o Choose) Pick(answer any) (any, error) {
	items, ok := list(answer, o.Each)
	if !ok {
		return nil, errNotUnderstood
	}
	if len(items) == 0 {
		return nil, errors.New("there is nothing to choose from")
	}
	if i := slices.IndexFunc(items, func(item any) bool { return all(o.Same, item) == yes }); i >= 0 {
		return items[i], nil
	}
	return items[0], nil
}

var chosenText = regexp.MustCompile(`^\{chosen ([A-Za-z_.]+)\}$`)

// FillChosen puts values from the entry that Pick returned into a body.
func FillChosen(body []byte, chosen any) ([]byte, error) {
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	var bad error
	filled := replaceIn(decoded, func(text string) any {
		m := chosenText.FindStringSubmatch(text)
		if m == nil {
			return text
		}
		value, ok := lookup(chosen, m[1])
		if !ok {
			bad = errNotUnderstood
		}
		return value
	})
	if bad != nil {
		return nil, bad
	}
	return json.Marshal(filled)
}

func (l Login) say(e Entry) string {
	if l.Key != nil {
		return fmt.Sprintf("Make your login in %s as soon as it answers, and a key for Croft.", e.App)
	}
	return fmt.Sprintf("Make your login in %s as soon as it answers.", e.App)
}

func (l Login) command(e Entry, container string) string {
	calls := []string{}
	for _, r := range slices.Concat(l.Before, []Request{{Method: e.Method(), Path: e.Address(), Body: e.Body}}, l.Then) {
		calls = append(calls, r.String())
	}
	if l.Key != nil {
		calls = append(calls, l.Enter.String(), l.Key.Make.String())
	}
	if l.Leave != nil {
		calls = append(calls, l.Leave.String())
	}
	say := "To container " + container + ":\n   " + strings.Join(calls, "\n   ")
	say += "\n   Croft fills in the password that you typed. It doesn't show it, or keep it in its history. If somebody else made a login first, Croft leaves that alone."
	if l.Key != nil {
		say += " The new key goes with Croft's other keys."
	}
	return say
}
