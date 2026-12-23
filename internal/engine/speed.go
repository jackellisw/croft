package engine

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const (
	// bite is how much of a film a small read takes.
	bite = 64 << 10
	// mostSteady is the most that the long read takes.
	mostSteady = 256 << 20
	// smallest is the size of a film with room for reads that stay apart.
	smallest = 4 << 20
	// tries is how many films to open before Croft gives up on finding a large one.
	tries = 3
	// places is how many small reads there are after the first one.
	places = 7
	// quiet is how long after a test the next one still finds things awake.
	quiet = 10 * time.Minute
)

// Tests make these shorter.
var (
	longRead  = 15 * time.Second
	wholeTest = 2 * time.Minute
)

// A Speed is what one speed test measured. Each time is how long it took until
// the first bytes of a part had arrived.
type Speed struct {
	At        time.Time `json:"at"`
	Container string    `json:"container"`
	App       string    `json:"app"`
	Film      string    `json:"film"`
	// File tells this film from others without saying where it is.
	File string `json:"file"`
	// Place is where the film lives: Disk, or the container with the mount.
	Place string `json:"place"`
	// Behind names what the media server read from.
	Behind []string `json:"behind"`
	// First is the start of the film, which nothing had read in this test.
	First time.Duration `json:"first"`
	// Later is another place, right after it, with the connections still open.
	Later time.Duration `json:"later"`
	// Skip is the middle one of three more places, and Slowest the slowest.
	Skip    time.Duration `json:"skip"`
	Slowest time.Duration `json:"slowest"`
	// Mount is the middle one of three places, read without the media server.
	// It is zero if Croft couldn't read there.
	Mount time.Duration `json:"mount,omitempty"`
	// Mbit is the speed of the long read in Mbit/s, or zero if it broke off.
	Mbit float64 `json:"mbit,omitempty"`
	// Read is how many bytes Croft asked for in all.
	Read int64 `json:"read"`
	// Notes are things to know about the numbers.
	Notes []string `json:"notes,omitempty"`
}

// A Share is a part of a time.
type Share struct {
	Name string
	Took time.Duration
}

// StartParts divides the time of the first read. The parts add up to it.
func (s Speed) StartParts() []Share {
	if s.First <= s.Later {
		return s.split(s.First)
	}
	return append(s.split(s.Later), Share{"Only the first time", s.First - s.Later})
}

// SkipParts divides the time of a skip. The parts add up to it.
func (s Speed) SkipParts() []Share { return s.split(s.Skip) }

// split tells the media server's part from what is behind it, if the numbers can.
func (s Speed) split(whole time.Duration) []Share {
	if s.Mount <= 0 || s.Mount >= whole {
		return []Share{{and(append(slices.Clone(s.Behind), s.App)), whole}}
	}
	return []Share{{and(s.Behind), s.Mount}, {s.App, whole - s.Mount}}
}

func and(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// MeasureSpeed reads parts of one film, which can cost the user money, so
// somebody has to ask for it. before holds the earlier tests. An error for the
// person is a Refusal.
func MeasureSpeed(ctx context.Context, cfg Config, before []Speed) (Speed, error) {
	if !cfg.ReadMedia {
		return Speed{}, errors.New("nobody allowed Croft to read a film")
	}
	limited, cancel := context.WithTimeout(ctx, wholeTest)
	defer cancel()
	found, err := measureSpeed(limited, cfg, before)
	if ctx.Err() != nil {
		return Speed{}, ctx.Err()
	}
	if err != nil && limited.Err() != nil {
		return Speed{}, Refusal("The test took too long, so Croft stopped it.")
	}
	return found, err
}

func measureSpeed(ctx context.Context, cfg Config, before []Speed) (Speed, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Speed{}, err
	}
	films, err := p.filmsToRead(ctx, before)
	if err != nil {
		return Speed{}, err
	}
	for _, a := range p.apps {
		p.clients[a.container.Name] = cmp.Or(p.clients[a.container.Name], p.newClient(a))
	}
	busy := len(p.playing(ctx)) > 0
	for i, f := range films[:min(len(films), tries)] {
		found, err := f.measure(ctx, cfg)
		if errors.Is(err, errSmall) {
			continue
		}
		if err != nil {
			return Speed{}, err
		}
		found.Notes = append([]string{aboutBefore(busy, i > 0, before)}, found.Notes...)
		if f.again {
			found.Notes = append(found.Notes, "An earlier test read the start of this film, so a copy of it may have answered.")
		}
		return found, nil
	}
	return Speed{}, Refusal("The films that Croft tried are too small to test with.")
}

