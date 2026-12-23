package engine

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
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
	// Without Enter, Croft can't see whose login is there, and leaves it alone.
	Enter  Request `json:"enter,omitzero"`
	Header string  `json:"header"`
	As     string  `json:"as,omitempty"`
	Taken  int     `json:"taken"`
	// Now is what the app's answer to List passes once it has a login with the
	// person's name, if the entry's Same can't tell.
	Now []pack.Test `json:"now,omitempty"`
	// AsHeader takes the place of Header for As.
	AsHeader string `json:"as_header,omitempty"`
	// Closed means that the app shuts strangers out of the entry's List once it has a login.
	Closed bool `json:"closed,omitempty"`
	// FirstPage is where a closed app sends everybody while it has no login.
	FirstPage string `json:"first_page,omitempty"`
	// Token is where the answer has the token that takes the place of the key in
	// Value, and Leave the call that makes the token worthless.
	Token string `json:"token,omitempty"`
	// Cookie is the name of the cookie that holds it, in place of Token.
	Cookie string   `json:"cookie,omitempty"`
	Value  string   `json:"value"`
	Leave  *Request `json:"leave,omitempty"`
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
	// Page means that the page of the app makes this call. See page.go.
	Page bool `json:"page,omitempty"`
	// Form sends the body as a web form.
	Form bool `json:"form,omitempty"`
}

func (r Request) String() string {
	say := r.Method + " " + r.Path
	if len(r.Body) > 0 {
		say += ", with " + string(r.Body)
	}
	return say
}

// A NewKey is how Croft makes a key and finds it in the app's list of them.
// Without List, the key is only in the answer to Make.
type NewKey struct {
	Make Request     `json:"make"`
	List string      `json:"list,omitempty"`
	Each string      `json:"each,omitempty"`
	Same []pack.Test `json:"same,omitempty"`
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

// FindNow looks for a login with the person's own name in the app's answer to List.
func (e Entry) FindNow(answer any) (any, error) {
	if len(e.Login.Now) > 0 {
		return e.find(answer, e.Login.Now)
	}
	return e.Find(answer)
}

// Over returns the app's answer to List, with the fields of body in their places.
func Over(answer any, body []byte) ([]byte, error) {
	all, ok := answer.(map[string]any)
	if !ok {
		return nil, errNotUnderstood
	}
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	all = maps.Clone(all)
	maps.Copy(all, fields)
	return json.Marshal(all)
}

func (l Login) say(e Entry) string {
	if l.Key != nil {
		return fmt.Sprintf("Make your login in %s as soon as it answers, and a key for Croft.", e.App)
	}
	if l.Enter.Path == "" {
		return fmt.Sprintf("Set your login in %s as soon as it answers.", e.App)
	}
	return fmt.Sprintf("Make your login in %s as soon as it answers.", e.App)
}

func (l Login) command(e Entry, container string) string {
	calls := []string{}
	for _, r := range slices.Concat(l.Before, []Request{e.Call()}, l.Then) {
		calls = append(calls, r.String())
	}
	if l.Key != nil {
		calls = append(calls, l.Enter.String(), l.Key.Make.String())
	}
	if l.Leave != nil {
		calls = append(calls, l.Leave.String())
	}
	say := "To container " + container + ":\n   " + strings.Join(calls, "\n   ")
	if e.Method() == http.MethodPut {
		say += "\n   This sends back everything that GET " + e.List + " gives, with only these fields changed."
	}
	if e.KeyOf != "" {
		return say + "\n   Croft fills in the key from the settings of container " + e.KeyOf + ". If somebody else made a login first, Croft leaves that alone."
	}
	say += "\n   Croft fills in the password that you typed. It doesn't show it, or keep it in its history. If somebody else made a login first, Croft leaves that alone."
	if l.Key != nil {
		say += " The new key goes with Croft's other keys."
	}
	return say
}
