package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// The actions that build a stack from croft.yaml, or change one.
const (
	// MakeFolders makes folders that aren't there yet.
	MakeFolders Action = "make folders"
	// WriteFile writes a file that isn't there yet.
	WriteFile Action = "write file"
	// ComposeAll starts everything in the Compose file, and ComposeDown removes
	// the containers again. The files stay.
	ComposeAll  Action = "compose up all"
	ComposeDown Action = "compose down"
	// Add adds an entry to an app through its API, such as another app's address.
	Add Action = "add"
	// Remove takes such an entry away again.
	Remove Action = "remove"
	// Move gives such an entry another address, and leaves the rest of it as it is.
	Move Action = "move"
	// Hold gives such an entry a tag that keeps new downloads away from it.
	// Release takes the tag away.
	Hold    Action = "hold"
	Release Action = "release"
)

// Folders are the folders to make, and who they belong to.
type Folders struct {
	// In is the folder that holds them all. Croft may have to make it too.
	In    string   `json:"in"`
	Paths []string `json:"paths"`
	// Private are the ones that only their owner can open.
	Private []string `json:"private,omitempty"`
	UID     int      `json:"uid"`
	GID     int      `json:"gid"`
}

// A File is a file to write.
type File struct {
	Path string `json:"path"`
	// Text can have placeholders such as {random 32}. Croft makes those up when
	// it writes the file, so a plan never holds a key.
	Text string `json:"text"`
	// Old is what the file must hold now, if Croft replaces one of its own.
	Old string `json:"old,omitempty"`
	UID int    `json:"uid"`
	GID int    `json:"gid"`
	// Settings means that an app owns the file. If it is there, Croft leaves it as it is.
	Settings bool `json:"settings,omitempty"`
	// Typed names a file that the user handed over. Croft writes that and not
	// Text, so a plan doesn't hold what is in it. Over means that there is
	// another one, which goes away.
	Typed string `json:"typed,omitempty"`
	Over  bool   `json:"over,omitempty"`
	// Ports are the ports in the text that OpenUp may have opened since then.
	Ports []string `json:"ports,omitempty"`
	// From is where Croft downloads the file, in place of Text. SHA256 is what it
	// must be, and What names it in a sentence.
	From   string `json:"from,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	What   string `json:"what,omitempty"`
}

// change shows the whole new text, and the lines that go away.
func (f File) change() []string {
	before, after := strings.Split(strings.TrimSuffix(f.Old, "\n"), "\n"), strings.Split(strings.TrimSuffix(f.Text, "\n"), "\n")
	// same[i][j] is how many lines two texts share from line i and line j on.
	same := make([][]int, len(before)+1)
	for i := range same {
		same[i] = make([]int, len(after)+1)
	}
	for i := len(before) - 1; i >= 0; i-- {
		for j := len(after) - 1; j >= 0; j-- {
			if same[i][j] = max(same[i+1][j], same[i][j+1]); before[i] == after[j] {
				same[i][j] = same[i+1][j+1] + 1
			}
		}
	}
	var list []string
	for i, j := 0, 0; i < len(before) || j < len(after); {
		switch {
		case i < len(before) && j < len(after) && before[i] == after[j]:
			list = append(list, "| "+after[j])
			i, j = i+1, j+1
		case j == len(after) || i < len(before) && same[i+1][j] >= same[i][j+1]:
			list = append(list, "- "+before[i])
			i++
		default:
			list = append(list, "+ "+after[j])
			j++
		}
	}
	return list
}

// An Entry is something to add to an app. Like a Setting, it never holds a key.
type Entry struct {
	App string `json:"app"`
	// What names it in a sentence, such as the other app.
	What  string            `json:"what"`
	Post  string            `json:"post"`
	Query map[string]string `json:"query,omitempty"`
	Body  json.RawMessage   `json:"body"`
	// Delete is the call that removes it. Its placeholder is filled from the entry.
	Delete string `json:"delete,omitempty"`
	// KeyOf is the container whose key goes in place of {peer.key}.
	KeyOf string `json:"key_of,omitempty"`
	// List is the call that lists the entries, and Each where they are in its
	// answer. The entry is there already if one of them passes the tests in Same.
	List string      `json:"list"`
	Each string      `json:"each"`
	Same []pack.Test `json:"same"`
	// Put is the call that replaces an entry, for Move. Its placeholder is filled
	// from the entry, and Without names the fields that the app doesn't take back.
	Put      string            `json:"put,omitempty"`
	PutQuery map[string]string `json:"put_query,omitempty"`
	Without  []string          `json:"without,omitempty"`
	// Named finds the entry by its name, whatever address somebody gave it.
	Named *pack.Test `json:"named,omitempty"`
	// To is Same at the new address.
	To []pack.Test `json:"to,omitempty"`
	// Hold is the tag for Hold and Release.
	Hold *Label `json:"hold,omitempty"`
	// On is the field that SwitchOn sets to true. Add does too, if it is set there.
	On string `json:"on,omitempty"`
	// Login is for the first login of a new app. Needs names the containers in which
	// Croft has to make that first. Without it, Croft leaves this entry out.
	Login *Login   `json:"login,omitempty"`
	Needs []string `json:"needs,omitempty"`
	// Again means that Croft added it before, and only makes sure that it is there.
	Again bool `json:"again,omitempty"`
	// Patch changes the app's settings, in place of Post.
	Patch string `json:"patch,omitempty"`
	// Asked marks an account that the person typed. The app can refuse it, and
	// that is no reason to stop. Without Same, any account counts as this one.
	Asked bool `json:"asked,omitempty"`
	// One means that the app has room for one only. If Named finds another there,
	// somebody chose that, and Croft leaves it.
	One bool `json:"one,omitempty"`
	// Try is a call that tests the account before Croft adds it.
	Try *Try `json:"try,omitempty"`
	// Form sends the body as a web form.
	Form bool `json:"form,omitempty"`
	// Page means that the page of the app makes the call. Only a Login can have that.
	Page bool `json:"page,omitempty"`
	// None is what the answer to List looks like when there is nothing in it.
	None *pack.Test `json:"none,omitempty"`
	// Blank means that the app can answer List with a status and no words, when it has nothing.
	Blank bool `json:"blank,omitempty"`
	// Look finds out something about the other app that the body needs.
	Look *Look `json:"look,omitempty"`
	// Ours picks out an entry that Croft made. Croft removes no other.
	Ours []pack.Test `json:"ours,omitempty"`
	// Drop removes the entry, for an app that has no Delete.
	Drop *Drop `json:"drop,omitempty"`
	// Set means that the call is a PUT which changes a setting of the app. Croft
	// then reads the setting back.
	Set bool `json:"set,omitempty"`
	// Extra means that the app only helps the others, so the stack works without
	// the entry. Croft reads it back, and an error is no reason to stop.
	Extra bool `json:"extra,omitempty"`
	// Before are the calls that the app wants right before this one.
	Before []Request `json:"before,omitempty"`
	// Chosen finds what somebody chose already. Croft then leaves the app as it is.
	Chosen []pack.Test `json:"chosen,omitempty"`
	// Note is a sentence about what else the call sets off.
	Note string `json:"note,omitempty"`
	// Then is a post call to make once the app has the entry, which fills its placeholder.
	Then string `json:"then,omitempty"`
	// Sheet, Headers and Basic are those of a Request. Only a Login can have them.
	Sheet   string            `json:"sheet,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Basic   *pack.Basic       `json:"basic,omitempty"`
	// Text means that the answer to List is plain text.
	Text bool `json:"text,omitempty"`
	// Of finds the entry that the call is about. It fills the placeholder in Post.
	Of []pack.Test `json:"of,omitempty"`
	// Says is a pattern in the answer to Post when it worked. Drop undoes one that didn't.
	Says string `json:"says,omitempty"`
	// Anew makes the call even if Same finds the entry.
	Anew bool `json:"anew,omitempty"`
}

