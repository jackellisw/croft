package engine_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

const playingRules = `playing:
  call: sessions
  each: .
  only: [{at: film.kind, is: video}]
  device: [device, program]
  title: ["{film.show}: {film.name}", "{film.name}"]
  converted: [{at: how, is: convert}]
  direct: [{at: how, is: file}]
  why:
    - at: reasons
      words: {BadSound: It can't play this sound format}
`

// watched is a healthy stack whose player has these sessions.
func watched(sessions string) *stack {
	s := healthy()
	s.extraCalls = "  sessions: {get: /sessions, effect: none}\n"
	s.checks = playingRules
	s.answers["/sessions"] = sessions
	return s
}

func TestPlays(t *testing.T) {
	play := func(device, title string, way engine.Manner, why ...string) engine.Play {
		return engine.Play{Container: "films", App: "Player", Device: device, Title: title, Way: way, Why: why}
	}
	tests := []struct {
		name, sessions string
		want           []engine.Play
	}{
		{"nothing", `[]`, nil},
		{"the file as it is", `[{"device":"TV","how":"file","film":{"kind":"video","name":"A Film"}}]`, []engine.Play{play("TV", "A Film", engine.Direct)}},
		{"a known reason", `[{"device":"Phone","how":"convert","reasons":["BadSound"],"film":{"kind":"video","name":"One","show":"A Show"}}]`, []engine.Play{play("Phone", "A Show: One", engine.Converted, "It can't play this sound format")}},
		{"a reason nobody told Croft about", `[{"device":"Phone","how":"convert","reasons":["Odd\u001b[31mThing"],"film":{"kind":"video","name":"A Film"}}]`, []engine.Play{play("Phone", "A Film", engine.Converted, "Reason: Odd[31mThing")}},
		{"a way nobody told Croft about", `[{"device":"TV","how":"magic","film":{"kind":"video","name":"A Film"}}]`, []engine.Play{play("TV", "A Film", engine.CantTell)}},
		{"no way at all", `[{"device":"TV","film":{"kind":"video","name":"A Film"}}]`, []engine.Play{play("TV", "A Film", engine.CantTell)}},
		{"music and an idle device", `[{"device":"TV","how":"file","film":{"kind":"audio","name":"A Song"}},{"device":"TV"}]`, nil},
		{"an address for a name", `[{"device":"192.0.2.7","program":"Web","how":"file","film":{"kind":"video","name":"A Film"}},{"device":"2001:db8::7","how":"file","film":{"kind":"video","name":"A Film"}}]`, []engine.Play{play("Web", "A Film", engine.Direct), play("Unnamed device", "A Film", engine.Direct)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := watched(tt.sessions).check(t).Plays; !slices.EqualFunc(got, tt.want, func(a, b engine.Play) bool { return reflect.DeepEqual(a, b) }) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestPlaysHideTheKey(t *testing.T) {
	s := watched(`[{"device":"TV right-and-long","how":"convert","reasons":["right-and-long"],"film":{"kind":"video","name":"right-and-long"}}]`)
	s.key, s.want = "right-and-long", "right-and-long"
	for _, p := range s.check(t).Plays {
		if strings.Contains(p.Device+p.Title+strings.Join(p.Why, ""), s.key) {
			t.Errorf("the key is in %+v", p)
		}
	}
}

// An app that can't say what plays isn't a problem of its own.
func TestPlaysUnanswered(t *testing.T) {
	s := watched("")
	delete(s.answers, "/sessions")
	if r := s.check(t); len(r.Plays) != 0 || len(r.Problems()) != 0 {
		t.Errorf("got %+v and %+v", r.Plays, r.Problems())
	}
}
