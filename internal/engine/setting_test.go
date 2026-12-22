package engine_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

// Croft offers to correct a setting only when it knows which one, and to what.
func TestFixesForLinks(t *testing.T) {
	const direct, stray = "asker/reaches-download-client@fetcher", "asker/reaches-download-client"
	tests := []struct {
		name, client, id string
		change           func(*pair)
		// say is the step, and undo the way back. They are empty if only a person can fix it.
		say, undo string
	}{
		{
			name: "a wrong port", client: `{"id":3,"name":"Fetcher","on":true,"host":"fetcher","port":9}`, id: direct,
			say:  "In Asker's settings for Fetcher, change the port from 9 to PORT.",
			undo: "In Asker's settings for Fetcher, change the port from PORT to 9.",
		},
		{
			name: "a wrong key", client: `{"id":3,"name":"Fetcher","on":true,"host":"fetcher","port":PORT,"key":"old"}`, id: direct,
			say: "Copy the API key from the settings of container fetcher into Asker's settings for Fetcher.",
		},
		{
			name: "localhost", client: `{"id":3,"name":"My fetcher","on":true,"host":"localhost","port":PORT}`, id: stray, change: func(p *pair) { p.deaf = true },
			say:  "In Asker's settings for My fetcher, change the address from localhost to fetcher.",
			undo: "In Asker's settings for My fetcher, change the address from fetcher to localhost.",
		},
		{name: "localhost, but for another app", client: `{"id":3,"name":"Collector","on":true,"host":"localhost","port":PORT}`, id: stray, change: func(p *pair) { p.deaf = true }},
		{name: "an entry with no ID", client: `{"name":"Fetcher","on":true,"host":"fetcher","port":9}`, id: direct},
		{name: "localhost, on a port that Fetcher doesn't use", client: `{"id":3,"name":"Fetcher","on":true,"host":"localhost","port":9}`, id: stray},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := &pair{client: tt.client, happy: true, asker: onNetwork("asker", "media"), fetcher: onNetwork("fetcher", "media")}
			if tt.change != nil {
				tt.change(p)
			}
			r := p.check(t)[tt.id]
			if r.Fix == nil {
				t.Fatalf("no fix for %+v", r)
			}
			if tt.say == "" {
				if len(r.Fix.Steps) > 0 {
					t.Errorf("Croft would do %q", r.Fix.Steps[0].Say())
				}
				return
			}
			if len(r.Fix.Steps) != 1 {
				t.Fatalf("got %+v, want one step", r.Fix)
			}
			step := r.Fix.Steps[0]
			port := strings.TrimSuffix(step.Setting.To, "/")
			if got, want := step.Say(), strings.ReplaceAll(tt.say, "PORT", port); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
			if !strings.HasPrefix(step.Command(), "PUT /clients/3 to container asker.") {
				t.Errorf("the request is %q", step.Command())
			}
			back, ok := engine.Undo(r.Fix.Steps)
			if ok != (tt.undo != "") || ok && back[0].Say() != strings.ReplaceAll(tt.undo, "PORT", port) {
				t.Errorf("the way back is %+v", back)
			}
		})
	}
}

func TestEdit(t *testing.T) {
	const answer = `[{"id":2,"name":"Other"},{"id":3,"name":"Fetcher","big":12345678901234567890,"fields":[{"name":"host","value":"old"},{"name":"port","value":9}]}]`
	setting := engine.Setting{App: "Asker", Entry: "Fetcher", Field: "port", Each: ".", Save: "/clients/{id}", Which: "3", Without: []string{"id"}}
	port, host, key := setting, setting, setting
	port.At, port.From, port.To = "fields[name=port].value", "9", "80"
	host.At, host.From, host.To, host.Field = "fields[name=host].value", "old", "fetcher", "address"
	key.At, key.KeyOf, key.From = "name", "fetcher", ""
	stale, gone, odd := port, port, port
	stale.From, gone.Which, odd.At = "8", "4", "fields[name=port].nothing"
	tests := []struct {
		name    string
		setting engine.Setting
		body    string
		err     string
	}{
		{name: "a number stays a number", setting: port, body: `{"name":"Fetcher","big":12345678901234567890,"fields":[{"name":"host","value":"old"},{"name":"port","value":80}]}`},
		{name: "a text", setting: host, body: `{"name":"Fetcher","big":12345678901234567890,"fields":[{"name":"host","value":"fetcher"},{"name":"port","value":9}]}`},
		{name: "a key", setting: key, body: `{"name":"secret","big":12345678901234567890,"fields":[{"name":"host","value":"old"},{"name":"port","value":9}]}`},
		{name: "someone else changed it", setting: stale, err: "the port isn't 8 any more"},
		{name: "the entry is gone", setting: gone, err: "Asker has no settings for Fetcher any more"},
		{name: "the value is gone", setting: odd, err: "croft doesn't understand the answer"},
	}
	decode := func(text string) (value any) {
		d := json.NewDecoder(strings.NewReader(text))
		d.UseNumber()
		if err := d.Decode(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, body, err := tt.setting.Edit(decode(answer), "secret")
			if tt.err != "" {
				if err == nil || err.Error() != tt.err {
					t.Errorf("got %v, want %q", err, tt.err)
				}
				return
			}
			if err != nil || path != "/clients/3" || !reflect.DeepEqual(decode(string(body)), decode(tt.body)) {
				t.Errorf("got %s %s, %v", path, body, err)
			}
		})
	}
}