// A Drop is a call that removes an entry. Its body can have placeholders for
// values from the app's answer to List, but none for what the person typed.
type Drop struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
	Form   bool            `json:"form,omitempty"`
}

// A Try is a call that tests an account and changes nothing. The account doesn't
// work if there is something at Wrong in the answer, or if Must says so.
type Try struct {
	Post  string          `json:"post"`
	Body  json.RawMessage `json:"body"`
	Form  bool            `json:"form,omitempty"`
	Wrong string          `json:"wrong"`
	Must  *pack.Test      `json:"must,omitempty"`
}

// A Look is a call that changes nothing and lists what the app sees in the other
// one. Its body can have the other app's key, as the entry's can. The one item that
// passes the tests in Only fills the placeholders such as {found id} in the entry.
// With OrFirst, it is the first that passes, or else the first that passes the ones
// in Or, or else the first of all.
type Look struct {
	Post string          `json:"post"`
	Body json.RawMessage `json:"body"`
	Each string          `json:"each"`
	Only []pack.Test     `json:"only"`
	// Or has the tests for the second choice.
	Or []pack.Test `json:"or,omitempty"`

	OrFirst bool `json:"or_first,omitempty"`
}

// A Label is an entry in the app's list of tags.
type Label struct {
	Entry
	// At is where another entry lists its tags, and ID what a tag is called there.
	At string `json:"at"`
	ID string `json:"id"`
}

