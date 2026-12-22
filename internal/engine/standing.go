package engine

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/pack"
)

// A standing is why an item, or a part of it, got no further in an app.
type standing struct {
	pack.Stop
	// at is its place in the pack's list.
	at int
	// entry is what the stop fitted.
	entry any
	// downloads are the entries in the queue that it is about.
	downloads []any
}

// stand finds the first stop that fits an item. The verdict is missing if a
// value that says how far the item is wasn't there.
func stand(how *pack.Follow, entry any, downloads []any) (standing, verdict) {
	for i, s := range how.Stops {
		about := []any{entry}
		if s.Queued {
			about = downloads
		}
		for _, one := range about {
			if v := all(s.Only, one); v == missing {
				return standing{}, missing
			} else if v == yes {
				found := standing{Stop: s, at: i, entry: one}
				if s.Queued {
					// Another one can have failed, and says nothing about the progress.
					found.downloads = slices.DeleteFunc(slices.Clone(downloads), func(d any) bool { return all(s.Only, d) != yes })
				}
				return found, yes
			}
		}
	}
	return standing{}, no
}

// short is the stop in a few words, with how much of the download is here.
func (s standing) short(q *pack.Queue) string {
	const place = "{progress}"
	if !strings.Contains(s.Short, place) {
		return s.Short
	}
	if done := progress(q, s.downloads); done != "" {
		return strings.ReplaceAll(s.Short, place, done)
	}
	return strings.TrimRight(strings.ReplaceAll(s.Short, place, ""), " ,")
}

// progress says how much of some downloads is here, or "" if the app doesn't say.
func progress(q *pack.Queue, downloads []any) string {
	if q == nil || q.Size == "" {
		return ""
	}
	size, left := 0.0, 0.0
	for _, d := range downloads {
		of, _ := number(first(d, q.Size))
		more, ok := number(first(d, q.Left))
		if !ok || more < 0 || more > of {
			return ""
		}
		size, left = size+of, left+more
	}
	if size <= 0 {
		return ""
	}
	return fmt.Sprintf("%d%%", int(100*(size-left)/size))
}

// A group is some missing parts that got equally far.
type group struct {
	standing
	parts int
	// name is what to call the part, if Croft knows which one it is.
	name string
}

// A tally is how many parts of an item are here, and why the others aren't.
type tally struct {
	wanted, here int
	late         []group
}

func (t tally) missing() int { return t.wanted - t.here }

// worst returns the parts that need a person most. Of the ones that are on their
// way, it returns the ones that got furthest.
func (t tally) worst() group {
	need := []pack.State{pack.Waiting, pack.Stuck, pack.Approval, pack.Failed}
	return slices.MaxFunc(t.late, func(a, b group) int {
		order := cmp.Compare(slices.Index(need, a.State), slices.Index(need, b.State))
		if order == 0 && a.State == pack.Waiting {
			order = cmp.Compare(a.at, b.at)
		}
		return order
	})
}

// alike reports whether every missing part stopped for the same reason.
func (t tally) alike() bool {
	return !slices.ContainsFunc(t.late, func(s group) bool { return s.at != t.late[0].at })
}

// say sums up in a few words why the item isn't complete.
func (t tally) say(how *pack.Follow) string {
	worst := t.worst()
	switch {
	case t.alike():
		if !worst.Queued && t.here > 0 {
			break // The search goes well for the others, so the number says more.
		}
		for _, s := range t.late[1:] {
			worst.downloads = append(slices.Clip(worst.downloads), s.downloads...)
		}
		return worst.short(how.Queue)
	case worst.State == pack.Failed || worst.State == pack.Waiting:
		return worst.short(how.Queue)
	}
	return fmt.Sprintf("%d %s missing", t.missing(), how.Parts.Word(t.missing()))
}

func number(text string) (float64, bool) {
	n, err := strconv.ParseFloat(text, 64)
	return n, err == nil
}