// aboutBefore says whether the first read came after a quiet spell.
func aboutBefore(busy, tried bool, before []Speed) string {
	switch {
	case busy:
		return "Something was already playing, so the numbers can be worse than usual."
	case tried || slices.ContainsFunc(before, func(s Speed) bool { return time.Since(s.At) < quiet }):
		return "Croft read from a film a few minutes before. After a quiet time, a start can take longer."
	default:
		return "Croft can't tell whether it was quiet before the test. After a quiet time, a start can take longer."
	}
}

// A candidate is a film that the test can read.
type candidate struct {
	client *client
	call   pack.Call
	item   any
	title  string
	trail  trail
	behind []string
	id     string
	// again means that an earlier test read its start, and newest that the
	// playback test reads it.
	again, newest bool
}

// filmsToRead lists films, the best one to test first. That is a streamed one
// that nothing has read before.
func (p planner) filmsToRead(ctx context.Context, before []Speed) ([]candidate, error) {
	var films []candidate
	var why string
	for _, a := range p.apps {
		i := slices.IndexFunc(a.pack.Checks, func(k pack.Check) bool { return k.Read != "" })
		if a.pack.Job != pack.MediaServer || i < 0 || p.main != "" && p.main != a.container.Name {
			continue
		}
		if !a.container.State.Running {
			why = cmp.Or(why, a.name+" isn't running.")
			continue
		}
		c, k := p.newClient(a), a.pack.Checks[i]
		p.clients[a.container.Name] = c
		items, early := p.items(ctx, a, c, k)
		if early != nil {
			why = cmp.Or(why, hider([]string{c.key(ctx).key})(early.say))
			continue
		}
		why = cmp.Or(why, "Croft couldn't find a film to test with.")
		for i, item := range items[:min(len(items), newest)] {
			f := candidate{client: c, call: a.pack.Calls[k.Read], item: item, trail: p.follow(ctx, a, first(item, k.File)), newest: i == 0}
			if f.trail.host == "" {
				continue
			}
			f.title, f.behind, f.id = p.titleOf(ctx, a, c, item), p.sourcesOf(f.trail.place), fingerprint(a.container.Name, first(item, k.File))
			f.again = slices.ContainsFunc(before, func(s Speed) bool { return s.File == f.id })
			films = append(films, f)
		}
	}
	if len(films) == 0 {
		return nil, Refusal(cmp.Or(why, "Croft found no media server to test with."))
	}
	slices.SortStableFunc(films, func(a, b candidate) int { return a.rank() - b.rank() })
	return films, nil
}

func (f candidate) rank() int {
	rank := 0
	for i, bad := range []bool{f.newest, f.again, f.trail.place == Disk} {
		if bad {
			rank += 1 << i
		}
	}
	return rank
}

func (p planner) titleOf(ctx context.Context, a app, c *client, item any) string {
	title, year := "", ""
	if how := a.pack.Follows(pack.Film); how != nil {
		if len(how.Titles) > 0 {
			title = first(item, how.Titles[0])
		}
		if year = first(item, how.Year); how.Year == "" || len(year) < 4 {
			year = ""
		}
	}
	if title == "" {
		return "a film"
	}
	if year != "" {
		title += " (" + year[:4] + ")"
	}
	return shorten(hider([]string{c.key(ctx).key})(clean(title)))
}

// sourcesOf names the apps that a film comes through before the media server.
func (p planner) sourcesOf(place string) []string {
	if place == Disk {
		return []string{"Disk"}
	}
	var names []string
	for _, a := range p.apps {
		if a.container.Name != place {
			continue
		}
		names = append(names, a.name)
		for _, b := range p.apps {
			if b.pack.Source.Streams() && !a.pack.Source.Streams() && !b.provides() {
				names = append(names, b.name)
			}
		}
	}
	return names
}

func fingerprint(container, file string) string {
	sum := sha256.Sum256([]byte(container + "\x00" + file))
	return hex.EncodeToString(sum[:8])
}

var errSmall = errors.New("the film is too small")

