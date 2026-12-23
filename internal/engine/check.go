package engine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// check asks one question from a pack.
func (p planner) check(ctx context.Context, a app, c *client, k pack.Check) answer {
	if k.Listens {
		return p.listening(ctx, a, k)
	}
	found, early := p.items(ctx, a, c, k)
	var result answer
	if early != nil {
		result = *early
	} else {
		result = judge(a, k, found)
	}
	if len(k.Variables) > 0 && result.status != pack.OK {
		result.evidence = []string{"Croft looked only at the variables of container " + a.container.Name + "."}
	}
	if k.Healthy {
		result = a.tested(k, result)
	}
	return result
}

// items gets what a check looks at. When there is nothing to look at, it returns the answer instead.
func (p planner) items(ctx context.Context, a app, c *client, k pack.Check) ([]any, *answer) {
	if len(k.Variables) > 0 {
		return a.kept(k, a.set(k.Variables))
	}
	doc, failed := c.ask(ctx, a.pack.Calls[k.Call])
	if l := k.Loading; l != nil && (failed != nil && failed.status == l.Status || failed == nil && l.When != nil && test(l.When, doc) == yes) {
		return nil, &answer{status: pack.Unknown, loading: true, say: l.Say, short: l.Short}
	}
	if failed != nil {
		if r := k.Refused; r != nil && failed.refused {
			return nil, &answer{status: pack.Unknown, say: r.Say, short: r.Short, evidence: []string{failed.reason}}
		}
		if unclear, ok := failed.unclear(c); ok {
			return nil, &unclear
		}
		if len(k.After) == 0 && a.pack.API.Optional {
			return nil, &answer{status: pack.Unknown, say: "Croft can't tell whether " + a.name + " works, because its API doesn't answer.", evidence: []string{failed.reason}, fix: &Fix{Say: a.pack.API.Ask}}
		}
		if len(k.After) == 0 && a.starting() {
			return nil, &answer{status: pack.Unknown, say: a.name + " started a moment ago, and it isn't answering yet.", evidence: []string{failed.reason}}
		}
		if len(k.After) == 0 && failed.odd {
			return nil, &answer{status: pack.Unknown, say: "Something answers where " + a.name + " should be, but Croft doesn't understand it.", evidence: []string{failed.reason}}
		}
		if len(k.After) == 0 {
			return nil, &answer{status: pack.Broken, down: true, say: fill(k.Broken, nil), short: fill(k.Short.Broken, nil), evidence: []string{failed.reason}, fix: a.readLogs()}
		}
		return nil, a.silent(failed)
	}
	items := []any{doc}
	if k.Each != "" {
		var ok bool
		items, ok = list(doc, k.Each)
		if none := a.pack.Calls[k.Call].None; !ok && (none == nil || test(none, doc) != yes) {
			return nil, confused(a, k)
		}
	}
	items, early := a.kept(k, items)
	if early != nil || k.Then == "" {
		return items, early
	}
	return c.then(ctx, k, items)
}

// maxThen is how many items Croft asks an app about, one by one.
const maxThen = 20

// then asks about each item, and adds the answer to it. An item without an answer
// makes the check unknown, unless another one shows a fault.
func (c *client) then(ctx context.Context, k pack.Check, items []any) ([]any, *answer) {
	if len(items) > maxThen {
		return nil, c.app.confusing(fmt.Sprintf("The %s check found more than %d things to ask about.", k.ID, maxThen))
	}
	var known []any
	var silent *answer
	broken := false
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			return nil, confused(c.app, k)
		}
		said, failed := c.askAbout(ctx, c.app.pack.Calls[k.Then], item)
		if failed != nil {
			if silent = c.app.silent(failed); failed.refused || failed.unsent {
				unclear, _ := failed.unclear(c)
				silent = &unclear
			}
			continue
		}
		object = maps.Clone(object)
		object["answer"] = said
		known = append(known, object)
		broken = broken || test(k.Must, object) == no
	}
	if silent != nil && !broken {
		return nil, silent
	}
	return known, nil
}

// set lists the variables of a's container that are there. The values can be
// secrets, so they go no further than the tests.
func (a app) set(names []string) []any {
	var found []any
	for _, name := range names {
		if value, ok := a.container.Env[name]; ok {
			found = append(found, map[string]any{"name": name, "value": value})
		}
	}
	return found
}

// kept returns the items that a check looks at, or the answer if there are none.
func (a app) kept(k pack.Check, items []any) ([]any, *answer) {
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
		return nil, &answer{status: k.Empty.Status, say: k.Empty.Say, short: k.Short.Empty}
	}
	return items, nil
}

// listening answers a check of an app that doesn't speak HTTP.
func (p planner) listening(ctx context.Context, a app, k pack.Check) answer {
	accepts, sure := p.accepts(ctx, p.home(a.container), a.port)
	health := a.container.State.Health.Status
	evidence := []string{fmt.Sprintf("Croft tried to connect to port %d in container %s.", a.port, a.container.Name)}
	found := answer{status: pack.OK, say: fill(k.OK, nil), short: fill(k.Short.OK, nil)}
	switch {
	case accepts, !sure && health == docker.Healthy:
	case !sure:
		found = answer{status: pack.Unknown, say: "Croft can't reach " + a.name + " to ask.", evidence: evidence}
	case health == docker.Healthy:
		// It can listen on a port that Croft doesn't know about.
		found = answer{status: pack.Unknown, say: "Croft can't tell whether " + a.name + " works.", evidence: append(evidence, "Nothing answered, but the container's health test passes.")}
	case a.starting():
		found = answer{status: pack.Unknown, say: a.name + " started a moment ago, and it isn't answering yet.", evidence: evidence}
	default:
		found = answer{status: pack.Broken, down: true, say: fill(k.Broken, nil), short: fill(k.Short.Broken, nil), evidence: append(evidence, "Nothing answered."), fix: a.readLogs()}
	}
	if health != docker.Unhealthy && health != docker.Starting {
		return found
	}
	k.Down = true
	return a.tested(k, found)
}