const peerKey = "{peer.key}"

// setupCode stands for the code that a new app keeps in its settings and asks for
// before it takes a login.
const setupCode = "{setup.code}"

// ownKey stands for the app's own key, in a path.
const ownKey = "{key}"

var errNotUnderstood = errors.New("croft doesn't understand the answer")

// typedText and answerText are placeholders for a whole text. The first stands
// for a password or key that the person typed, and the second for a value from
// the app's answer to List.
var (
	typedText  = regexp.MustCompile(`^\{typed ([a-z0-9@.-]+)\}$`)
	inTyped    = regexp.MustCompile(`\{typed ([a-z0-9@.-]+)\}`)
	allTyped   = regexp.MustCompile(`"\{typed ([a-z0-9@.-]+)\}"`)
	answerText = regexp.MustCompile(`^\{answer ([A-Za-z_.]+)\}$`)
	foundText  = regexp.MustCompile(`^\{found ([A-Za-z_.]+)\}$`)
)

// theOthers is a placeholder in a list. It stands for all the entries that the app
// has beside this one, for an app that replaces its whole list at once.
const theOthers = "{others}"

// Typed is the placeholder for something that the person typed and that a plan must not hold.
func Typed(name string) string { return "{typed " + name + "}" }

// Asks reports whether the file holds something that the person typed.
func (f File) Asks() bool { return inTyped.MatchString(f.Text) }

// Quoted is a text as it goes between the quotes of a YAML or JSON file. It also
// hides what would look like a placeholder.
func Quoted(text string) string {
	quoted, _ := json.Marshal(text) // A text never fails.
	return strings.ReplaceAll(string(quoted[1:len(quoted)-1]), "{", `\u007b`)
}

// Fill puts what the person typed in the text of a new settings file, where each
// placeholder stands in quotes. missing is true if some of that isn't there any more.
func (f File) Fill(typed map[string]string) (text string, missing bool) {
	text = inTyped.ReplaceAllStringFunc(f.Text, func(match string) string {
		value := typed[inTyped.FindStringSubmatch(match)[1]]
		missing = missing || value == ""
		return Quoted(value)
	})
	return text, missing
}

// Secrets names the passwords and keys in the entry that the person typed.
func (e Entry) Secrets() []string {
	var names []string
	for _, m := range allTyped.FindAllSubmatch(e.Body, -1) {
		names = append(names, string(m[1]))
	}
	for _, text := range e.Headers {
		if m := typedText.FindStringSubmatch(text); m != nil {
			names = append(names, m[1])
		}
	}
	return names
}

func (e Entry) say() string {
	if e.Note != "" {
		note := e.Note
		e.Note = ""
		return e.say() + " " + note
	}
	if e.Login != nil {
		return e.Login.say(e)
	}
	if e.Set {
		return fmt.Sprintf("In %s, change %s.", e.App, e.What)
	}
	if e.Again && e.Named != nil {
		return fmt.Sprintf("Add %s to %s, unless %s still has something with that name.", e.What, e.App, e.App)
	}
	if e.Again {
		return fmt.Sprintf("Add %s to %s if it isn't there any more.", e.What, e.App)
	}
	if e.KeyOf == "" {
		return fmt.Sprintf("Add %s to %s, once it answers.", e.What, e.App)
	}
	return fmt.Sprintf("Add %s to %s, once both answer.", e.What, e.App)
}

