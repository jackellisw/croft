//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// The page switches InfiniDysk 2.x to another preset, and takes that back. A
// value that somebody chose themselves is in the plan, and comes back too.
//
// Source, read 22 December 2026:
//
//	https://github.com/infinidysk/infinidysk/blob/6d2fbf00f583d8ffc7e5ee7066d57d13d6b5a623/crates/infinidysk/src/config/performance.rs
func TestChangeSpeed(t *testing.T) {
	s := newStack(t, "mnt/streams", "config/infinidysk")
	s.vpn = vpn{"none", "none"} // The Compose file wants a value, but nothing here uses the VPN.
	v := streamers[1]
	s.compose(t, "--profile", "usenet", "up", "--detach", "--no-deps", v.service)
	api := service{url: v.url + "/api/v1", header: "X-Api-Key", login: s.keyOf(t, v, v.adminKey)}

	type settings struct {
		Revision json.RawMessage
		Settings struct {
			Performance struct {
				Preset    string
				ReadAhead *int `json:"read_ahead_mb"`
			}
		}
	}
	has := func() (now settings, say string) {
		t.Helper()
		eventually(t, "InfiniDysk to show its settings", func() error {
			now = settings{}
			return api.call(t, "GET", "/settings", nil, &now)
		})
		say = now.Settings.Performance.Preset
		if own := now.Settings.Performance.ReadAhead; own != nil {
			say += fmt.Sprintf(" with %d MB", *own)
		}
		return now, say
	}
	now, was := has()
	if was != "balanced" {
		t.Fatalf("a new InfiniDysk is on %q", was)
	}

	p := s.opens(t)
	page := func(want string) {
		t.Helper()
		eventually(t, "the page to say "+want, func() error {
			var answer struct{ Speed struct{ Now string } }
			code, text := p.ask(t, "GET", "/api/performance", "", "")
			if err := json.Unmarshal([]byte(text), &answer); err != nil || code != 200 {
				return fmt.Errorf("got %d %s", code, text)
			}
			if strings.Contains(text, api.login) {
				t.Errorf("the answer holds a key: %s", text)
			}
			if answer.Speed.Now != want {
				return errors.New(text)
			}
			return nil
		})
	}
	page("balanced")
	p.does(t, "pace", "light")
	if _, got := has(); got != "low_resources" {
		t.Errorf("after Light, InfiniDysk is on %q", got)
	}
	page("light")
	p.does(t, "undo", "")
	if _, got := has(); got != was {
		t.Errorf("after the undo, InfiniDysk is on %q, want %q", got, was)
	}
	page("balanced")

	now, _ = has()
	api.must(t, "PATCH", "/settings", object{"revision": now.Revision, "changes": object{"performance": object{"read_ahead_mb": 33}}}, nil)
	page("custom")
	p.does(t, "pace", "fastest")
	if _, got := has(); got != "max_playback" {
		t.Errorf("after Fastest, InfiniDysk is on %q", got)
	}
	p.does(t, "undo", "")
	if _, got := has(); got != "balanced with 33 MB" {
		t.Errorf("after the undo, InfiniDysk is on %q", got)
	}
}
