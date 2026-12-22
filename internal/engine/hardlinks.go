package engine

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// A torrent client keeps its files, because it goes on sharing them. The app
// that sorts films into the library can give such a file a second name there,
// which is a hard link and takes no space. That works only within one
// filesystem and one share of the container. Otherwise the app makes a copy.
//
// Croft works this out from the host and both containers. It writes nothing.

// linking lists the filesystems that have hard links for sure.
var linking = append([]string{"zfs"}, ordinary...)

// linksFiles asks whether a can link what each of its torrent clients downloads.
func (p planner) linksFiles(a app, l pack.Link) []question {
	library := a.pack.WhereIs(pack.Library)
	if library == nil {
		return nil
	}
	var list []question
	for _, b := range p.peers(a, l) {
		downloads := b.pack.WhereIs(pack.Downloads)
		if b.pack.Source != pack.Torrents || downloads == nil {
			continue
		}
		reach := a.id(l.ReachID()) + "@" + b.container.Name
		list = append(list, question{
			id: a.id("hardlinks") + "@" + b.container.Name, topic: pack.Storage, app: a.name, container: a.container.Name, peer: b.container.Name,
			first: []string{reach},
			askWith: func(ctx context.Context, earlier func(string) Result) answer {
				reached := earlier(reach)
				if cause := causeOf(reached); cause != "" {
					return blocked(cause)
				}
				if reached.moot {
					return answer{status: pack.Skipped, moot: true}
				}
				return p.canLink(ctx, a, b, *library, *downloads)
			},
		})
	}
	return list
}

// A spot is a folder inside a container, and where it is on this machine.
type spot struct {
	inside, host string
	// share is what puts the folder in the container that has to make the link.
	share docker.Mount
	// device tells the filesystem from others, and mounted is where that is mounted.
	device  string
	mounted mounts.Entry
}

func (p planner) canLink(ctx context.Context, a, b app, library, downloads pack.Where) answer {
	unsure := answer{status: pack.Unknown, say: fmt.Sprintf("Croft can't tell whether %s can link what %s downloads.", a.name, b.name), short: "Croft can't tell whether " + a.name + " links or copies"}
	films, early := p.foldersOf(ctx, a, library)
	if early != nil {
		return *early
	}
	saves, early := p.foldersOf(ctx, b, downloads)
	if early != nil {
		return *early
	}
	var unclear []string
	for _, save := range saves {
		from, why := p.downloadSpot(ctx, a, b, save)
		if why != "" {
			unclear = append(unclear, why)
			continue
		}
		for _, film := range films {
			to, why := p.spotOf(ctx, a, film)
			if why == "" {
				if fault := copied(a, b, from, to); fault != nil {
					return *fault
				}
				if kind := to.mounted.Type; !slices.Contains(linking, kind) {
					why = fmt.Sprintf("%s is on a filesystem of type %q, and Croft doesn't know whether that has links.", clean(to.host), clean(kind))
				}
			}
			if why != "" {
				unclear = append(unclear, why)
			}
		}
	}
	if len(unclear) > 0 {
		unsure.evidence = slices.Compact(unclear)
		return unsure
	}
	return answer{status: pack.OK, say: fmt.Sprintf("%s can link what %s downloads, so a file takes up space once.", a.name, b.name)}
}

// foldersOf asks an app where it has a folder.
func (p planner) foldersOf(ctx context.Context, a app, where pack.Where) ([]string, *answer) {
	k := pack.Check{ID: "hardlinks", After: []string{"answers"}, Call: where.Call, Each: where.Each, Empty: &pack.Empty{Status: pack.Skipped}}
	items, early := p.items(ctx, a, p.clients[a.container.Name], k)
	if early != nil {
		early.moot = early.status == pack.Skipped // Another check says that there is no folder.
		return nil, early
	}
	var all []string
	for _, item := range items {
		paths, ok := texts(item, where.Paths)
		if !ok {
			return nil, confused(a, k)
		}
		for _, folder := range paths {
			all = append(all, strings.TrimSpace(folder))
		}
	}
	return all, nil
}

