package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// crateRest is an app for albums. It also lists the ones that nobody wants, and
// it has a row for each form of an album.
const crateRest = `
calls:
  info: {get: /info, effect: none}
  albums: {get: /albums, effect: none}
  queue: {get: /queue, effect: none}
follow:
- call: albums
  each: .
  only: [{at: wanted, is: true}]
  ids: {crate: {at: number}}
  titles: [title]
  by: artist.name
  year: out
  got: {at: here, is: true}
  queue: {call: queue, each: ., item: of, item_id: key}
  has: "Crate saved {item}."
  lacks: {say: "Crate doesn't have {item}."}
  stops:
    - {queued: true, say: "{item} is downloading now.", short: Downloading, state: waiting}
    - {only: [{at: wanted, is: false}], say: "Crate isn't looking for {item}.", short: Crate isn't looking for it}
    - {only: [{at: out, future: true}], say: "{item} isn't out yet.", short: Not out yet, state: waiting}
    - {say: "Crate hasn't found {item} yet.", short: Nothing found yet}
`

const albums = `[
	{"key":1,"number":1,"title":"Odd Album","artist":{"name":"Odd Band"},"out":"2001-01-01T00:00:00Z","wanted":true,"here":true},
	{"key":2,"number":2,"title":"Odd Film","artist":{"name":"Odd Band"},"out":"2001-01-01","wanted":true,"here":false},
	{"key":3,"number":3,"title":"Next","artist":{"name":"Odd Band"},"out":"2999-01-01T00:00:00Z","wanted":true,"here":false},
	{"key":4,"number":4,"title":"Unwanted","artist":{"name":"Odd Band"},"out":"2003-01-01","wanted":false,"here":false},
	{"key":5,"number":5,"title":"Kept","artist":{"name":"Odd Band"},"out":"2003-01-01","wanted":false,"here":true},
	{"key":6,"number":6,"title":"Picked by hand","artist":{"name":"Odd Band"},"wanted":false,"here":false},
	{"key":7,"number":7,"title":"The Best","artist":{"name":"Odd Band"},"out":"2004-01-01","wanted":true,"here":false},
	{"key":8,"number":8,"title":"The best","artist":{"name":"Even Band"},"out":"2004-01-01","wanted":true,"here":true},
	{"key":9,"number":9,"title":"Two Forms","artist":{"name":"Odd Band"},"out":"2005-01-01","wanted":true,"here":true},
	{"key":10,"number":9,"title":"Two Forms","artist":{"name":"Odd Band"},"out":"2005-01-01","wanted":true,"here":false},
	{"key":11,"number":11,"title":"One Form","artist":{"name":"Odd Band"},"out":"2005-01-01","wanted":true,"here":true},
	{"key":12,"number":11,"title":"One Form","artist":{"name":"Odd Band"},"out":"2005-01-01","wanted":false,"here":false}]`

func withAlbums(t *testing.T) (*chain, *stack) {
	t.Helper()
	c := newChain()
	crate := &stack{key: "right", answers: map[string]string{"/info": `{"name":"crate"}`, "/albums": albums, "/queue": `[{"of":6}]`}}
	c.also, c.alsoKey = parse(t, appPack("crate", "Crate", "music-manager", crate.serveApp(t), crateRest)), "right"
	c.player.containers = append(c.player.containers, container("aaa", "test/crate", nil, ""))
	return c, crate
}

