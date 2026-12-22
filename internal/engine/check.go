package engine

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// check asks one question from a pack.
func (p planner) check(ctx context.Context, a app, c *client, k pack.Check) answer {
	if k.Read != "" && !p.cfg.ReadMedia {
		return answer{status: pack.Unknown, say: "Croft hasn't tested playback on " + a.name + ". The test reads part of a real file, which can use data from your provider."}
	}
	doc, failed := c.ask(ctx, a.pack.Calls[k.Call])
	if failed != nil {
		if unclear, ok := failed.unclear(c); ok {
			return unclear
		}
		if len(k.After) == 0 {
			return answer{pack.Broken, fill(k.Broken, nil), []string{failed.reason}}
		}
		return answer{pack.Unknown, "Croft didn't get an answer from " + a.name + ".", []string{failed.reason}}
	}
	items := []any{doc}
	if k.Each != "" {
		var ok bool
		if items, ok = list(doc, k.Each); !ok {
			return confused(a, k)
		}
	}
	if k.Only != nil {
		var kept []any
		for _, item := range items {
			switch test(k.Only, item) {
			case missing:
				return confused(a, k)
			case yes:
				kept = append(kept, item)
			}
		}
		items = kept
	}
	if len(items) == 0 {
		return answer{status: k.Empty.Status, say: k.Empty.Say}
	}
	switch {
	case k.Paths != "":
		return p.pathsVisible(ctx, a, k, items)
	case k.Read != "":
		return readable(ctx, a, c, k, items[0])
	default:
		return judge(a, k, items)
	}
}

// judge applies the check's test to every item.
func judge(a app, k pack.Check, items []any) answer {
	var failed any
	passes, fails, unsure := 0, 0, 0
	for _, item := range items {
		switch test(k.Must, item) {
		case yes:
			passes++
		case no:
			if fails == 0 {
				failed = item
			}
			fails++
		case missing:
			unsure++
		}
	}
	broken := fails > 0
	if k.Enough == "one" {
		broken = passes == 0 && unsure == 0
	}
	switch {
	case broken:
		return answer{status: pack.Broken, say: fill(k.Broken, failed)}
	case unsure > 0 && (k.Enough == "" || passes == 0):
		return confused(a, k)
	default:
		return answer{status: pack.OK, say: fill(k.OK, items[0])}
	}
}

// pathsVisible checks that the container's view of each folder leads somewhere.
func (p planner) pathsVisible(ctx context.Context, a app, k pack.Check, items []any) answer {
	for _, item := range items {
		paths, ok := list(item, k.Paths)
		if !ok {
			return confused(a, k)
		}
		for _, value := range paths {
			inside := fmt.Sprint(value)
			host, ok := a.hostPath(inside)
			if !ok {
				return answer{pack.Unknown, "Croft can't see every folder that " + a.name + " uses.", []string{clean(inside) + " isn't shared with this machine."}}
			}
			state := p.cfg.Probe(ctx, host)
			evidence := []string{fmt.Sprintf("%s in the container is %s on this machine, and it is %s. Croft worked this out from the host.", clean(inside), clean(host), state)}
			switch state {
			case mounts.Live:
			case mounts.Denied, mounts.Failed:
				return answer{pack.Unknown, "Croft can't look inside every folder that " + a.name + " uses.", evidence}
			default:
				return answer{pack.Broken, fill(k.Broken, item), evidence}
			}
		}
	}
	return answer{status: pack.OK, say: fill(k.OK, items[0])}
}

// readable reads the start and the middle of one file through the app.
func readable(ctx context.Context, a app, c *client, k pack.Check, item any) answer {
	if failed := c.readFile(ctx, a.pack.Calls[k.Read], item); failed != nil {
		if unclear, ok := failed.unclear(c); ok {
			return unclear
		}
		return answer{pack.Broken, fill(k.Broken, item), []string{failed.reason}}
	}
	return answer{status: pack.OK, say: fill(k.OK, item)}
}

func confused(a app, k pack.Check) answer {
	return answer{pack.Unknown, "Croft doesn't understand an answer from " + a.name + ".", []string{"The " + k.ID + " check needs a value that wasn't there."}}
}

type verdict int

const (
	missing verdict = iota
	yes
	no
)

func test(t *pack.Test, item any) verdict {
	value, found := lookup(item, t.At)
	same := func(want any) bool { return fmt.Sprint(want) == fmt.Sprint(value) }
	pass := false
	switch {
	case t.Exists:
		pass = found && value != nil && value != ""
	case !found:
		return missing
	case t.Is != nil:
		pass = same(t.Is)
	case t.In != nil:
		pass = slices.ContainsFunc(t.In, same)
	case t.NotIn != nil:
		pass = !slices.ContainsFunc(t.NotIn, same)
	}
	if pass {
		return yes
	}
	return no
}
