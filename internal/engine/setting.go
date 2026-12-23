package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// Set changes one setting of an app through the app's own API.
const Set Action = "set"

// A Setting is one value in an app's settings for another app. It never holds
// a key. For a key, it only names the container that the key belongs to.
type Setting struct {
	App string `json:"app"`
	// Entry is the name that the app's own page shows for the other app.
	Entry string `json:"entry"`
	// Field is the setting's name in plain words.
	Field string `json:"field"`
	// Read is the call that lists the entries, and Each where they are in its answer.
	Read string `json:"read"`
	Each string `json:"each,omitempty"`
	// Save is the call that replaces an entry. It has one placeholder, and
	// Which is the entry's value for it.
	Save  string `json:"save"`
	Which string `json:"which"`
	// Query goes at the end of Save.
	Query map[string]string `json:"query,omitempty"`
	// Without names fields that the app returns but doesn't take back.
	Without []string `json:"without,omitempty"`
	// At is where the value is in the entry.
	At   string `json:"at"`
	From string `json:"old,omitempty"`
	To   string `json:"new,omitempty"`
	// KeyOf is the container whose key for other apps is the new value.
	KeyOf string `json:"key_of,omitempty"`
}

func (s Setting) say() string {
	if s.KeyOf != "" {
		return fmt.Sprintf("Copy the API key from the settings of container %s into %s's settings for %s.", s.KeyOf, s.App, clean(s.Entry))
	}
	return fmt.Sprintf("In %s's settings for %s, change the %s from %s to %s.", s.App, clean(s.Entry), s.Field, clean(s.From), clean(s.To))
}

func (s Setting) path() string {
	path, _ := fillPath(s.Save, map[string]any{s.placeholder(): s.Which})
	return withQuery(path, s.Query)
}

func (s Setting) placeholder() string {
	if found := placeholder.FindStringSubmatch(s.Save); found != nil {
		return found[1]
	}
	return ""
}

// back is the setting that takes this one back.
func (s Setting) back() Setting {
	s.From, s.To = s.To, s.From
	return s
}

// ErrAlready means that a setting already has its new value.
var ErrAlready = errors.New("it is already set to that")

// Edit makes the request that changes the setting. answer is what the app just
// returned for Read, so everything else in the entry stays the same. key is the
// new value if the setting is a key.
func (s Setting) Edit(answer any, key string) (path string, body []byte, err error) {
	items := []any{answer}
	if s.Each != "" {
		items, _ = list(answer, s.Each)
	}
	i := slices.IndexFunc(items, func(item any) bool {
		which, ok := lookup(item, s.placeholder())
		return ok && fmt.Sprint(which) == s.Which
	})
	if i < 0 {
		return "", nil, fmt.Errorf("%s has no settings for %s any more", s.App, clean(s.Entry))
	}
	entry, ok := items[i].(map[string]any)
	if !ok {
		return "", nil, errNotUnderstood
	}
	place, field, err := holder(entry, s.At)
	if err != nil {
		return "", nil, err
	}
	old := place[field]
	next := key
	if s.KeyOf == "" {
		if next = s.To; fmt.Sprint(old) == next {
			return "", nil, ErrAlready
		}
		if fmt.Sprint(old) != s.From {
			return "", nil, fmt.Errorf("the %s isn't %s any more", s.Field, clean(s.From))
		}
	}
	if next == "" {
		return "", nil, errors.New("there is no new value")
	}
	put(place, field, next)
	for _, name := range s.Without {
		delete(entry, name)
	}
	body, err = json.Marshal(entry)
	return s.path(), body, err
}

// holder finds the part of an entry that has the value at a path, and the name it has there.
func holder(entry map[string]any, at string) (place map[string]any, field string, err error) {
	place, field = entry, at
	if dot := strings.LastIndex(at, "."); dot >= 0 {
		found, _ := lookup(entry, at[:dot])
		place, _ = found.(map[string]any)
		field = at[dot+1:]
	}
	if _, ok := place[field]; !ok {
		return nil, "", errNotUnderstood
	}
	return place, field, nil
}

// put replaces a value. A number stays a number.
func put(place map[string]any, field, next string) {
	if _, number := place[field].(json.Number); number {
		place[field] = json.Number(next)
	} else {
		place[field] = next
	}
}

// setting returns the step that changes one value in a's settings for another
// app. It is nil if a's pack doesn't say how.
func (p planner) setting(a app, l pack.Link, c connection, change Setting) []Step {
	if l.Save == nil || change.At == "" {
		return nil
	}
	change.App, change.Entry = a.name, c.name
	change.Read, change.Each, change.Without = a.pack.Calls[l.Call].Get, l.Each, l.Save.Without
	change.Save, change.Query = a.pack.Calls[l.Save.Call].Put, a.pack.Calls[l.Save.Call].Query
	which, ok := lookup(c.entry, change.placeholder())
	if !ok || which == nil {
		return nil
	}
	change.Which = fmt.Sprint(which)
	step := a.step(Set)
	step.Setting = &change
	return []Step{step}
}

