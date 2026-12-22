//go:build rig

package rig

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// The rig is far slower or faster than anybody's server. So this checks that
// the numbers are there and add up, and never how fast they are.
func TestSpeed(t *testing.T) {
	s := healthy(t)
	p := s.opens(t)
	type answer struct {
		TestedAt string `json:"tested_at"`
		Film     string
		Running  bool
		Problem  string
		Measures []struct {
			ID, Value string
			Compare   any
			Parts     []struct {
				Name, Value string
				Share       float64
			}
		}
		Saw []string
	}
	read := func(code int, text string) (a answer) {
		t.Helper()
		if err := json.Unmarshal([]byte(text), &a); err != nil || code != 200 {
			t.Fatalf("got %d %s", code, text)
		}
		if strings.Contains(text, rigKey) {
			t.Errorf("the answer holds a key: %s", text)
		}
		return a
	}
	if before := read(p.ask(t, "GET", "/api/performance", "", "")); before.TestedAt != "" || len(before.Measures) != 3 || before.Measures[0].Value != "" {
		t.Errorf("before a test, Croft says %+v", before)
	}
	if code, text := p.ask(t, "POST", "/api/speed", p.address, `{}`); code != 409 {
		t.Errorf("without a yes, Croft answered %d %s", code, text)
	}

	got := read(p.ask(t, "POST", "/api/speed", p.address, `{"read_media":true}`))
	t.Logf("%+v", got)
	if got.Problem != "" || got.TestedAt == "" || !strings.HasPrefix(got.Film, "Test Film") {
		t.Fatalf("the test gave %+v, not numbers for the streamed film", got)
	}
	for _, m := range got.Measures {
		if m.Value == "" || m.Compare != nil {
			t.Errorf("%s is %+v", m.ID, m)
		}
		whole := 0.0
		for _, part := range m.Parts {
			whole += part.Share
		}
		if m.ID != "fetch" && math.Abs(whole-1) > 0.001 {
			t.Errorf("the parts of %s add up to %v: %+v", m.ID, whole, m.Parts)
		}
	}
	if after := read(p.ask(t, "GET", "/api/performance", "", "")); after.TestedAt != got.TestedAt || after.Running {
		t.Errorf("Croft remembers %+v", after)
	}
}
