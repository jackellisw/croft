package engine_test

import (
	"net/url"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

const aSheet = `<!DOCTYPE html><html><body>
<form action="/search"><input name="query"></form>
<form method="POST"><div>
<input type="hidden" name="csrf_token" value="a&amp;b">
<input type="text" name="name" value="admin">
<input type="password" name="password" value="">
<input type="checkbox" name="ticked" checked><input type="checkbox" name="empty">
<input type="checkbox" name="numbered" value="7" checked>
<input type="text" name="off" value="x" disabled="">
<input type="file" name="upload"><input type="submit" name="go" value="Go">
<select name="language"><option value="en">English</option><option value="de" selected>Deutsch</option></select>
<select name="first"><option value="0">None</option><option value="1">One</option></select>
<textarea name="note">two words</textarea>
</div></form></body></html>`

// Everything that the person set goes back as it was.
func TestSheetForm(t *testing.T) {
	for _, tt := range []struct{ name, fields, want string }{
		{"a name and a password", `{"name":"sam","password":"p&ss"}`, "csrf_token=a&b name=sam password=p&ss ticked=on numbered=7 language=de first=0 note=two words"},
		{"boxes", `{"ticked":false,"empty":true}`, "csrf_token=a&b name=admin password= empty=on numbered=7 language=de first=0 note=two words"},
		{"a field that stays out", `{"note":null,"name":"sam"}`, "csrf_token=a&b name=sam password= ticked=on numbered=7 language=de first=0"},
		{"no such field", `{"name":"sam","gone":"x"}`, ""},
		{"one that is switched off", `{"off":"y"}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body, err := engine.SheetForm([]byte(aSheet), []byte(tt.fields))
			if tt.want == "" {
				if err == nil {
					t.Fatalf("Croft would send %s", body)
				}
				return
			}
			got, bad := url.ParseQuery(string(body))
			if err != nil || bad != nil {
				t.Fatal(err, bad)
			}
			said := ""
			for _, name := range []string{"query", "csrf_token", "name", "password", "ticked", "empty", "numbered", "off", "upload", "go", "language", "first", "note"} {
				if got.Has(name) {
					said += " " + name + "=" + got.Get(name)
				}
			}
			if said != " "+tt.want {
				t.Errorf("Croft would send\n%s\nwant\n %s", said, tt.want)
			}
		})
	}
}