// rightPort is the fix for a connection that leads to b's container but not to its API.
func (p planner) rightPort(a app, l pack.Link, c connection, b app) *Fix {
	if r := p.route(a.container, c.host, b.port); r.why != "" || r.port != b.port || !p.leadsTo(r, b) {
		return nil // The address leads through a port on this machine.
	}
	change := Setting{Field: "port", At: l.Port, From: strconv.Itoa(c.port), To: strconv.Itoa(b.port)}
	return p.changing(a, l, c, change)
}

// rightHost is the fix for a connection that leads back to a itself. It needs
// to be sure which app the entry is for.
func (p planner) rightHost(a app, l pack.Link, c connection, peers []app) *Fix {
	if len(peers) != 1 || !strings.Contains(strings.ToLower(c.name), strings.ToLower(peers[0].name)) {
		return nil
	}
	b := peers[0]
	if r := p.route(a.container, b.container.Name, c.port); r.why != "" || r.port != b.port || !p.leadsTo(r, b) {
		return nil
	}
	return p.changing(a, l, c, Setting{Field: "address", At: l.Host, From: c.host, To: b.container.Name})
}

func (p planner) changing(a app, l pack.Link, c connection, change Setting) *Fix {
	say := change
	say.App, say.Entry = a.name, c.name
	return &Fix{Say: say.say(), Steps: p.setting(a, l, c, change)}
}

// Undo returns the steps that take steps back. ok is false if one of them can't be.
func Undo(steps []Step) (back []Return, ok bool) {
	tunes := slices.ContainsFunc(steps, func(s Step) bool { return s.Do == Tune })
	for i, step := range steps {
		switch {
		case step.Do == Set && step.Setting.KeyOf == "":
			other := step.Setting.back()
			step.Setting = &other
		case step.Do == EditFile:
			other, compose := step.Edit.back(), *step.Compose
			compose.Hash = "" // The container was made with the file as it is before the edit, not after.
			step.Edit, step.Compose = &other, &compose
		case step.Do == Tune:
			other := step.Tuning.back()
			step.Tuning = &other
		case step.Do == Restart && tunes: // The app takes the old values when it starts.
		case step.Do == ComposeUp: // With the old file, this makes the old container.
		default:
			return nil, false
		}
		back = append(back, Return{Step: step, From: i + 1})
	}
	return back, len(back) > 0
}

// A Door is how to talk to one app.
type Door struct {
	URL string
	// Host is the name to call the app by, if it doesn't accept its address.
	Host string
	// Header and Value are what the app wants to see before it answers.
	Header, Value string
	// Param is where Value goes in the address, for an app that takes no header.
	Param string
	// Key is the key that other apps send to this one, from its own settings. It
	// is empty if Croft can't read it.
	Key string
	// Code is what a new app asks for before it takes its first login. It is empty
	// for most apps, and after that login.
	Code string
}

// Open finds the way in to the app in a container. It changes nothing.
func Open(ctx context.Context, cfg Config, container string) (Door, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Door{}, err
	}
	i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == container })
	if i < 0 || p.apps[i].pack.API == nil {
		return Door{}, fmt.Errorf("croft can't find the app in container %s", container)
	}
	a := p.apps[i]
	address, err := p.address(ctx, a)
	if err != nil {
		return Door{}, err
	}
	key := p.findKey(ctx, a)
	door := Door{URL: "http://" + address, Host: a.calledBy(), Key: p.keyForApps(ctx, a)}
	if a.pack.API.Header != "" && key.key != "" {
		door.Header, door.Value = a.pack.API.Header, strings.ReplaceAll(a.pack.API.Value, "{key}", key.key)
	}
	if from := a.pack.SetupCode(); from != nil {
		door.Code = p.readKey(ctx, a, []pack.KeySource{*from}).key
	}
	if a.pack.API.Param != "" {
		door.Param, door.Value = a.pack.API.Param, key.key
	}
	return door, nil
}

// SameApp follows a redirect only if it leads to the same app. An app behind a
// proxy can add a folder to its address, and sends Croft there. Any other
// redirect could send the key somewhere else.
func SameApp(next *http.Request, before []*http.Request) error {
	first := before[0].URL
	if len(before) == 1 && next.URL.Scheme == first.Scheme && next.URL.Host == first.Host && strings.HasSuffix(next.URL.Path, first.Path) {
		return nil
	}
	return http.ErrUseLastResponse
}
