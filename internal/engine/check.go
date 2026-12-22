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
	items, early := p.items(ctx, a, c, k)
	if early != nil {
		return *early
	}
	return judge(a, k, items)
}

// items gets what a check looks at. When there is nothing to look at, it returns the answer instead.
func (p planner) items(ctx context.Context, a app, c *client, k pack.Check) ([]any, *answer) {
	doc, failed := c.ask(ctx, a.pack.Calls[k.Call])
	if failed != nil {
		if unclear, ok := failed.unclear(c); ok {
			return nil, &unclear
		}
		if len(k.After) == 0 {
			return nil, &answer{status: pack.Broken, down: true, say: fill(k.Broken, nil), evidence: []string{failed.reason}, fix: a.readLogs()}
		}
		return nil, &answer{status: pack.Unknown, say: "Croft didn't get an answer from " + a.name + ".", evidence: []string{failed.reason}}
	}
	items := []any{doc}
	if k.Each != "" {
		var ok bool
		if items, ok = list(doc, k.Each); !ok {
			return nil, confused(a, k)
		}
	}
	if len(k.Only) > 0 {
		var kept []any
		for _, item := range items {
			switch all(k.Only, item) {
			case missing:
				return nil, confused(a, k)
			case yes:
				kept = append(kept, item)
			}
		}
		items = kept
	}
	if len(items) == 0 {
		return nil, &answer{status: k.Empty.Status, say: k.Empty.Say}
	}
	return items, nil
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
		return answer{status: pack.Broken, down: len(k.After) == 0, say: fill(k.Broken, failed)}
	case unsure > 0 && (k.Enough == "" || passes == 0):
		return *confused(a, k)
	}
	found := answer{status: pack.OK, say: fill(k.OK, items[0])}
	if k.Note != nil {
		for _, item := range items {
			if all(k.Note.Only, item) == yes {
				found.notes = append(found.notes, fill(k.Note.Say, item))
			}
		}
	}
	return found
}

// pathsVisible checks that the container's view of each folder leads somewhere.
// It looks only at the folders inside the mount that place provides, or at the
// ones outside every mount if place is empty.
func (p planner) pathsVisible(ctx context.Context, a app, c *client, k pack.Check, place string) answer {
	none := answer{status: pack.Skipped, moot: true}
	items, early := p.items(ctx, a, c, k)
	if early != nil {
		if place != "" {
			return none // The check without a place says why.
		}
		return *early
	}
	looked := false
	for _, item := range items {
		paths, ok := list(item, k.Paths)
		if !ok {
			return *confused(a, k)
		}
		for _, value := range paths {
			inside := fmt.Sprint(value)
			host, ok := a.hostPath(inside)
			if p.mountHolding(ctx, a, host) != place {
				continue
			}
			looked = true
			if !ok {
				return answer{status: pack.Unknown, say: "Croft can't see every folder that " + a.name + " uses.", evidence: []string{clean(inside) + " isn't shared with this machine."}}
			}
			state := p.cfg.Probe(ctx, host)
			evidence := []string{fmt.Sprintf("%s in the container is %s on this machine, and it is %s. Croft worked this out from the host.", clean(inside), clean(host), state)}
			switch state {
			case mounts.Live:
			case mounts.Denied, mounts.Failed:
				return answer{status: pack.Unknown, say: "Croft can't look inside every folder that " + a.name + " uses.", evidence: evidence}
			default:
				return answer{status: pack.Broken, say: fill(k.Broken, item), evidence: evidence}
			}
		}
	}
	if !looked {
		return none
	}
	return answer{status: pack.OK, say: fill(k.OK, items[0])}
}

// mountHolding names the provider whose mount holds host, or would if it were
// up. It returns "" for a folder outside every mount.
func (p planner) mountHolding(ctx context.Context, a app, host string) string {
	for _, provider := range p.providersFor(a) {
		held := p.mountsOf(provider)
		if slices.ContainsFunc(held, func(e mounts.Entry) bool { return within(host, e.Path) }) {
			return provider.container.Name
		}
		// With no mount, a folder that should be inside it isn't there either.
		if len(held) == 0 && p.unmounted(a, host) == provider.container.Name && p.cfg.Probe(ctx, host) == mounts.Missing {
			return provider.container.Name
		}
	}
	return ""
}

func confused(a app, k pack.Check) *answer {
	return &answer{status: pack.Unknown, say: "Croft doesn't understand an answer from " + a.name + ".", evidence: []string{"The " + k.ID + " check needs a value that wasn't there."}}
}

type verdict int

const (
	missing verdict = iota
	yes
	no
)

// all applies the tests in turn, and stops at the first that doesn't pass.
func all(tests []pack.Test, item any) verdict {
	for i := range tests {
		if v := test(&tests[i], item); v != yes {
			return v
		}
	}
	return yes
}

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