// An app that finds albums lists many that nobody wants. They stay off the page.
func TestRequestsOfAlbums(t *testing.T) {
	c, crate := withAlbums(t)
	found, err := engine.Requests(t.Context(), c.config(t))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, one := range found.Items {
		if one.Kind == pack.Album {
			got = append(got, line(one))
		}
	}
	want := []string{
		"+music Odd Film 2001 none, stuck: Nothing found yet",
		"+music Next 2999 none, waiting: Not out yet",
		"+music Picked by hand 0 none, waiting: Downloading",
		"+music The Best, Odd Band 2004 none, stuck: Nothing found yet",
		"+music Two Forms 2005 none, stuck: Nothing found yet",
		"music Odd Album 2001 none, unsure: In the library",
		"music Kept 2003 none, unsure: In the library",
		"music The best, Even Band 2004 none, unsure: In the library",
		"music One Form 2005 none, unsure: In the library",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if calls := []string{"GET /queue", "GET /albums"}; !slices.Equal(crate.calls, calls) {
		t.Errorf("Croft asked for %q, want %q", crate.calls, calls)
	}
}

func TestTraceAlbums(t *testing.T) {
	const noFurther = " any further, because it can't look for albums in Player."
	for _, tt := range []struct {
		name, title string
		kind        pack.Kind
		status      pack.Status
		say         string
		choices     []string
	}{
		{name: "it is saved", title: "odd album", status: pack.Unknown, say: "Croft can't follow Odd Album (2001)" + noFurther},
		{name: "one that nobody wants", title: "unwanted", status: engine.Stopped, say: "Crate isn't looking for Unwanted (2003)."},
		{name: "one that isn't out", title: "next", status: engine.Stopped, say: "Next (2999) isn't out yet."},
		{name: "one of two forms is here", title: "two forms", status: engine.Stopped, say: "Crate hasn't found Two Forms (2005) yet."},
		{name: "nobody wants the other form", title: "one form", status: pack.Unknown, say: "Croft can't follow One Form (2005)" + noFurther},
		{name: "a film and an album", title: "odd film", status: pack.Unknown, say: "“odd film” can mean 2 titles. Say which one, and of which kind.", choices: []string{"film Odd Film (2001)", "music Odd Film (2001)"}},
		{name: "the album", kind: pack.Album, title: "Odd Film (2001)", status: engine.Stopped, say: "Crate hasn't found Odd Film (2001) yet."},
		{name: "two that are called the same", title: "The Best (2004)", status: pack.Unknown, say: "“The Best (2004)” can mean 2 albums. Say which one, with its maker.", choices: []string{"music The Best, Odd Band (2004)", "music The best, Even Band (2004)"}},
		{name: "one of the two", title: "The Best, Odd Band (2004)", status: engine.Stopped, say: "Crate hasn't found The Best (2004) yet."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := withAlbums(t)
			found, err := engine.Trace(t.Context(), c.config(t), tt.kind, tt.title)
			if err != nil {
				t.Fatal(err)
			}
			var choices []string
			for _, one := range found.Choices {
				choices = append(choices, string(one.Kind)+" "+one.Title)
			}
			if found.Status != tt.status || found.Say != tt.say || !slices.Equal(choices, tt.choices) {
				t.Errorf("got %s %q, %q\nwant %s %q, %q", found.Status, found.Say, choices, tt.status, tt.say, tt.choices)
			}
		})
	}
}

// Two apps that share no numbers can each have a book with the same name.
func TestRequestsTellMakersApart(t *testing.T) {
	c, _ := withAlbums(t)
	other := &stack{key: "right", answers: map[string]string{"/info": `{"name":"box"}`, "/queue": "[]", "/albums": `[
		{"key":1,"number":70,"title":"Odd Album","artist":{"name":"Someone Else"},"out":"2001-01-01","wanted":true,"here":false},
		{"key":2,"number":71,"title":"Kept","artist":{"name":"The Band, Odd"},"out":"2003-01-01","wanted":true,"here":false}]`}}
	rest := strings.NewReplacer("Crate", "Box", "ids: {crate:", "ids: {box:").Replace(crateRest)
	box := parse(t, appPack("box", "Box", "music-manager", other.serveApp(t), rest))
	c.player.containers = append(c.player.containers, container("bbb", "test/box", nil, ""))
	cfg := c.config(t)
	cfg.Packs, cfg.Keys["bbb"] = append(cfg.Packs, box), "right"
	found, err := engine.Requests(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, one := range found.Items {
		if strings.HasPrefix(one.Title, "Odd Album") || strings.HasPrefix(one.Title, "Kept") {
			got = append(got, line(one))
		}
	}
	want := []string{"+music Odd Album, Someone Else 2001 none, stuck: Nothing found yet", "music Odd Album, Odd Band 2001 none, unsure: In the library", "music Kept 2003 none, unsure: In the library"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
