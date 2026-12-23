package engine_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func decoded(t *testing.T, text string) (v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLookOrFirst(t *testing.T) {
	e := engine.Entry{Look: &engine.Look{Each: "profiles", Only: []pack.Test{{At: "name", Is: "Good"}}, OrFirst: true}}
	for answer, want := range map[string]string{
		`{"profiles":[{"id":1,"name":"Any"},{"id":4,"name":"Good"}]}`: `{"id":4,"tag":"x Good","name":"Good"}`,
		`{"profiles":[{"id":1,"name":"Any"},{"id":2,"name":"SD"}]}`:   `{"id":1,"tag":"x Good","name":"Any"}`,
		`{"profiles":[]}`:            "",
		`{"error":"no"}`:             "",
		`{"profiles":[{"id":1}]}`:    "",
		`{"profiles":["not a map"]}`: "",
	} {
		item, err := e.Pick(decoded(t, answer))
		var got []byte
		if err == nil {
			got, err = e.With([]byte(`{"id":"{found id}","name":"{found name}","tag":"x Good"}`), item)
		}
		if (err != nil) != (want == "") {
			t.Errorf("%s: %s, %v", answer, got, err)
		} else if err == nil && !reflect.DeepEqual(decoded(t, string(got)), decoded(t, want)) {
			t.Errorf("%s: got %s, want %s", answer, got, want)
		}
	}
}

func TestNewKey(t *testing.T) {
	k := engine.NewKey{Each: "Items", Same: []pack.Test{{At: "name", Is: "Croft"}}, At: "key"}
	for answer, want := range map[string]string{
		`{"Items":[{"name":"Other","key":"a"},{"name":"Croft","key":"b"}]}`: "b",
		`{"Items":[{"name":"Other","key":"a"}]}`:                            "",
		`{"Items":[]}`:                                                      "",
	} {
		if got, err := k.Find(decoded(t, answer)); err != nil || got != want {
			t.Errorf("%s: %q, %v", answer, got, err)
		}
	}
	for _, answer := range []string{`{"Items":[{"name":"Croft"}]}`, `{}`} {
		if got, err := k.Find(decoded(t, answer)); err == nil {
			t.Errorf("%s: Croft took %q", answer, got)
		}
	}
}

// A library lists all its folders at once.
func TestFindInAList(t *testing.T) {
	e := engine.Entry{Each: ".", Same: []pack.Test{{At: "folders", Is: "/data/films"}}}
	for answer, want := range map[string]bool{
		`[{"folders":["/other","/data/films"]}]`: true, `[{"folders":["/data/films-old"]}]`: false, `[{"folders":[]}]`: false, `[{"folders":"/data/films"}]`: true,
	} {
		if there, err := e.Find(decoded(t, answer)); err != nil || (there != nil) != want {
			t.Errorf("%s: %v, %v", answer, there, err)
		}
	}
}

func TestSayFirstLogin(t *testing.T) {
	step := engine.Step{Do: engine.Add, Container: "player", Entry: &engine.Entry{
		App: "Player", What: "your login", Asked: true, Post: "/first", Body: json.RawMessage(`{"password":"{typed login.password}"}`),
		Login: &engine.Login{
			Before: []engine.Request{{Method: "GET", Path: "/first"}}, Then: []engine.Request{{Method: "POST", Path: "/close"}}, Enter: engine.Request{Method: "POST", Path: "/enter"},
			Key: &engine.NewKey{Make: engine.Request{Method: "POST", Path: "/keys"}}, Leave: &engine.Request{Method: "POST", Path: "/leave"},
		},
	}}
	if say := step.Say(); say != "Make your login in Player as soon as it answers, and a key for Croft." {
		t.Errorf("it says %q", say)
	}
	at := -1
	for _, call := range []string{"GET /first", `POST /first, with {"password":"{typed login.password}"}`, "POST /close", "POST /enter", "POST /keys", "POST /leave", "If somebody else made a login first, Croft leaves that alone."} {
		next := strings.Index(step.Command(), call)
		if next <= at {
			t.Errorf("%q is missing, or comes too early in\n%s", call, step.Command())
		}
		at = next
	}
	if want := []string{"login.password"}; !slices.Equal(step.Entry.Secrets(), want) {
		t.Errorf("Croft hides %q", step.Entry.Secrets())
	}
}

func TestInstructionsToSwitchOn(t *testing.T) {
	got := engine.Instructions([]engine.Step{{Do: engine.Add, Entry: &engine.Entry{App: "Asker", What: "your library of films", On: "enabled"}}})
	if want := []string{"In Asker, switch on your library of films."}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
