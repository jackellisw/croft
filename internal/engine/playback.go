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
	list := []question{{
		id: a.id(k.ID), app: a.name, container: a.container.Name, place: Disk, after: after,
		ask: func(ctx context.Context) answer { return p.plays(ctx, a, c, k, Disk) },
	}}
	for _, provider := range p.providersFor(a) {
		place := provider.container.Name
		needs := append(slices.Clone(after), provider.id("mount"))
		for _, earlier := range a.pack.Checks {
			if earlier.Paths != "" && slices.Contains(k.After, earlier.ID) {
				needs = append(needs, a.id(earlier.ID)+"@"+place)
			}
		}
		list = append(list, question{
			id: a.id(k.ID) + "@" + place, app: a.name, container: a.container.Name, place: place, after: needs,
			ask: func(ctx context.Context) answer {
				if !p.cfg.ReadMedia {
					return answer{status: pack.Unknown, needsYes: true, say: "Croft hasn't tested whether " + a.name + " can play from the mount. The test reads part of a real file, which can use data from your provider."}
				}
				return p.plays(ctx, a, c, k, place)
			},
		})
	}
	return list
}

// folders asks about the folders that the app uses. A folder inside a mount has
// its own answer, because it goes when the mount does.
func (p planner) folders(a app, c *client, k pack.Check, after []string) []question {
	list := []question{{
		id: a.id(k.ID), app: a.name, container: a.container.Name, after: after,
		ask: func(ctx context.Context) answer { return p.foldersIn(ctx, a, c, k, "") },
	}}
	for _, provider := range p.providersFor(a) {
		place, mount := provider.container.Name, provider.id("mount")
		q := question{id: a.id(k.ID) + "@" + place, app: a.name, container: a.container.Name, place: place}
		if k.Must == nil {
			q.after = append(slices.Clone(after), mount)
			q.ask = func(ctx context.Context) answer { return p.foldersIn(ctx, a, c, k, place) }
		} else {
			// The app can still answer while the mount is down, so find out first
			// whether any of its folders are in there.
			q.after, q.first = after, []string{mount}
			q.askWith = func(ctx context.Context, earlier func(string) Result) answer {
				found := p.foldersIn(ctx, a, c, k, place)
				if cause := causeOf(earlier(mount)); cause != "" && !found.moot {
					return blocked(cause)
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
		file, ok := lookup(item, k.File)
		if !ok {
			return *confused(a, k)
		}
		switch p.placeOf(ctx, a, fmt.Sprint(file)) {
		case place:
			return p.readable(ctx, a, c, k, item)
		case "":
			unsure++
		}
	}
	where := "on disk"
	if place != Disk {
		where = "from the mount"
	}
	evidence := []string{fmt.Sprintf("Croft looked at the newest %d. It couldn't tell where %d of them are.", len(items), unsure)}
	if unsure > 0 {
		return answer{status: pack.Unknown, say: "Croft couldn't find a film " + where + " to test.", evidence: evidence}
	}
	return answer{status: pack.Skipped, say: a.name + " has no recent film " + where + " to test.", evidence: evidence}
}

// readable reads the start and the middle of one file through the app.
func (p planner) readable(ctx context.Context, a app, c *client, k pack.Check, item any) answer {
	if failed := c.readFile(ctx, a.pack.Calls[k.Read], item); failed != nil {
		if unclear, ok := failed.unclear(c); ok {
			return unclear
		}
		return answer{status: pack.Broken, down: true, say: fill(k.Broken, item), evidence: []string{failed.reason}}
	}
	return answer{status: pack.OK, played: true, say: fill(k.OK, item)}
}

// placeOf follows links from a path inside the app's container to where the
// file lives. It returns "" if it can't tell. It never opens the file, and it
// stops at the edge of a mount, because looking further could cost money.
func (p planner) placeOf(ctx context.Context, a app, inside string) string {
	const maxLinks = 8
	for range maxLinks {
		if strings.EqualFold(path.Ext(inside), ".strm") {
			return "" // It is on disk, but it only holds the address of a film elsewhere.
		}
		host, ok := a.hostPath(inside)
		if !ok {
			return ""
		}
		for _, provider := range p.providersFor(a) {
			if slices.ContainsFunc(p.mountsOf(provider), func(e mounts.Entry) bool { return within(host, e.Path) }) {
				return provider.container.Name
			}
		}
		if filesystem(p.table, host).FUSE() {
			return "" // Some other program provides it, so reading might cost money.
		}
		link, state := p.cfg.FirstLink(ctx, host)
		switch {
		case state == mounts.Missing:
			return p.unmounted(a, host)
		case state != mounts.Live:
			return ""
		case link.Path == "":
			return Disk
		}
		if inside, ok = a.throughLink(inside, host, link); !ok {
			return ""
		}
	}
	return ""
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