func (a app) silent(failed *failure) *answer {
	return &answer{status: pack.Unknown, say: "Croft didn't get an answer from " + a.name + ".", evidence: []string{failed.reason}}
}

// starting reports whether the app is new enough that no answer means nothing
// yet. An app that Docker keeps restarting is always new, so it doesn't count.
func (a app) starting() bool {
	const usual = time.Minute
	return a.container.Restarts == 0 && time.Since(a.container.State.StartedAt) < usual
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
		found := answer{status: pack.Broken, down: len(k.After) == 0 || k.Down, say: fill(k.Broken, failed), short: fill(k.Short.Broken, failed)}
		if k.Down {
			value, _ := lookup(failed, k.Must.At)
			found.evidence = []string{fmt.Sprintf("%s gives its %s as %q.", a.name, k.Must.At, clean(value))}
			found.fix = a.readLogs()
		}
		return found
	case unsure > 0 && (k.Enough == "" || passes == 0):
		return *confused(a, k)
	}
	found := answer{status: pack.OK, say: fill(k.OK, items[0]), short: fill(k.Short.OK, items[0])}
	if k.Note != nil {
		found.minor = k.Note.Minor
		for _, item := range items {
			if all(k.Note.Only, item) == yes {
				found.notes = append(found.notes, fill(k.Note.Say, item))
			}
		}
		if len(found.notes) > 0 {
			found.short = fill(k.Short.Note, items[0])
		}
	}
	return found
}

// foldersIn answers a check about folders. It looks only at the ones inside the
// mount that place provides, or at the ones outside every mount if place is empty.
func (p planner) foldersIn(ctx context.Context, a app, c *client, k pack.Check, place string) answer {
	none := answer{status: pack.Skipped, moot: true}
	items, early := p.items(ctx, a, c, k)
	if early != nil {
		if place != "" {
			return none // The check without a place says why.
		}
		return *early
	}
	var here []any
	for _, item := range items {
		paths, ok := texts(item, k.Paths)
		if !ok {
			return *confused(a, k)
		}
		paths = slices.DeleteFunc(paths, func(inside string) bool {
			host, _ := a.hostPath(inside)
			return p.mountHolding(ctx, a, host) != place
		})
		if len(paths) == 0 {
			continue
		}
		here = append(here, item)
		if k.Must != nil {
			continue // The app says how the folder is.
		}
		for _, inside := range paths {
			if found := p.visible(ctx, a, inside); found.status == pack.Broken {
				found.say, found.short = fill(k.Broken, item), fill(k.Short.Broken, item)
				return found
			} else if found.status != pack.OK {
				return found
			}
		}
	}
	switch {
	case len(here) == 0:
		return none
	case k.Must != nil:
		found := judge(a, k, here)
		if found.status == pack.OK && k.Access == pack.Write {
			for _, item := range here {
				paths, _ := texts(item, k.Paths)
				for _, inside := range paths {
					if refused := p.cannotWrite(ctx, a, inside); refused != nil {
						return *refused
					}
				}
			}
		}
		return found
	}
	return answer{status: pack.OK, say: fill(k.OK, here[0]), short: fill(k.Short.OK, here[0])}
}

// visible works out from the host whether a folder inside a's container leads somewhere.
func (p planner) visible(ctx context.Context, a app, inside string) answer {
	host, ok := a.hostPath(inside)
	if !ok {
		return answer{status: pack.Unknown, say: "Croft can't see every folder that " + a.name + " uses.", evidence: []string{clean(inside) + " isn't shared with this machine."}}
	}
	state := p.cfg.Probe(ctx, host)
	evidence := []string{fmt.Sprintf("%s in the container is %s on this machine, and it is %s. Croft worked this out from the host.", clean(inside), clean(host), state)}
	switch state {
	case mounts.Live:
		return answer{status: pack.OK}
	case mounts.Denied, mounts.Failed:
		return answer{status: pack.Unknown, say: "Croft can't look inside every folder that " + a.name + " uses.", short: "Croft can't open every folder " + a.name + " uses", evidence: evidence}
	default:
		return answer{status: pack.Broken, evidence: evidence}
	}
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
	return a.confusing("The " + k.ID + " check needs a value that wasn't there.")
}

func (a app) confusing(why string) *answer {
	return &answer{status: pack.Unknown, say: "Croft doesn't understand an answer from " + a.name + ".", evidence: []string{why}}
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
	case t.Future:
		pass = found && dateOf(fmt.Sprint(value)).After(time.Now())
	case t.WithinHours > 0:
		pass = found && time.Since(dateOf(fmt.Sprint(value))) <= time.Duration(t.WithinHours)*time.Hour
	case !found:
		several, ok := texts(item, t.At) // The path can go through a list, such as the folders of a library.
		if !ok || t.Is == nil {
			return missing
		}
		pass = slices.Contains(several, fmt.Sprint(t.Is))
	case t.Is != nil:
		several, _ := value.([]any)
		pass = same(t.Is) || slices.ContainsFunc(several, func(one any) bool { return fmt.Sprint(t.Is) == fmt.Sprint(one) })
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

// dateOf reads a date with or without a time. It is zero if there is none.
func dateOf(text string) time.Time {
	for _, form := range []string{time.RFC3339, time.DateOnly} {
		if at, err := time.Parse(form, text); err == nil {
			return at
		}
	}
	return time.Time{}
}
