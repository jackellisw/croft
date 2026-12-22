package pages

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/pack"
)

var streaming = engine.Stack{Apps: []engine.App{
	{Container: "plays", Name: "Player", Job: pack.MediaServer},
	{Container: "mounts", Name: "Mounter", Job: pack.StreamMount},
}}

// A time that somebody could measure, from a streamed film.
func measured() engine.Speed {
	const ms = time.Millisecond
	return engine.Speed{
		At: time.Unix(1e9, 0), Container: "plays", App: "Player", Film: "Sintel (2010)", Place: "mounts", Behind: []string{"Mounter"},
		First: 1140 * ms, Later: 830 * ms, Skip: 960 * ms, Slowest: 2 * time.Second, Mount: 480 * ms, Mbit: 610, Read: 257e6,
	}
}

func answerFor(t *testing.T, p Pages, stack engine.Stack, tests ...SpeedTest) api.Performance {
	t.Helper()
	if p.Plays == nil {
		p.Plays = func(context.Context) ([]Played, error) { return nil, nil }
	}
	if p.Machine == nil {
		p.Machine = func([]string) machine.Machine { return machine.Machine{} }
	}
	got, err := p.performance(t.Context(), stack, tests)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// The numbers that a person sees must add up, whatever was measured.
func TestPartsAddUp(t *testing.T) {
	for first := time.Duration(1); first < 20*time.Second; first = first*7/5 + 3 {
		for _, mount := range []time.Duration{0, first / 7, first / 2, first - 1, 2 * first} {
			s := engine.Speed{App: "Player", Behind: []string{"Mounter"}, First: first, Later: first * 2 / 3, Skip: first / 3, Mount: mount}
			for _, whole := range []struct {
				took   time.Duration
				shares []engine.Share
			}{{s.First, s.StartParts()}, {s.Skip, s.SkipParts()}} {
				value, parts := divide(whole.took, whole.shares)
				share, total := 0.0, 0.0
				for _, p := range parts {
					share += p.Share
					total += number(t, p.Value)
				}
				if math.Abs(share-1) > 1e-6 && whole.took > 1 || math.Abs(total-number(t, value)) > 1e-6 {
					t.Fatalf("%s is shown as %s with %+v", whole.took, value, parts)
				}
			}
		}
	}
}

// number reads "1.1 s" or "40 ms" in milliseconds. "under 1 ms" adds nothing.
func number(t *testing.T, value string) float64 {
	t.Helper()
	var n float64
	var unit string
	if strings.HasPrefix(value, "under ") {
		return 0
	}
	if _, err := fmt.Sscanf(value, "%f %s", &n, &unit); err != nil {
		t.Fatalf("%q isn't a time", value)
	}
	if unit == "s" {
		return n * 1000
	}
	return n
}

func TestPerformanceShowsTheTest(t *testing.T) {
	got := answerFor(t, Pages{}, streaming, SpeedTest{Speed: measured()})
	var shown []string
	for _, m := range got.Measures {
		line := m.Name + " " + m.Value
		for _, p := range m.Parts {
			line += ", " + p.Name + " " + p.Value
		}
		shown = append(shown, strings.TrimSpace(line+" "+m.So))
		if m.Compare != nil {
			t.Errorf("%s is compared with a machine that nobody measured", m.Name)
		}
	}
	want := []string{
		"Start 1.1 s, Mounter 0.5 s, Player 0.3 s, Only the first time 0.3 s A later read took 0.8 s.",
		"Skip 960 ms, Mounter 480 ms, Player 480 ms The slowest of three took 2.0 s.",
		"Fetch 610 Mbit/s",
	}
	if strings.Join(shown, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(shown, "\n"), strings.Join(want, "\n"))
	}
}

