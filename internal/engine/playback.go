package engine

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Disk is the place of a file that is on this machine's own storage.
const Disk = "disk"

// newest is how many files to look through for one to test.
const newest = 20

// playback asks for one file from each place the app plays from. Films on disk
// can still play while a mount is down, so each place has its own answer.
func (p planner) playback(a app, c *client, k pack.Check, after []string) []question {
	links := a.id("links")
	// If the app can't follow the links, there may be no film left to test.
	unless := func(earlier func(string) Result, found answer) answer {
		if l := earlier(links); l.Status == pack.Broken && (l.Down || found.status == pack.Unknown && !found.needsYes) {
			return blocked(links)
		}
		return found
	}
	reads := p.cfg.ReadMedia && (p.cfg.ReadOnly == "" || p.cfg.ReadOnly == a.container.Name)
	list := []question{{
		id: links, topic: pack.Storage, app: a.name, container: a.container.Name, first: after,
		askWith: func(ctx context.Context, earlier func(string) Result) answer {
			if slices.ContainsFunc(after, func(id string) bool { return causeOf(earlier(id)) != "" }) {
				return answer{status: pack.Skipped, moot: true}
			}
			return p.linksLead(ctx, a, c, k)
		},
	}, {
		id: a.id(k.ID), topic: pack.Playback, app: a.name, container: a.container.Name, plays: true, place: Disk, after: after, first: []string{links},
		askWith: func(ctx context.Context, earlier func(string) Result) answer {
			return unless(earlier, p.plays(ctx, a, c, k, Disk))
		},
	}}
	for _, provider := range p.providersFor(a) {
		place := provider.container.Name
		// One film at a time. Two first plays together can make a media server fail.
		wait := []string{links, list[len(list)-1].id}
		behind := p.behind(provider)
		needs := append(slices.Clone(after), provider.id("mount"), a.seesID(provider))
		for _, earlier := range a.pack.Checks {
			if earlier.Paths != "" && slices.Contains(k.After, earlier.ID) {
				needs = append(needs, a.id(earlier.ID)+"@"+place)
			}
		}
		list = append(list, question{
			id: a.id(k.ID) + "@" + place, topic: pack.Playback, app: a.name, container: a.container.Name, plays: true, place: place, after: needs, first: slices.Concat(append(behind, wait)...),
			askWith: func(ctx context.Context, earlier func(string) Result) answer {
				fault := faultBehind(behind, earlier)
				if !reads && fault != "" {
					return blocked(fault)
				}
				if !reads {
					return unless(earlier, answer{status: pack.Unknown, needsYes: true, say: "Croft hasn't tested whether " + a.name + " can play from the mount. The test reads part of a real file, which can use data from your provider."})
				}
				found := p.plays(ctx, a, c, k, place)
				if fault != "" && found.status == pack.Broken {
					return blocked(fault) // It can also play from a copy, so Croft tries first.
				}
				return unless(earlier, found)
			},
		})
	}
	return list
}

// folders asks about the folders that the app uses. A folder inside a mount has
// its own answer, because it goes when the mount does.
func (p planner) folders(a app, c *client, k pack.Check, after []string) []question {
	list := []question{{
		id: a.id(k.ID), topic: pack.Storage, app: a.name, container: a.container.Name, after: after,
		ask: func(ctx context.Context) answer { return p.foldersIn(ctx, a, c, k, "") },
	}}
	for _, provider := range p.providersFor(a) {
		place, needs := provider.container.Name, []string{provider.id("mount"), a.seesID(provider)}
		q := question{id: a.id(k.ID) + "@" + place, topic: pack.Storage, app: a.name, container: a.container.Name, place: place}
		if k.Must == nil {
			q.after = slices.Concat(after, needs)
			q.ask = func(ctx context.Context) answer { return p.foldersIn(ctx, a, c, k, place) }
		} else {
			// The app can still answer while the mount is down, so find out first
			// whether any of its folders are in there.
			q.after, q.first = after, needs
			q.askWith = func(ctx context.Context, earlier func(string) Result) answer {
				found := p.foldersIn(ctx, a, c, k, place)
				for _, id := range needs {
					if cause := causeOf(earlier(id)); cause != "" && !found.moot {
						return blocked(cause)
					}
				}
				return found
			}
		}
		list = append(list, q)
	}
	return list
}

func (p planner) providersFor(a app) []app {
	var found []app
	for _, provider := range p.apps {
		if provider.provides() && a.uses(provider) {
			found = append(found, provider)
		}
	}
	return found
}

// plays reads part of the newest file that lives in place.
func (p planner) plays(ctx context.Context, a app, c *client, k pack.Check, place string) answer {
	items, early := p.items(ctx, a, c, k)
	if early != nil {
		return *early
	}
	items = items[:min(len(items), newest)]
	unsure := 0
	for _, item := range items {
		file := first(item, k.File)
		if file == "" {
			return *confused(a, k)
		}
		switch p.placeOf(ctx, a, file) {
		case place:
			return p.readable(ctx, a, c, k, item)
		case "":
			unsure++
		}
	}
	where, short := "on disk", "Croft found no film on disk to test"
	if place != Disk {
		where, short = "from the mount", "Croft found no streamed film to test"
	}
	evidence := []string{fmt.Sprintf("Croft looked at the newest %d. It couldn't tell where %d of them are.", len(items), unsure)}
	if unsure > 0 {
		return answer{status: pack.Unknown, say: "Croft couldn't find a film " + where + " to test.", short: short, evidence: evidence}
	}
	return answer{status: pack.Skipped, say: a.name + " has no recent film " + where + " to test.", evidence: evidence}
}

