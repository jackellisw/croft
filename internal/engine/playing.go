package engine

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/jackellisw/croft/internal/pack"
)

// A Manner is how a device gets a film.
type Manner string

// The ways. Direct means that the device gets the file as it is.
const (
	Direct    Manner = "direct"
	Converted Manner = "converted"
	// CantTell means that something plays, and Croft can't tell which way.
	CantTell Manner = "unknown"
)

var address = regexp.MustCompile(`\d+\.\d+\.\d+\.\d+`)

// A Play is a film that a device plays right now. It never says who watches, or
// from which address.
type Play struct {
	Container string `json:"container"`
	App       string `json:"app"`
	Device    string `json:"device"`
	Title     string `json:"title"`
	Way       Manner `json:"way"`
	// Why holds the app's reasons for converting the film. It can be empty.
	Why []string `json:"why,omitempty"`
}

// playing asks every app that can tell what it plays. An app that doesn't
// answer is left out, because its checks already say so.
func (p planner) playing(ctx context.Context) []Play {
	found := make([][]Play, len(p.apps))
	var all sync.WaitGroup
	for i, a := range p.apps {
		all.Go(func() { found[i] = p.playingIn(ctx, a) })
	}
	all.Wait()
	return slices.Concat(found...)
}

func (p planner) playingIn(ctx context.Context, a app) []Play {
	k := a.pack.Playing
	c := p.clients[a.container.Name]
	if k == nil || c == nil || !a.container.State.Running {
		return nil
	}
	doc, failed := c.ask(ctx, a.pack.Calls[k.Call])
	if failed != nil {
		return nil
	}
	hide := hider([]string{c.key(ctx).key})
	show := func(text string) string { return shorten(hide(clean(text))) }
	items, _ := list(doc, k.Each)
	var plays []Play
	for _, item := range items {
		if all(k.Only, item) != yes {
			continue
		}
		play := Play{Container: a.container.Name, App: a.name, Device: "Unnamed device", Way: mannerOf(k, item)}
		for _, at := range slices.Backward(k.Device) {
			// Some devices have no name, and the app gives their address instead.
			if name := first(item, at); name != "" && !address.MatchString(name) && net.ParseIP(name) == nil {
				play.Device = show(name)
			}
		}
		for _, sentence := range slices.Backward(k.Title) {
			if title, err := fillIn(sentence, item, func(text string) string { return text }); err == nil {
				play.Title = show(title)
			}
		}
		if play.Way == Converted {
			for _, why := range reasons(k.Why, item) {
				play.Why = append(play.Why, show(why))
			}
		}
		plays = append(plays, play)
	}
	return plays
}

func mannerOf(k *pack.Playing, item any) Manner {
	for _, t := range k.Converted {
		if passes, _ := count(t, item); passes > 0 {
			return Converted
		}
	}
	for _, t := range k.Direct {
		if passes, values := count(t, item); passes == 0 || passes < values {
			return CantTell
		}
	}
	return Direct
}

// count applies a test to each value at its place, which can be in a list.
func count(t pack.Test, item any) (passes, values int) {
	found := every(item, t.At)
	t.At = "."
	for _, value := range found {
		if test(&t, value) == yes {
			passes++
		}
	}
	return passes, len(found)
}

// reasons puts the app's reasons in plain words. It passes on one that the pack
// doesn't know.
func reasons(places []pack.Why, item any) []string {
	var found []string
	for _, w := range places {
		for _, reason := range every(item, w.At) {
			say, known := w.Words[reason]
			if !known {
				say = fmt.Sprintf("Reason: %s", strings.TrimSpace(reason))
			}
			if say != "" && !slices.Contains(found, say) {
				found = append(found, say)
			}
		}
	}
	return found
}
