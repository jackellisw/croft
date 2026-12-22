package pages

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/pack"
)

// mostPlays is how many devices the page shows.
const mostPlays = 6

// Played is something that Croft saw playing.
type Played struct {
	engine.Play
	At time.Time `json:"at"`
}

// A SpeedTest is one test, or why it gave no numbers.
type SpeedTest struct {
	engine.Speed
	Problem string `json:"problem,omitempty"`
}

// Performance says what Croft knows about speed. It measures nothing.
func (p Pages) Performance(ctx context.Context) (api.Performance, error) {
	tests, err := p.Tests(ctx)
	if err != nil {
		return api.Performance{}, err
	}
	stack, err := p.stack(ctx)
	if err != nil {
		return api.Performance{}, err
	}
	return p.performance(ctx, stack, tests)
}

// TestSpeed runs the speed test, and answers like Performance.
func (p Pages) TestSpeed(ctx context.Context) (api.Performance, error) {
	tests, err := p.Tests(ctx)
	if err != nil {
		return api.Performance{}, err
	}
	stack, err := p.stack(ctx)
	if err != nil {
		return api.Performance{}, err
	}
	server := mediaServer(stack)
	if server == "" {
		return api.Performance{}, api.Refusal(noServer)
	}
	cfg, err := p.Reading()
	if err != nil {
		return api.Performance{}, err
	}
	var worked []engine.Speed
	for _, t := range tests {
		if t.Problem == "" {
			worked = append(worked, t.Speed)
		}
	}
	if p.Warmer != nil {
		defer p.Warmer.Pause()() // Two readers at once would spoil the numbers.
	}
	speed, err := engine.MeasureSpeed(ctx, cfg, worked)
	test := SpeedTest{Speed: speed}
	var no engine.Refusal
	if errors.As(err, &no) {
		test = SpeedTest{Speed: engine.Speed{At: time.Now().UTC(), Container: server}, Problem: string(no)}
	} else if err != nil {
		return api.Performance{}, err
	}
	if err := p.Keep(ctx, test); err != nil {
		log.Print("croft couldn't remember a speed test: ", err)
	}
	return p.performance(ctx, stack, append([]SpeedTest{test}, tests...))
}

func (p Pages) stack(ctx context.Context) (engine.Stack, error) {
	cfg, err := p.Configure()
	if err != nil {
		return engine.Stack{}, err
	}
	return engine.StackOf(ctx, cfg)
}

const noServer = "Croft found no media server to test with."

func mediaServer(stack engine.Stack) string {
	for _, a := range stack.Apps {
		if a.Job == pack.MediaServer {
			return a.Container
		}
	}
	return ""
}

func (p Pages) performance(ctx context.Context, stack engine.Stack, tests []SpeedTest) (api.Performance, error) {
	here := func(container string) bool {
		return slices.ContainsFunc(stack.Apps, func(a engine.App) bool { return a.Container == container })
	}
	plays, err := p.Plays(ctx)
	if err != nil {
		return api.Performance{}, err
	}
	streams := slices.ContainsFunc(stack.Apps, func(a engine.App) bool { return a.Job == pack.StreamMount || a.Source.Streams() })
	found := api.Performance{Costs: costs(streams), Measures: untested(streams), Saw: []string{}, Plays: []api.Play{}, Tips: []api.Tip{}}
	if mediaServer(stack) == "" {
		found.CantTest = noServer
	}
	for _, play := range plays {
		if here(play.Container) && len(found.Plays) < mostPlays {
			found.Plays = append(found.Plays, api.Play{Device: play.Device, App: play.App, Title: play.Title, Way: string(play.Way), Why: strings.Join(play.Why, ". "), At: play.At})
		}
	}
	tests = slices.DeleteFunc(slices.Clone(tests), func(t SpeedTest) bool { return !here(t.Container) })
	var last *engine.Speed
	if len(tests) > 0 {
		found.Problem = tests[0].Problem
	}
	if i := slices.IndexFunc(tests, func(t SpeedTest) bool { return t.Problem == "" }); i >= 0 {
		last = &tests[i].Speed
		found.TestedAt, found.Film, found.Saw = &last.At, last.Film, saw(*last)
		found.Measures = p.measures(*last)
	}
	m := p.Machine(stack.Disks)
	found.Machine, found.Tips = facts(m), append(found.Tips, tips(m.Network, last)...)
	if p.Speeds != nil {
		now, err := p.Speeds(ctx)
		if err != nil {
			return api.Performance{}, err
		}
		found.Speed, found.Tips = speed(now, m), append(p.moreConnections(ctx, now), found.Tips...)
	}
	return found, nil
}