func (e Entry) command(container string) string {
	if e.Login != nil {
		return e.Login.command(e, container)
	}
	key := ""
	switch {
	case e.sendsKey() && slices.Contains(e.Needs, e.KeyOf):
		key = " Croft fills in the key that container " + e.KeyOf + " has by then."
	case e.sendsKey():
		key = " Croft fills in the key from the settings of container " + e.KeyOf + "."
	}
	if e.Post != "" && e.On != "" {
		key += fmt.Sprintf(" Then PUT %s, with %q changed to true.", e.Put, e.On)
	}
	if e.Then != "" {
		key += " Then POST " + e.Then + ", with the number that " + e.App + " gave it."
	}
	try := ""
	if e.Extra && bytes.Contains(e.Body, []byte("{answer ")) {
		key += " Croft fills in {answer ...} from what GET " + e.List + " gives, so those settings stay as they are."
	}
	if e.Asked {
		key = " Croft fills in the passwords and keys that you typed. It doesn't show them, or keep them in its history."
	}
	if e.Try != nil {
		try = fmt.Sprintf("POST %s to container %s, with %s. This only tests what you typed.\n   ", e.Try.Post, container, e.Try.Body)
	}
	if e.Look != nil {
		try = fmt.Sprintf("POST %s to container %s, with %s. This changes nothing. Croft takes {found ...} from the answer.\n   ", e.Look.Post, container, e.Look.Body)
	}
	for _, r := range e.Before {
		try += r.String() + ", to container " + container + "\n   "
	}
	if e.KnowsKey() {
		key += " Croft compares the key that is there, and doesn't show it."
	}
	if len(e.Body) == 0 || string(e.Body) == "null" {
		return fmt.Sprintf("%s%s %s to container %s.%s", try, e.Method(), e.Address(), container, key)
	}
	return fmt.Sprintf("%s%s %s to container %s, with %s.%s", try, e.Method(), e.Address(), container, e.Body, key)
}

// Address is the call that adds the entry, without the app's own address.
func (e Entry) Address() string { return withQuery(e.Post+e.Patch, e.Query) } // Only one of the two is set.

// Call is the call that adds the entry.
func (e Entry) Call() Request {
	return Request{Method: e.Method(), Path: e.Address(), Body: e.Body, Form: e.Form, Page: e.Page, Sheet: e.Sheet, Headers: e.Headers, Basic: e.Basic}
}

// Method goes with Address.
func (e Entry) Method() string {
	if e.Patch != "" {
		return http.MethodPatch
	}
	if e.Set {
		return http.MethodPut
	}
	return http.MethodPost
}

func withQuery(path string, values map[string]string) string {
	if len(values) == 0 {
		return path
	}
	query := url.Values{}
	for name, value := range values {
		query.Set(name, value)
	}
	return path + "?" + query.Encode()
}

// Find looks for the entry in the app's answer to List. It returns nil if it isn't there.
func (e Entry) Find(answer any) (any, error) { return e.find(answer, e.Same) }

// FindOurs looks for the entry, and passes over one that Croft didn't make.
func (e Entry) FindOurs(answer any) (any, error) { return e.find(answer, e.ours()) }

func (e Entry) ours() []pack.Test { return slices.Concat(e.Same, e.Ours) }

// Removable reports whether Croft can take the entry out again.
func (e Entry) Removable() bool { return e.Delete != "" || e.Drop != nil }

// FindNamed looks for the entry by its name. It returns nil if there is none.
func (e Entry) FindNamed(answer any) (any, error) {
	if e.Named == nil {
		return nil, nil
	}
	return e.find(answer, []pack.Test{*e.Named})
}

// Missing says that the entry isn't where Croft expected it.
func (e Entry) Missing() string {
	return fmt.Sprintf("%s has nothing for %s at %s any more.", e.App, e.What, e.at(e.Same))
}

// Moved reports whether the entry has its new address.
func (e Entry) Moved(answer any) (bool, error) {
	item, err := e.find(answer, e.To)
	return item != nil, err
}

