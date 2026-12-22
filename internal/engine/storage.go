package engine

import (
	"context"
	"path"
	"slices"
	"sync"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Storage says where the stack keeps its films, and how much room there is.
type Storage struct {
	Disks  []DiskSpace
	Places []Place
}

// DiskSpace is about a filesystem that holds a shared folder, in bytes.
type DiskSpace struct {
	Path       string
	Used, Free uint64
}

// A Place is a shared folder on this machine.
type Place struct {
	Path, Name string
	// Disk is the path of the disk that it is on. It is empty for a place that
	// only streams.
	Disk   string
	Status pack.Status
	// Low means that it works, but the disk is nearly full.
	Low bool
	Say string
	// Containers are the ones that use it.
	Containers []string
}

// StorageOf finds the shared folders. It works them out from what the
// containers share, because asking the apps would make some of them look
// through a library. It leaves out a folder that it isn't sure about.
//
// It asks each filesystem how much is free, and never adds up files.
func StorageOf(ctx context.Context, cfg Config) (Storage, error) {
	p, _, err := inStack(ctx, cfg)
	if err != nil {
		return Storage{}, err
	}
	streamed := p.streamed()
	if slices.ContainsFunc(p.apps, app.canLoad) {
		p.findPorts(ctx)
	}
	var streams []string
	for _, place := range streamed {
		streams = append(streams, place.Path)
	}
	library, downloads := p.shared(pack.Library, streams), p.shared(pack.Downloads, streams)
	library, downloads = settle(library, slices.Concat(downloads, streams)), settle(downloads, slices.Concat(library, streams))

	var found []Place
	for _, folder := range library {
		if slices.Contains(downloads, folder) {
			found = append(found, Place{Path: folder, Name: "Library and downloads", Say: "Your films and TV, and new files", Containers: p.having(folder, pack.Library, pack.Downloads)})
			continue
		}
		found = append(found, Place{Path: folder, Name: "Library", Say: "Films and TV you keep", Containers: p.having(folder, pack.Library)})
	}
	for _, folder := range downloads {
		if !slices.Contains(library, folder) {
			found = append(found, Place{Path: folder, Name: "Downloads", Say: "Where new files arrive", Containers: p.having(folder, pack.Downloads)})
		}
	}
	spaces := make([]mounts.Space, len(found))
	var all sync.WaitGroup
	for i := range found {
		all.Go(func() { spaces[i] = p.measurePlace(ctx, &found[i]) })
	}
	for i := range streamed {
		all.Go(func() { p.lookAtStream(ctx, &streamed[i]) })
	}
	all.Wait()
	if err := ctx.Err(); err != nil {
		return Storage{}, err // What it cut short would look like a fault.
	}
	s := Storage{Disks: p.disksUnder(found, spaces), Places: append(found, streamed...)}
	tellApart(s.Places)
	return s, nil
}

// notFilms are places on this machine that containers often share, and that
// never hold films.
var notFilms = []string{"/dev", "/etc", "/proc", "/run", "/sys", "/usr", "/var/run"}

// candidates returns what a shares with this machine besides its own files.
func (a app) candidates() []docker.Mount {
	own := func(m docker.Mount) bool {
		if a.pack.Run == nil {
			return false
		}
		for _, folder := range a.pack.Run.Folders {
			if within(m.Destination, folder) {
				return true
			}
		}
		return false
	}
	var list []docker.Mount
	for _, m := range a.container.Mounts {
		system := slices.ContainsFunc(notFilms, func(folder string) bool { return within(m.Source, folder) })
		if m.Source != "" && path.Clean(m.Source) != "/" && !system && !own(m) {
			list = append(list, m)
		}
	}
	return list
}

func (a app) needsFolder(folder string) bool {
	return slices.ContainsFunc(a.pack.Needs, func(n pack.Need) bool { return n.Folder == folder })
}

// shared returns the folders on this machine that can only be the one that is
// asked for. Those are in the containers that need it and not the other one,
// such as a media server. A second app that needs it has to have the folder
// too, because an app can also share a folder for something else.
func (p planner) shared(folder string, streams []string) []string {
	other := pack.Library
	if folder == pack.Library {
		other = pack.Downloads
	}
	var found []string
	for _, a := range p.apps {
		if !a.needsFolder(folder) || a.needsFolder(other) {
			continue
		}
		for _, m := range a.candidates() {
			streamed := slices.ContainsFunc(streams, func(s string) bool { return within(m.Source, s) })
			if at := path.Clean(m.Source); !streamed && !slices.Contains(found, at) && p.agree(a, folder, at) {
				found = append(found, at)
			}
		}
	}
	return found
}

// agree reports whether another app that needs the folder has the one at host
// too, or there is no other.
func (p planner) agree(a app, folder, host string) bool {
	alone := true
	for _, b := range p.apps {
		if b.container.ID == a.container.ID || !b.needsFolder(folder) || len(b.candidates()) == 0 {
			continue
		}
		if b.has(host) {
			return true
		}
		alone = false
	}
	return alone
}

// has reports whether the container has the folder at host, or a part of it.
func (a app) has(host string) bool {
	return slices.ContainsFunc(a.candidates(), func(m docker.Mount) bool { return within(host, m.Source) || within(m.Source, host) })
}

// having names the containers that use the folder at host.
func (p planner) having(host string, needs ...string) []string {
	names := []string{}
	for _, a := range p.apps {
		if slices.ContainsFunc(needs, a.needsFolder) && a.has(host) {
			names = append(names, a.container.Name)
		}
	}
	return names
}

// settle leaves out a folder that also holds one of the others, if there is a
// better one, and a folder inside another.
func settle(folders, others []string) []string {
	holds := func(outer string, list []string) bool {
		return slices.ContainsFunc(list, func(f string) bool { return f != outer && within(f, outer) })
	}
	var better []string
	for _, f := range folders {
		if !holds(f, others) {
			better = append(better, f)
		}
	}
	if better == nil {
		better = folders
	}
	var outermost []string
	for _, f := range better {
		if !slices.ContainsFunc(better, func(outer string) bool { return f != outer && within(f, outer) }) {
			outermost = append(outermost, f)
		}
	}
	slices.Sort(outermost)
	return outermost
}

// streamsOf returns where a provides films. Without a mount, that is where its
// mount should be.
func (p planner) streamsOf(a app) []string {
	var list []string
	for _, e := range p.mountsOf(a) {
		list = append(list, path.Clean(e.Path))
	}
	if list != nil {
		return list
	}
	if said := a.saysWhere(); said != nil {
		return said
	}
	for _, folder := range a.sharedFolders() {
		list = append(list, path.Clean(folder))
	}
	return list
}

// streamed returns the places that stream films, with the containers that make
// and use them.
func (p planner) streamed() []Place {
	var list []Place
	for _, a := range p.apps {
		if !a.provides() {
			continue
		}
		names := []string{a.container.Name}
		for _, b := range p.apps {
			if b.container.ID != a.container.ID && b.uses(a) {
				names = append(names, b.container.Name)
			}
		}
		for _, folder := range p.streamsOf(a) {
			i := slices.IndexFunc(list, func(known Place) bool { return known.Path == folder })
			if i < 0 {
				list = append(list, Place{Path: folder, Name: "Streamed films", Containers: names})
				continue
			}
			for _, name := range names {
				if !slices.Contains(list[i].Containers, name) {
					list[i].Containers = append(list[i].Containers, name)
				}
			}
		}
	}
	return list
}

// gone says what is wrong with a folder that doesn't open.
func gone(s mounts.State) (pack.Status, string) {
	switch s {
	case mounts.Missing:
		return pack.Broken, "The folder isn't there"
	case mounts.Dead:
		return pack.Broken, "The mount died"
	case mounts.Stuck:
		return pack.Broken, "It doesn't respond"
	case mounts.Denied:
		return pack.Unknown, "Croft isn't allowed to look"
	default:
		return pack.Unknown, "Croft can't look at it"
	}
}

// measurePlace finds out whether a folder is there, and how much room it has.
func (p planner) measurePlace(ctx context.Context, place *Place) mounts.Space {
	on := filesystem(p.table, place.Path)
	place.Status = pack.OK
	if !slices.Contains(measurable, on.Type) {
		if state := p.cfg.Probe(ctx, place.Path); state != mounts.Live {
			place.Status, place.Say = gone(state)
		}
		return mounts.Space{}
	}
	place.Disk = p.top(on)
	space, state := p.cfg.Space(ctx, place.Path)
	switch {
	case state != mounts.Live:
		place.Status, place.Say = gone(state)
		return mounts.Space{}
	case space.Total == 0:
		place.Status, place.Say = pack.Unknown, "Croft can't tell how much room is left"
	case full(space):
		place.Status, place.Say = pack.Broken, "The disk is full"
	case scarce(space):
		place.Low, place.Say = true, "The disk is nearly full"
	}
	return space
}

// canLoad reports whether Croft can see that a is still busy with its start.
func (a app) canLoad() bool {
	return slices.ContainsFunc(a.pack.Checks, func(k pack.Check) bool { return k.Loading != nil })
}

// loadingAt says that the films at a place aren't there yet, or returns "".
// While one of the apps behind a mount works, Croft can't tell which one it uses.
func (p planner) loadingAt(ctx context.Context, at string) string {
	for _, a := range p.apps {
		if !a.provides() || !slices.Contains(p.streamsOf(a), at) {
			continue
		}
		say := ""
		for _, b := range p.gets(a) {
			if say = p.loading(ctx, b); say == "" {
				break
			}
		}
		if say != "" {
			return say
		}
	}
	return ""
}

func (p planner) loading(ctx context.Context, a app) string {
	if !a.container.State.Running {
		return ""
	}
	c := p.newClient(a)
	for _, k := range a.pack.Checks {
		if k.Loading == nil {
			continue
		}
		if _, found := p.items(ctx, a, c, k); found != nil && found.loading {
			return found.say
		}
	}
	return ""
}

func (p planner) lookAtStream(ctx context.Context, place *Place) {
	if say := p.loadingAt(ctx, place.Path); say != "" {
		place.Status, place.Say = pack.Unknown, say // Its folder can look empty, dead or stuck now.
		return
	}
	mounted := slices.ContainsFunc(p.table, func(e mounts.Entry) bool { return e.FUSE() && path.Clean(e.Path) == place.Path })
	if !mounted {
		place.Status, place.Say = pack.Broken, "Nothing is mounted here"
		return
	}
	place.Status, place.Say = pack.OK, "Uses no space on your disk"
	if state := p.cfg.Probe(ctx, place.Path); state != mounts.Live {
		place.Status, place.Say = gone(state)
	}
}

// disksUnder returns the disks that Croft could measure. Every dataset in a ZFS
// pool shares its free room, so a pool counts as one disk.
func (p planner) disksUnder(places []Place, spaces []mounts.Space) []DiskSpace {
	list := []DiskSpace{}
	var counted []string
	for i, place := range places {
		on, space := filesystem(p.table, place.Path), spaces[i]
		if space.Total == 0 || slices.Contains(counted, on.Device) {
			continue
		}
		counted = append(counted, on.Device)
		n := slices.IndexFunc(list, func(d DiskSpace) bool { return d.Path == place.Disk })
		if n < 0 {
			n = len(list)
			list = append(list, DiskSpace{Path: place.Disk, Free: space.Free})
		}
		list[n].Used += space.Total - min(space.Free, space.Total)
	}
	return list
}

// top returns where a disk is mounted. One disk can be mounted in several
// places, and a ZFS pool has a mount for each dataset.
func (p planner) top(on mounts.Entry) string {
	best := on.Path
	for _, e := range p.table {
		same := e.Device == on.Device || on.Pool != "" && e.Pool == on.Pool
		if same && len(e.Path) < len(best) {
			best = e.Path
		}
	}
	return best
}

// tellApart adds the last part of its path to a name that several places have.
func tellApart(places []Place) {
	many := map[string]int{}
	for _, place := range places {
		many[place.Name]++
	}
	for i, place := range places {
		if many[place.Name] > 1 {
			places[i].Name += " (" + shorten(clean(path.Base(place.Path))) + ")"
		}
	}
}
