package handoff

import (
	"fmt"
	"slices"
	"testing"
)

func TestUseful(t *testing.T) {
	var chatter []string
	for i := range 50 {
		chatter = append(chatter, fmt.Sprintf("2026-12-21T21:00:%02d.123456789Z all is well with %c%c", i, 'a'+i%26, 'a'+i/26))
	}
	tests := []struct {
		name       string
		log        []string
		most       int
		want, last string
	}{
		{"an old error stays", append([]string{"2026-12-21T20:00:00.5Z Connection refused"}, chatter...), 3, "2026-12-21T20:00:00Z Connection refused", "2026-12-21T21:00:49Z"},
		{"the same error counts once", []string{"timed out after 12 ms", "timed out after 90 ms", "timed out after 7 ms"}, 3, "(3 times, this is the last) timed out after 7 ms", ""},
		{"empty lines don't count", []string{"", "2026-12-21T21:00:00Z ", "ready"}, 3, "ready", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := useful(test.log, test.most)
			if len(got) == 0 || len(got) > test.most || got[0] != test.want {
				t.Fatalf("got %q, want %q first", got, test.want)
			}
			if test.last != "" && got[len(got)-1][:len(test.last)] != test.last {
				t.Errorf("the last line is %q", got[len(got)-1])
			}
		})
	}
	errors := []string{"error a", "error b", "error c", "error d", "goodbye"}
	if got := useful(errors, 3); !slices.Equal(got, []string{"error c", "error d", "goodbye"}) {
		t.Errorf("got %q, want room for the last line of any kind", got)
	}
}