func (e Entry) find(answer any, same []pack.Test) (any, error) {
	if e.None != nil && test(e.None, answer) == yes || e.Blank && answer == nil {
		return nil, nil
	}
	items, ok := list(answer, e.Each)
	if one, _ := lookup(answer, e.Each); !ok {
		_, text := one.(string)
		switch one.(type) {
		case map[string]any, bool: // An app can also answer with only yes or no.
		default:
			if !e.Text || !text {
				return nil, errNotUnderstood
			}
		}
		items = []any{one} // An app can have room for only one, such as its first login.
	}
	for _, item := range items {
		if all(same, item) == yes {
			return item, nil
		}
	}
	return nil, nil
}

// After is the path of Then for an entry that Find found.
func (e Entry) After(item any) (string, error) { return fillPath(e.Then, item) }

// Gone is the call that removes an entry that FindOurs found in the app's answer to List.
func (e Entry) Gone(answer, item any) (Drop, error) {
	if e.Drop == nil {
		path, err := fillPath(e.Delete, item)
		return Drop{Method: http.MethodDelete, Path: path}, err
	}
	call := *e.Drop
	body, err := e.fill(call.Body, nil, answer, e.ours())
	call.Body = body
	return call, err
}

// Change is the call that gives an entry that Find found its new address.
func (e Entry) Change(item any) (path string, body []byte, err error) {
	entry, ok := item.(map[string]any)
	if !ok {
		return "", nil, errNotUnderstood
	}
	if path, err = fillPath(e.Put, item); err != nil {
		return "", nil, err
	}
	for _, t := range e.To {
		place, field, err := holder(entry, t.At)
		if err != nil {
			return "", nil, err
		}
		put(place, field, fmt.Sprint(t.Is))
	}
	return e.save(path, entry)
}

func (e Entry) save(path string, entry map[string]any) (string, []byte, error) {
	for _, name := range e.Without {
		delete(entry, name)
	}
	body, err := json.Marshal(entry)
	return withQuery(path, e.PutQuery), body, err
}

// Tagged is the call that leaves an entry with only this tag, or without it.
// It returns no path if the entry is like that already.
func (e Entry) Tagged(item, tag any, only bool) (path string, body []byte, err error) {
	entry, ok := item.(map[string]any)
	id, known := lookup(tag, e.Hold.ID)
	if !ok || !known {
		return "", nil, errNotUnderstood
	}
	now, ok := entry[e.Hold.At].([]any)
	if !ok && entry[e.Hold.At] != nil {
		return "", nil, errNotUnderstood
	}
	want := []any{id}
	if !only {
		want = slices.DeleteFunc(slices.Clone(now), func(other any) bool { return other == id })
	}
	if slices.Equal(now, want) {
		return "", nil, nil
	}
	if path, err = fillPath(e.Put, item); err != nil {
		return "", nil, err
	}
	entry[e.Hold.At] = want
	return e.save(path, entry)
}

// Back is the entry that moves this one to its old address again.
func (e Entry) Back() Entry {
	e.Same, e.To = e.To, e.Same
	return e
}