func costs(streams bool) string {
	if streams {
		return "About 600 MB from your provider. Apps that read ahead can use more."
	}
	return "Reads about 260 MB from your disk"
}

func untested(streams bool) []api.Measure {
	return []api.Measure{
		{ID: "start", Name: "Start", Line: "Until the first bytes arrive", Parts: []api.Share{}},
		{ID: "skip", Name: "Skip", Line: "To any place in the film", Parts: []api.Share{}},
		{ID: "fetch", Name: "Fetch", Line: fetchLine(streams), Parts: []api.Share{}},
	}
}

func fetchLine(streams bool) string {
	if streams {
		return "One long read from your provider"
	}
	return "One long read from your disk"
}

func (p Pages) measures(s engine.Speed) []api.Measure {
	streamed := s.Place != engine.Disk
	list := untested(streamed)
	start, skip, fetch := &list[0], &list[1], &list[2]
	start.Value, start.Parts = divide(s.First, s.StartParts())
	start.So = "A later read took " + sayLike(s.First, s.Later) + "."
	skip.Value, skip.Parts = divide(s.Skip, s.SkipParts())
	skip.So = "The slowest of three took " + sayLike(s.Skip, s.Slowest) + "."
	if s.Mbit > 0 {
		fetch.Value = bits(s.Mbit)
	}
	// The reference is about streamed films, so a disk has nothing to compare with.
	if r := p.Reference; r != nil && streamed {
		start.Compare = compare(r.Machine, milliseconds(r.StartMS), r.StartMS/ms(s.First))
		skip.Compare = compare(r.Machine, milliseconds(r.SkipMS), r.SkipMS/ms(s.Skip))
		if s.Mbit > 0 {
			fetch.Compare = compare(r.Machine, bits(r.Fetch), s.Mbit/r.Fetch)
		}
	}
	return list
}

func compare(name, value string, score float64) *api.Compare {
	return &api.Compare{Machine: name, Value: value, Score: min(1, score), Fast: score >= 0.5}
}

func ms(d time.Duration) float64 { return float64(max(d, 1)) / float64(time.Millisecond) }

func milliseconds(n float64) string { return say(time.Duration(n * float64(time.Millisecond))) }

// unit is the smallest step in which a time is shown.
func unit(whole time.Duration) time.Duration {
	if whole.Round(time.Millisecond) < time.Second {
		return time.Millisecond
	}
	return 100 * time.Millisecond
}

func say(d time.Duration) string { return sayIn(unit(d), max(1, int64(d.Round(unit(d))/unit(d)))) }

// sayLike shows a time next to another one, in the same unit.
func sayLike(other, d time.Duration) string {
	step := max(unit(other), unit(d))
	return sayIn(step, int64(d.Round(step)/step))
}

func sayIn(unit time.Duration, steps int64) string {
	switch {
	case steps == 0 && unit == time.Millisecond:
		return "under 1 ms"
	case steps == 0:
		return "under 0.1 s"
	case unit == time.Millisecond:
		return fmt.Sprintf("%d ms", steps)
	default:
		return fmt.Sprintf("%.1f s", float64(steps)/10)
	}
}