// spotOf finds a folder of a's. If it can't, it says why.
func (p planner) spotOf(ctx context.Context, a app, inside string) (spot, string) {
	host, ok := a.hostPath(inside)
	if !ok {
		return spot{}, clean(inside) + " in container " + a.container.Name + " isn't shared with this machine."
	}
	share, _ := a.mountFor(inside)
	s := spot{inside: path.Clean(inside), host: host, share: share, mounted: filesystem(p.table, host)}
	// An app makes a folder when it first needs it. Until then, look at the one above.
	for look := host; ; look = path.Dir(look) {
		owner, state := p.cfg.Owner(ctx, look)
		if state == mounts.Missing && within(path.Dir(look), share.Source) && look != "/" {
			continue
		}
		if state != mounts.Live || owner.Device == "" {
			return spot{}, clean(look) + " on this machine is " + string(state) + "."
		}
		s.device = owner.Device
		return s, ""
	}
}

// downloadSpot finds a folder of b's, and the share that a sees it through.
func (p planner) downloadSpot(ctx context.Context, a, b app, inside string) (spot, string) {
	s, why := p.spotOf(ctx, b, inside)
	if why != "" {
		return s, why
	}
	// An app normally looks for a download at the path that the client gives.
	if host, ok := a.hostPath(inside); ok && host == s.host {
		s.share, _ = a.mountFor(inside)
		return s, ""
	}
	// People can also tell it that the files are somewhere else.
	var ways []docker.Mount
	for _, m := range a.container.Mounts {
		if within(s.host, m.Source) {
			ways = append(ways, m)
		}
	}
	if len(ways) != 1 {
		return s, fmt.Sprintf("Container %s doesn't share the folder %s in a way that Croft can follow.", a.container.Name, clean(s.host))
	}
	s.share = ways[0]
	s.inside = path.Join(ways[0].Destination, strings.TrimPrefix(s.host, path.Clean(ways[0].Source)))
	return s, ""
}

// copied returns a fault if a can't give a file from one folder a second name in the other.
func copied(a, b app, from, to spot) *answer {
	fault := answer{status: pack.Broken, say: fmt.Sprintf("%s copies what %s downloads, so each file takes up space twice.", a.name, b.name)}
	saves := fmt.Sprintf("%s saves to %s on this machine, unless a category says otherwise. %s keeps its library in %s.", b.name, clean(from.host), a.name, clean(to.host))
	const until = " Until then, everything still works, but it is slower and needs more space."
	switch {
	case from.device != to.device:
		fault.evidence = []string{saves, fmt.Sprintf("%s and %s are on different filesystems. A file can't have a name on both, so it has to be copied.", clean(from.host), clean(to.host))}
		fault.fix = &Fix{Say: "Move one of them, so that both are on the same disk or pool." + until}
	case from.share.Destination != to.share.Destination:
		fault.evidence = []string{saves, fmt.Sprintf("Container %s has %s and %s as two separate shares. It can't link a file from one share to another, even on one disk.", a.container.Name, clean(from.share.Destination), clean(to.share.Destination))}
		fault.fix = &Fix{Say: shareOne(a, b, from.host, to.host) + until}
	case from.mounted.Path != to.mounted.Path:
		fault.evidence = []string{saves, fmt.Sprintf("One of them is mounted separately on this machine, at %s. A file can't be linked from one mount to another.", clean(longer(from.mounted.Path, to.mounted.Path)))}
		fault.fix = &Fix{Say: "Use folders that are inside the same mount." + until}
	default:
		return nil
	}
	return &fault
}

// shareOne says how to give both containers one folder that holds both.
func shareOne(a, b app, from, to string) string {
	above := from
	for !within(to, above) {
		above = path.Dir(above)
	}
	advice := "Put both folders inside one folder, and share that"
	if above != "/" {
		advice = "Share " + clean(above)
	}
	return fmt.Sprintf("%s with both containers, at the same path in each, instead of sharing the folders one by one. Then use the new paths in the settings of %s and %s.", advice, a.name, b.name)
}

func longer(a, b string) string {
	if len(a) > len(b) {
		return a
	}
	return b
}
