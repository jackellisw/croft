package engine_test

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestGateRefuses(t *testing.T) {
	for _, tt := range []struct {
		status  int
		to      string
		page    string
		refuses bool
	}{
		{401, "", "", true}, {403, "", "", true}, {401, "", "/login", true},
		{200, "", "", false}, {200, "", "/login", false}, {404, "", "", false}, {500, "", "", false},
		{302, "/login?returnUrl=%2F", "/login", true},
		{303, "http://app/base/login", "/login", true},
		{302, "/login", "", false}, // The pack doesn't say that this is how it refuses.
		{302, "/home?from=/login", "/login", false},
		{302, "", "/login", false},
	} {
		res := &http.Response{StatusCode: tt.status, Header: http.Header{"Location": {tt.to}}}
		if got := (engine.Gate{To: tt.page}).Refuses(res); got != tt.refuses {
			t.Errorf("%d to %q, with the page %q: %v", tt.status, tt.to, tt.page, got)
		}
	}
}

func TestOpenedFile(t *testing.T) {
	text := "services:\n  a:\n    ports:\n      - \"127.0.0.1:80:80\"\n  b:\n    ports:\n      - \"127.0.0.1:180:80\"\n"
	shut := string(engine.Seal([]byte(text)))
	open := engine.Opened(shut, []string{"80:80"})
	if want := string(engine.Seal([]byte(strings.Replace(text, "127.0.0.1:80:80", "80:80", 1)))); open != want {
		t.Errorf("got\n%s", open)
	}
	if engine.Shut(open, []string{"80:80"}) != shut {
		t.Error("Croft can't close it again")
	}
	if edited := shut + "x: 1\n"; engine.Opened(edited, []string{"80:80"}) != edited {
		t.Error("Croft sealed what somebody else wrote")
	}
	f := engine.File{Text: shut, Ports: []string{"80:80"}}
	for name, tt := range map[string]struct {
		now string
		has bool
	}{
		"as Croft wrote it": {shut, true},
		"opened since":      {open, true},
		"another app open":  {engine.Opened(shut, []string{"180:80"}), false},
		"edited":            {strings.Replace(open, "b:", "c:", 1), false},
	} {
		if got := f.Has(tt.now, f.Text); got != tt.has {
			t.Errorf("%s: %v", name, got)
		}
	}
	if (engine.File{Text: shut}).Has(open, shut) {
		t.Error("a file without ports isn't open")
	}
}

func TestOver(t *testing.T) {
	got, err := engine.Over(decoded(t, `{"id":1,"method":"none","keep":{"a":[1]}}`), []byte(`{"method":"forms"}`))
	if err != nil || !reflect.DeepEqual(decoded(t, string(got)), decoded(t, `{"id":1,"method":"forms","keep":{"a":[1]}}`)) {
		t.Errorf("%s, %v", got, err)
	}
	if _, err := engine.Over([]any{}, []byte(`{}`)); err == nil {
		t.Error("Croft would send back something else than settings")
	}
}

func TestFindYesOrNo(t *testing.T) {
	e := engine.Entry{Each: ".", Same: []pack.Test{{At: ".", Is: true}}}
	for answer, want := range map[string]bool{"true": true, "false": false} {
		if there, err := e.Find(decoded(t, answer)); err != nil || (there != nil) != want {
			t.Errorf("%s: %v, %v", answer, there, err)
		}
	}
}

func TestWebFormWithAnObject(t *testing.T) {
	body, err := engine.WebForm([]byte(`{"json":{"name":"a&b","on":true},"plain":true}`))
	if err != nil {
		t.Fatal(err)
	}
	form, err := url.ParseQuery(string(body))
	if err != nil || form.Get("json") != `{"name":"a\u0026b","on":true}` || form.Get("plain") != "1" {
		t.Errorf("got %q, %v", form, err)
	}
}