// counts reads how many parts of an item should be here, and how many are.
func counts(how *pack.Follow, entry any) (wanted, here int, ok bool) {
	w, sure := number(textAt(entry, how.Parts.Wanted))
	h, also := number(first(entry, how.Parts.Here))
	if !sure || !also {
		return 0, 0, false
	}
	wanted, here = int(w), int(h)
	switch all(how.Parts.While, entry) {
	case missing:
		return 0, 0, false
	case no:
		wanted = here // The app looks for nothing, so nothing is missing.
	}
	return max(wanted, here), here, true
}

// tallied works out the tally from counts alone. It can't say which part is missing.
func tallied(how *pack.Follow, entry any, downloads []any) (tally, verdict) {
	wanted, here, ok := counts(how, entry)
	if !ok {
		return tally{}, missing
	}
	t := tally{wanted: wanted, here: here}
	if t.missing() == 0 {
		return t, yes
	}
	groups := byPart(how.Queue, downloads)
	rest := t.missing()
	for _, one := range groups {
		if rest == 0 {
			break
		}
		s, v := stand(how, entry, one)
		if v != yes {
			return tally{}, missing
		}
		parts := 1
		if how.Queue.Part == "" {
			parts = rest // A download is for the whole item.
		}
		t.late, rest = append(t.late, group{standing: s, parts: parts}), rest-parts
	}
	if rest > 0 {
		s, v := stand(how, entry, nil)
		if v != yes {
			return tally{}, missing
		}
		t.late = append(t.late, group{standing: s, parts: rest})
	}
	return t, yes
}

// byPart sorts downloads by the part that they are for.
func byPart(q *pack.Queue, downloads []any) [][]any {
	if len(downloads) == 0 {
		return nil
	}
	if q.Part == "" {
		return [][]any{downloads}
	}
	at := map[string]int{}
	var groups [][]any
	for _, d := range downloads {
		part := first(d, q.Part)
		i, known := at[part]
		if !known {
			i = len(groups)
			at[part], groups = i, append(groups, nil)
		}
		groups[i] = append(groups[i], d)
	}
	return groups
}

// queueID is the number that the item's downloads name, or "" if there is no queue.
func queueID(how *pack.Follow, entry any) string {
	if how.Queue == nil {
		return ""
	}
	return first(entry, how.Queue.ItemID)
}

// queue asks an app for everything that it is downloading, by the number of the
// item. It keeps only one item's downloads, unless of is empty.
func (c *client) queue(ctx context.Context, how *pack.Follow, of string) (map[string][]any, *failure) {
	q := how.Queue
	if q == nil {
		return nil, nil
	}
	downloads := map[string][]any{}
	failed := c.visit(ctx, c.app.pack.Calls[q.Call], nil, q.Each, func(entry any) {
		id := first(entry, q.Item)
		if id != "" && (of == "" || id == of) && all(q.Only, entry) != no {
			downloads[id] = append(downloads[id], entry)
		}
	})
	return downloads, failed
}

// A part is one episode, track or volume of an item.
type part struct {
	id, name, file string
	due            time.Time
	here           bool
}

// parts asks an app for the parts of an item that somebody wants or that are
// here, with the newest first.
func (c *client) parts(ctx context.Context, how *pack.PartList, entry any) ([]part, *failure) {
	var found []part
	odd := false
	failed := c.visit(ctx, c.app.pack.Calls[how.Call], entry, how.Each, func(one any) {
		p := part{id: first(one, how.ID), name: strings.TrimSpace(fill(how.Name, one))}
		got, wanted := test(how.Got, one), all(how.Only, one)
		odd = odd || got == missing || wanted == missing
		if p.here = got == yes; p.here {
			p.file = textAt(one, how.File)
		}
		if how.Due != "" {
			p.due, _ = time.Parse(time.RFC3339, first(one, how.Due))
		}
		out := how.Due == "" || !p.due.IsZero() && !p.due.After(time.Now())
		if p.here || wanted == yes && out {
			found = append(found, p)
		}
	})
	if failed == nil && odd {
		failed = &failure{reason: "A value that says whether a part is here wasn't there.", odd: true}
	}
	slices.SortStableFunc(found, func(a, b part) int { return b.due.Compare(a.due) })
	return found, failed
}