// divide shows a time and its parts. The parts are rounded so that the numbers
// on the page still add up.
func divide(whole time.Duration, shares []engine.Share) (string, []api.Share) {
	step := unit(whole)
	steps := max(1, int64(whole.Round(step)/step))
	left := steps
	counts, rest := make([]int64, len(shares)), make([]int, len(shares))
	exact := func(i int) float64 { return float64(steps) * float64(shares[i].Took) / float64(max(whole, 1)) }
	for i := range shares {
		counts[i], rest[i] = int64(exact(i)), i
		left -= counts[i]
	}
	slices.SortStableFunc(rest, func(a, b int) int {
		return cmp.Compare(exact(b)-math.Floor(exact(b)), exact(a)-math.Floor(exact(a)))
	})
	for _, i := range rest[:min(int(max(left, 0)), len(rest))] {
		counts[i]++
	}
	parts := []api.Share{}
	for i, s := range shares {
		parts = append(parts, api.Share{Name: s.Name, Share: float64(s.Took) / float64(max(whole, 1)), Value: sayIn(step, counts[i])})
	}
	return sayIn(step, steps), parts
}

// bits shows a speed in Mbit/s.
func bits(speed float64) string {
	if speed >= 1000 {
		return gigabits(speed) + " Gbit/s"
	}
	if speed < 10 {
		return strconv.FormatFloat(math.Round(speed*10)/10, 'f', -1, 64) + " Mbit/s"
	}
	return fmt.Sprintf("%.0f Mbit/s", speed)
}

func gigabits(speed float64) string {
	return strconv.FormatFloat(math.Round(speed/100)/10, 'f', -1, 64)
}

// saw says how Croft got the numbers.
func saw(s engine.Speed) []string {
	list := []string{
		"Croft read parts of " + s.Film + " through " + s.App + ", as the file is and not converted.",
		"Start and skip are the time until the first 64 KB arrived. The picture comes a little later, and Croft can't see that.",
		"Start is the first read, from the start of the film. The later read was at a new place, while the connections were still open.",
		"Skip is the middle one of three more places.",
	}
	if s.Mount > 0 {
		where := "from the mount"
		if s.Place == engine.Disk {
			where = "from the disk"
		}
		list = append(list, fmt.Sprintf("Three other places, read %s without %s, took %s in the middle one.", where, s.App, say(s.Mount)))
	}
	if s.Place != engine.Disk {
		list = append(list, "Croft can't measure your provider alone, so its time is in the part of the apps that stream.")
	}
	return append(append(list, s.Notes...), fmt.Sprintf("Croft asked for %d MB in all, and no place twice.", s.Read/1e6))
}

func facts(m machine.Machine) []api.Fact {
	list := []api.Fact{}
	network := ""
	if m.Network.Wireless {
		network = "Wi-Fi"
	} else if m.Network.Speed > 0 {
		network = bits(float64(m.Network.Speed))
	}
	for _, f := range []api.Fact{{Name: "Processor", Value: m.Processor}, {Name: "Memory", Value: m.Memory}, {Name: "Disk", Value: m.Disk}, {Name: "Network", Value: network}} {
		if f.Value != "" {
			list = append(list, f)
		}
	}
	return list
}

// tips lists only what Croft can prove by looking.
func tips(n machine.Network, last *engine.Speed) []api.Tip {
	if n.Speed <= 0 || n.Port <= n.Speed {
		return nil
	}
	tip := api.Tip{
		ID: "network", Title: "Network runs at " + gigabits(float64(n.Speed)) + " of " + gigabits(float64(n.Port)) + " Gbit/s",
		Line: "Your cable, switch or router sets the limit",
	}
	if last != nil && last.Place != engine.Disk && last.Mbit > 0 {
		used := last.Mbit / float64(n.Speed)
		if used < 0.5 {
			return nil // Something else is slower, so a faster link would change nothing.
		}
		if used >= 0.8 {
			tip.Helps = "Fetch"
		}
	}
	return []api.Tip{tip}
}