func (e Entry) at(tests []pack.Test) string {
	var parts []string
	between := ":"
	for _, t := range tests {
		if e.Named != nil && t.At == e.Named.At {
			continue // The sentence has the name already.
		}
		part := fmt.Sprint(t.Is)
		if strings.Contains(part, "://") {
			between = " and " // These are the addresses of two apps.
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, between)
}

// sendsKey reports whether the body has a place for the other app's key. Some apps have none.
func (e Entry) sendsKey() bool { return e.KeyOf != "" && bytes.Contains(e.Body, []byte(peerKey)) }

// Pick finds the one item in the answer to a Look that fits.
func (e Entry) Pick(answer any) (any, error) {
	items, ok := list(answer, e.Look.Each)
	if !ok {
		return nil, fmt.Errorf("%w from %s", errNotUnderstood, e.App)
	}
	passing := func(tests []pack.Test) []any {
		return slices.DeleteFunc(slices.Clone(items), func(item any) bool { return all(tests, item) != yes })
	}
	fit := passing(e.Look.Only)
	if len(fit) == 0 && len(e.Look.Or) > 0 {
		fit = passing(e.Look.Or)
	}
	switch {
	case len(fit) == 1, len(fit) > 1 && e.Look.OrFirst:
		return fit[0], nil
	case len(items) > 0 && e.Look.OrFirst:
		return items[0], nil
	case e.Look.OrFirst:
		return nil, fmt.Errorf("%s gives Croft nothing to choose from in %s", e.App, e.What)
	case len(fit) == 0:
		return nil, fmt.Errorf("%s finds nobody in %s that Croft can use", e.App, e.What)
	default:
		return nil, fmt.Errorf("%s finds %d people in %s, and Croft can't tell which one you are", e.App, len(fit), e.What)
	}
}

// With fills in what Pick found.
func (e Entry) With(body []byte, item any) ([]byte, error) {
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	var bad error
	filled := replaceIn(decoded, func(text string) any {
		m := foundText.FindStringSubmatch(text)
		if m == nil {
			return text
		}
		value, ok := lookup(item, m[1])
		if !ok || value == nil || value == "" {
			bad = fmt.Errorf("%w from %s", errNotUnderstood, e.App)
		}
		return value
	})
	if bad != nil {
		return nil, bad
	}
	return json.Marshal(filled)
}

// KnowsKey reports whether Croft finds the entry by the other app's key.
func (e Entry) KnowsKey() bool {
	return e.KeyOf != "" && slices.ContainsFunc(e.Same, func(t pack.Test) bool { return strings.Contains(fmt.Sprint(t.Is), peerKey) })
}

// Knowing fills in the key in the tests that find the entry.
func (e Entry) Knowing(key string) (Entry, error) {
	if !e.KnowsKey() {
		return e, nil
	}
	if key == "" {
		return e, fmt.Errorf("croft can't read the key of container %s", e.KeyOf)
	}
	e.Same = slices.Clone(e.Same)
	for i, t := range e.Same {
		if text, ok := t.Is.(string); ok {
			e.Same[i].Is = strings.ReplaceAll(text, peerKey, key)
		}
	}
	return e, nil
}

// About is the call for the entry that Of finds in the app's answer to List.
func (e Entry) About(answer any) (string, error) {
	if len(e.Of) == 0 {
		return e.Address(), nil
	}
	item, err := e.find(answer, e.Of)
	if err != nil {
		return "", err
	}
	if item == nil {
		return "", fmt.Errorf("%s doesn't have what it needs for %s", e.App, e.What)
	}
	path, err := fillPath(e.Post, item)
	return withQuery(path, e.Query), err
}

// Asking returns the body of the entry's Look, with the key filled in.
func (e Entry) Asking(key string) ([]byte, error) {
	e.Body = e.Look.Body
	return e.Request(key)
}

// Request returns the body of the call, with the key filled in.
func (e Entry) Request(key string) ([]byte, error) { return e.WithKey(e.Body, key) }

// WithKey fills in the key in the body of one of the entry's calls.
func (e Entry) WithKey(text []byte, key string) ([]byte, error) {
	if e.KeyOf == "" || !bytes.Contains(text, []byte(peerKey)) {
		return text, nil
	}
	if key == "" {
		return nil, fmt.Errorf("croft can't read the key of container %s", e.KeyOf)
	}
	var body any
	if err := json.Unmarshal(text, &body); err != nil {
		return nil, err
	}
	return json.Marshal(replaceIn(body, func(text string) any { return strings.ReplaceAll(text, peerKey, key) }))
}

// Fill puts what the person typed, and values from the app's answer to List,
// into a body that has placeholders for them. The app can refuse an empty value
// itself, but one that Croft doesn't have must not get that far.
func (e Entry) Fill(body []byte, typed map[string]string, answer any) ([]byte, error) {
	if !e.Asked && !bytes.Contains(body, []byte(theOthers)) && !bytes.Contains(body, []byte("{answer ")) {
		return body, nil
	}
	return e.fill(body, typed, answer, e.Same)
}

// Chose reports whether somebody chose something else already.
func (e Entry) Chose(answer any) (bool, error) {
	for _, t := range e.Chosen {
		if there, err := e.find(answer, []pack.Test{t}); err != nil || there != nil {
			return there != nil, err
		}
	}
	return false, nil
}

// WithCode fills in the app's setup code in the body of the call that makes its login.
func (e Entry) WithCode(body []byte, code string) ([]byte, error) {
	if !bytes.Contains(body, []byte(setupCode)) {
		return body, nil
	}
	if code == "" {
		return nil, fmt.Errorf("croft can't read the setup code of %s", e.App)
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	return json.Marshal(replaceIn(decoded, func(text string) any {
		if text == setupCode {
			return code
		}
		return text
	}))
}

// fill does what Fill says. this finds the entry that isn't one of the others.
func (e Entry) fill(body []byte, typed map[string]string, answer any, this []pack.Test) ([]byte, error) {
	var bad error
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, err
	}
	filled := replaceIn(decoded, func(text string) any {
		if text == theOthers {
			items, ok := list(answer, e.Each)
			if !ok {
				bad = errNotUnderstood
			}
			return spread(slices.DeleteFunc(slices.Clone(items), func(item any) bool { return all(this, item) == yes }))
		}
		if m := typedText.FindStringSubmatch(text); m != nil {
			value, ok := typed[m[1]]
			if !ok {
				bad = fmt.Errorf("croft doesn't have %s any more", e.What)
			}
			return value
		}
		if m := answerText.FindStringSubmatch(text); m != nil {
			value, ok := lookup(answer, m[1])
			if !ok {
				bad = errNotUnderstood
			}
			return value
		}
		return text
	})
	if bad != nil {
		return nil, bad
	}
	return json.Marshal(filled)
}

// Fault reports whether an account doesn't work, from the app's answer to Try.
// why is the app's reason. It can be empty.
func (t Try) Fault(answer any) (why string, bad bool) {
	if value, ok := lookup(answer, t.Wrong); ok && value != nil {
		why = fmt.Sprint(value)
	}
	if t.Must != nil {
		return why, test(t.Must, answer) != yes
	}
	return why, why != ""
}

// WebForm turns a JSON object into the body of a web form. Yes is 1, and no is 0.
// A list gives a field for each of its items, and an object in it goes as JSON.
func WebForm(body []byte) ([]byte, error) {
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	form := url.Values{}
	for name, value := range fields {
		many, ok := value.([]any)
		if !ok {
			many = []any{value}
		}
		for _, one := range many {
			switch one {
			case true:
				one = 1
			case false:
				one = 0
			}
			if inner, ok := one.(map[string]any); ok {
				text, err := json.Marshal(inner)
				if err != nil {
					return nil, err
				}
				one = string(text)
			}
			form.Add(name, fmt.Sprint(one))
		}
	}
	return []byte(form.Encode()), nil
}

// Fill puts values into every text in body. The value of a text that is only
// one placeholder keeps its type. Keys stay placeholders.
func Fill(body any, values map[string]any) (any, error) {
	var bad error
	value := func(name string) (any, bool) {
		v, ok := values[name]
		if !ok && "{"+name+"}" != peerKey && "{"+name+"}" != theOthers && "{"+name+"}" != setupCode && !strings.HasPrefix(name, "random ") && !strings.HasPrefix(name, "answer ") && !strings.HasPrefix(name, "found ") {
			bad = fmt.Errorf("there is no value for {%s}. There is %v", name, slices.Sorted(maps.Keys(values)))
		}
		return v, ok
	}
	filled := replaceIn(body, func(text string) any {
		if m := placeholder.FindStringSubmatch(text); m != nil && m[0] == text {
			if v, ok := value(m[1]); ok {
				return v
			}
			return text
		}
		return placeholder.ReplaceAllStringFunc(text, func(match string) string {
			if v, ok := value(match[1 : len(match)-1]); ok {
				return fmt.Sprint(v)
			}
			return match
		})
	})
	return filled, bad
}

// spread is a list whose entries go into the list around it.
type spread []any

// replaceIn returns a copy of a decoded value with every text changed.
func replaceIn(value any, change func(string) any) any {
	switch v := value.(type) {
	case string:
		return change(v)
	case []any:
		made := make([]any, 0, len(v))
		for i := range v {
			next := replaceIn(v[i], change)
			if several, ok := next.(spread); ok {
				made = append(made, several...)
			} else {
				made = append(made, next)
			}
		}
		return made
	case map[string]any:
		made := make(map[string]any, len(v))
		for name := range v {
			made[name] = replaceIn(v[name], change)
		}
		return made
	default:
		return value
	}
}