// measure reads the film. No read touches a place that another one did.
func (f candidate) measure(ctx context.Context, cfg Config) (Speed, error) {
	a := f.client.app
	s := Speed{At: time.Now().UTC(), Container: a.container.Name, App: a.name, Film: f.title, File: f.id, Place: f.trail.place, Behind: f.behind}
	var size int64
	small := func(offset int64) (time.Duration, error) {
		start := time.Now()
		whole, failed := f.client.readAt(ctx, f.call, f.item, offset, bite)
		if failed != nil {
			return 0, f.failed(failed)
		}
		size = whole
		s.Read += min(bite, whole)
		return time.Since(start), nil
	}
	var err error
	if s.First, err = small(0); err != nil {
		return Speed{}, err
	}
	if size < smallest {
		return Speed{}, errSmall
	}
	spots := placesIn(size)
	if s.Later, err = small(spots[0]); err != nil {
		return Speed{}, err
	}
	var skips []time.Duration
	for _, spot := range spots[1:4] {
		took, err := small(spot)
		if err != nil {
			return Speed{}, err
		}
		skips = append(skips, took)
	}
	slices.Sort(skips)
	s.Skip, s.Slowest = skips[1], skips[2]
	f.readMount(ctx, cfg, &s, spots[4:], size)
	f.readLong(ctx, &s, size)
	return s, nil
}

func (f candidate) failed(why *failure) error {
	say := f.client.app.name + " couldn't read " + f.title + ". " + why.reason
	return Refusal(hider([]string{f.client.found.key})(say))
}

// placesIn picks places in the first half of a film, in no order, with room
// between them for an app that reads ahead.
func placesIn(size int64) []int64 {
	from := size / 20
	slot := (size/2 - from) / places
	var spots []int64
	for _, i := range rand.Perm(places) { //nolint:gosec // Only a cache must not guess these.
		spots = append(spots, from+int64(i)*slot+rand.Int64N(slot/2)) //nolint:gosec // The same.
	}
	return spots
}

// readMount reads the same film without the media server.
func (f candidate) readMount(ctx context.Context, cfg Config, s *Speed, spots []int64, size int64) {
	together := " So the time of " + and(append(slices.Clone(s.Behind), s.App)) + " is shown together."
	var times []time.Duration
	for _, spot := range spots {
		part, state := cfg.ReadPart(ctx, f.trail.host, spot, bite)
		if state == mounts.Denied {
			s.Notes = append(s.Notes, "Croft isn't allowed to read the film without "+s.App+"."+together)
			return
		}
		if state != mounts.Live || part.Size != size {
			s.Notes = append(s.Notes, "Croft couldn't read the film without "+s.App+"."+together)
			return
		}
		s.Read += bite
		times = append(times, part.First)
	}
	slices.Sort(times)
	s.Mount = times[1]
	if s.Mount >= s.Skip {
		s.Notes = append(s.Notes, "Reading without "+s.App+" wasn't faster."+together)
	}
}

// readLong reads one long part from the second half, for the speed.
func (f candidate) readLong(ctx context.Context, s *Speed, size int64) {
	length := min(mostSteady, size*9/20)
	room := size*19/20 - size/2 - length
	offset := size / 2
	if room > 0 {
		offset += rand.Int64N(room) //nolint:gosec // Only a cache must not guess it.
	}
	got, took, failed := f.client.readFast(ctx, f.call, f.item, offset, length)
	s.Read += got
	if failed != nil {
		s.Notes = append(s.Notes, "The long read gave no speed. "+hider([]string{f.client.found.key})(failed.reason))
		return
	}
	s.Mbit = float64(got-bite) * 8 / 1e6 / took.Seconds()
}

// readFast reads one long part, and stops after longRead. got is everything
// that arrived, and took how long all but the first bite of it needed.
func (c *client) readFast(ctx context.Context, call pack.Call, item any, offset, length int64) (got int64, took time.Duration, failed *failure) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	waiting := time.AfterFunc(readTimeout, cancel)
	defer waiting.Stop()
	_, body, failed := c.openAt(ctx, call, item, offset, length)
	if failed != nil {
		return 0, 0, failed
	}
	defer func() { _ = body.Close() }()
	if got, err := io.CopyN(io.Discard, body, bite); err != nil {
		return got, 0, &failure{reason: fmt.Sprintf("It stopped after %d bytes.", got)}
	}
	waiting.Stop()
	start := time.Now()
	end := time.AfterFunc(longRead, cancel)
	defer end.Stop()
	more, err := io.Copy(io.Discard, body)
	took = time.Since(start)
	got = more + bite
	if took < longRead && (err != nil || got < length) || more == 0 || took <= 0 {
		return got, took, &failure{reason: fmt.Sprintf("It stopped after %d of %d bytes.", got, length)}
	}
	return got, took, nil
}