// readable reads the start and the middle of one file through the app.
func (p planner) readable(ctx context.Context, a app, c *client, k pack.Check, item any) answer {
	if failed := c.readFile(ctx, a.pack.Calls[k.Read], item); failed != nil {
		if unclear, ok := failed.unclear(c); ok {
			return unclear
		}
		return answer{status: pack.Broken, down: true, say: fill(k.Broken, item), short: fill(k.Short.Broken, item), evidence: []string{failed.reason}}
	}
	return answer{status: pack.OK, played: true, say: fill(k.OK, item), short: fill(k.Short.OK, item)}
}

// linksLead checks that the links in the library lead to something the app's
// own container has. A link can work on the machine and not in the container.
func (p planner) linksLead(ctx context.Context, a app, c *client, k pack.Check) answer {
	none := answer{status: pack.Skipped, moot: true}
	items, early := p.items(ctx, a, c, k)
	if early != nil {
		return none // The playback test says why.
	}
	items = items[:min(len(items), newest)]
	var evidence []string
	lost := 0
	for _, item := range items {
		file := first(item, k.File)
		if file == "" {
			return none
		}
		if target := p.follow(ctx, a, file).lost; target != "" {
			lost++
			if evidence == nil {
				evidence = []string{a.leadsNowhere(file, target)}
			}
		}
	}
	if lost == 0 {
		return none
	}
	return answer{
		status: pack.Broken, down: lost == len(items), evidence: append(evidence, fmt.Sprintf("Croft looked at the newest %d files. %d of them have this problem.", len(items), lost)),
		say: a.name + "'s library has links to files that it can't see.", short: a.name + " can't follow links in its library",
		fix: p.shareTargets(a),
	}
}

func (a app) leadsNowhere(file, target string) string {
	return fmt.Sprintf("%s in the container is a link to %s. There is nothing at that path in container %s.", clean(file), clean(target), a.container.Name)
}

// shareTargets is the advice about links that lead nowhere in a's container.
func (p planner) shareTargets(a app) *Fix {
	fix := &Fix{Say: "Share the folder that those links point to with container " + a.container.Name + ", at the same path."}
	if !slices.ContainsFunc(p.apps, func(other app) bool { return other.provides() }) {
		fix.Say += " If they point to films from an app that you removed, add that app again, or get those films another way."
	}
	return fix
}

// placeOf returns where a file lives, or "" if Croft can't tell.
func (p planner) placeOf(ctx context.Context, a app, inside string) string {
	return p.follow(ctx, a, inside).place
}

// A trail is where a path inside an app's container leads.
type trail struct {
	// place is where the file lives, or "" if Croft can't tell.
	place string
	// lost is the path that a link leads to, if the container doesn't have it.
	lost string
	// host is the file's path on this machine, if Croft knows its place.
	host string
}

// follow goes through links from a path inside the app's container to where the
// file lives. It never opens the file, and it stops at the edge of a mount,
// because looking further could cost money.
func (p planner) follow(ctx context.Context, a app, inside string) trail {
	const maxLinks = 8
	for hop := range maxLinks {
		if strings.EqualFold(path.Ext(inside), ".strm") {
			return trail{} // It is on disk, but it only holds the address of a film elsewhere.
		}
		host, ok := a.hostPath(inside)
		if !ok && hop > 0 {
			return trail{lost: inside}
		} else if !ok {
			return trail{}
		}
		for _, provider := range p.providersFor(a) {
			if slices.ContainsFunc(p.mountsOf(provider), func(e mounts.Entry) bool { return within(host, e.Path) }) {
				return trail{place: provider.container.Name, host: host}
			}
		}
		if filesystem(p.table, host).FUSE() {
			return trail{} // Some other program provides it, so reading might cost money.
		}
		link, state := p.cfg.FirstLink(ctx, host)
		switch {
		case state == mounts.Missing:
			found := trail{place: p.unmounted(a, host)}
			if found.place == "" && hop > 0 {
				found.lost = inside
			}
			return found
		case state != mounts.Live:
			return trail{}
		case link.Path == "":
			return trail{place: Disk, host: host}
		}
		if inside, ok = a.throughLink(inside, host, link); !ok {
			return trail{}
		}
	}
	return trail{}
}

// throughLink returns the path that the app reaches after following link,
// which is on the way to host, the machine's name for inside.
func (a app) throughLink(inside, host string, link mounts.Link) (string, bool) {
	rest := strings.TrimPrefix(host, link.Path)
	from, ok := strings.CutSuffix(path.Clean(inside), rest)
	if !ok {
		return "", false // The link is above the folder that Docker shares.
	}
	if at, ok := a.hostPath(from); !ok || at != link.Path {
		return "", false
	}
	target := link.Target
	if !strings.HasPrefix(target, "/") {
		target = path.Join(path.Dir(from), target)
	}
	return path.Join(target, rest), true
}

// unmounted finds the provider whose mount would hold host, now that the mount has gone.
func (p planner) unmounted(a app, host string) string {
	for _, provider := range p.providersFor(a) {
		if slices.ContainsFunc(provider.sharedFolders(), func(f string) bool { return within(host, f) }) {
			return provider.container.Name
		}
	}
	return ""
}

// filesystem returns the mount that holds a path on this machine.
func filesystem(table []mounts.Entry, host string) mounts.Entry {
	best := mounts.Entry{}
	for _, e := range table {
		if within(host, e.Path) && len(e.Path) >= len(best.Path) {
			best = e
		}
	}
	return best
}