func TestPerformanceWithoutNumbers(t *testing.T) {
	empty := func(got api.Performance) bool {
		return got.TestedAt == nil && got.Measures[0].Value+got.Measures[1].Value+got.Measures[2].Value == ""
	}
	if got := answerFor(t, Pages{}, streaming); !empty(got) || got.Problem != "" || got.CantTest != "" {
		t.Errorf("never tested: %+v", got)
	}
	failed := SpeedTest{Speed: engine.Speed{Container: "plays"}, Problem: "It failed."}
	if got := answerFor(t, Pages{}, streaming, failed); !empty(got) || got.Problem != "It failed." {
		t.Errorf("failed: %+v", got)
	}
	if got := answerFor(t, Pages{}, streaming, failed, SpeedTest{Speed: measured()}); empty(got) || got.Problem != "It failed." {
		t.Errorf("failed after one that worked: %+v", got)
	}
	other := measured()
	other.Container = "elsewhere"
	if got := answerFor(t, Pages{}, streaming, SpeedTest{Speed: other}); !empty(got) {
		t.Errorf("showed the numbers of another stack: %+v", got)
	}
	if got := answerFor(t, Pages{}, engine.Stack{Apps: streaming.Apps[1:]}); got.CantTest == "" {
		t.Error("nothing says that there is no media server")
	}
}

func TestReference(t *testing.T) {
	if own, err := OwnReference(); err != nil || own != nil {
		t.Errorf("Croft comes with %+v, %v. If somebody has measured a machine, change this test", own, err)
	}
	const whole = "machine: Test machine\nstart_ms: 570\nskip_ms: 240\nfetch: 1220\nmeasured: 2027-01-31\nhow: only in this test\n"
	r, err := ReadReference([]byte(whole))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"machine: Half\nstart_ms: 1\n", whole + "guess: 1\n"} {
		if _, err := ReadReference([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	got := answerFor(t, Pages{Reference: r}, streaming, SpeedTest{Speed: measured()}).Measures
	if c := got[0].Compare; c == nil || c.Fast != true || math.Abs(c.Score-0.5) > 1e-6 || c.Value != "570 ms" {
		t.Errorf("start is %+v", c)
	}
	if c := got[1].Compare; c == nil || c.Fast || c.Score != 0.25 {
		t.Errorf("skip is %+v", c)
	}
	disk := measured()
	disk.Place = engine.Disk
	if got := answerFor(t, Pages{Reference: r}, streaming, SpeedTest{Speed: disk}); got.Measures[0].Compare != nil {
		t.Error("compared a film on disk with a streamed one")
	}
}

func TestNetworkTip(t *testing.T) {
	at := func(mbit float64) *engine.Speed { return &engine.Speed{Place: "mounts", Mbit: mbit} }
	slow := machine.Network{Speed: 1000, Port: 2500}
	tests := []struct {
		name    string
		network machine.Network
		last    *engine.Speed
		want    string
	}{
		{"full speed", machine.Network{Speed: 2500, Port: 2500}, nil, ""},
		{"no idea what the port can do", machine.Network{Speed: 1000}, nil, ""},
		{"Wi-Fi", machine.Network{Wireless: true}, nil, ""},
		{"slower than the port", slow, nil, "Network runs at 1 of 2.5 Gbit/s|"},
		{"and the film fills it", slow, at(900), "Network runs at 1 of 2.5 Gbit/s|Fetch"},
		{"and something else is slower", slow, at(200), ""},
	}
	for _, tt := range tests {
		got := ""
		for _, tip := range tips(tt.network, tt.last) {
			got += tip.Title + "|" + tip.Helps
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestPlaysOfThisStack(t *testing.T) {
	var all []Played
	for i := range 9 {
		all = append(all, Played{Play: engine.Play{Container: []string{"plays", "elsewhere"}[i%9/8], Device: fmt.Sprint(i), Way: engine.Converted, Why: []string{"One", "Two"}}})
	}
	all = append(all[8:], all[:8]...)
	got := answerFor(t, Pages{Plays: func(context.Context) ([]Played, error) { return all, nil }}, streaming).Plays
	if len(got) != mostPlays || got[0].Device != "0" || got[0].Why != "One. Two" {
		t.Errorf("got %+v", got)
	}
}
