package engine

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Many apps can save files on one disk. When it fills up they all fail, each in
// its own way. So Croft asks once for each disk, and the apps wait for that.
//
// Croft asks the filesystem how much is free. It never adds up files, because
// that would read the whole library.

// tight is how much must be free. Apps commonly refuse to import a film into
// less. A small disk can't keep that much, so there it is a hundredth.
const tight = 100 << 20

// low is when Croft warns. One large film can take this much.
const low = 50e9

// measurable lists the filesystems that give a true answer. A mount that
// streams films often gives a made up one, or has to ask the provider.
var measurable = append([]string{"zfs", "bcachefs", "ntfs3", "exfat", "nfs", "nfs4", "cifs", "smb3", "fuse.mergerfs"}, ordinary...)

// A disk is a filesystem that apps save files on.
type disk struct {
	mounts.Entry
	users []app
}

// disks returns the filesystems that the apps save files on. The first user of
// each is an app that downloads whole films, if there is one.
func (p planner) disks() []disk {
	var found []disk
	for _, a := range p.apps {
		for _, m := range a.container.Mounts {
			on := filesystem(p.table, m.Source)
			if !m.RW || !slices.Contains(measurable, on.Type) {
				continue
			}
			i := slices.IndexFunc(found, func(d disk) bool { return d.Device == on.Device })
			if i < 0 {
				i = len(found)
				found = append(found, disk{Entry: on})
			}
			if !slices.ContainsFunc(found[i].users, func(b app) bool { return b.container.ID == a.container.ID }) {
				found[i].users = append(found[i].users, a)
			}
		}
	}
	for _, d := range found {
		slices.SortStableFunc(d.users, func(a, b app) int { return rankDownloads(a) - rankDownloads(b) })
	}
	return found
}

func rankDownloads(a app) int {
	if a.downloads() {
		return 0
	}
	return 1
}

// downloads reports whether the app saves whole films to a disk.
func (a app) downloads() bool {
	return a.pack.Source == pack.UsenetDownloaded || a.pack.Source == pack.Torrents
}

// settingsDisks returns the questions about the disks that hold the app's own
// files. An app can't run for long when one is full.
func (p planner) settingsDisks(a app) []string {
	if a.pack.Run == nil {
		return nil
	}
	var ids []string
	for _, d := range p.disks() {
		for _, folder := range a.pack.Run.Folders {
			if m, ok := a.mountFor(folder); ok && m.RW && filesystem(p.table, m.Source).Device == d.Device && !slices.Contains(ids, a.roomID(d)) {
				ids = append(ids, a.roomID(d))
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// stopped is running, unless a full disk or a broken database explains why the
// app doesn't run. Starting it again wouldn't help before that is fixed.
func (p planner) stopped(ctx context.Context, a app, disks, data []string, earlier func(string) Result) answer {
	found := p.running(ctx, a)
	s := a.container.State
	if found.status != pack.Broken || s.Paused || s.ExitCode == 0 && !s.Restarting || a.provides() {
		return found
	}
	for _, id := range slices.Concat(disks, data) {
		if cause := causeOf(earlier(id)); cause != "" {
			why := "the disk with its settings is full."
			if slices.Contains(data, id) {
				why = "its database doesn't work."
			}
			waits := blocked(cause)
			waits.say, waits.evidence = strings.TrimSuffix(found.say, ".")+", and "+why, found.evidence
			return waits
		}
	}
	return found
}

// rooms asks whether each disk has room.
func (p planner) rooms() []question {
	var list []question
	pools := map[string][]string{} // the questions so far about each pool
	for _, d := range p.disks() {
		list = append(list, p.hasRoom(d, pools[d.Pool])...)
		if d.Pool != "" {
			pools[d.Pool] = append(pools[d.Pool], d.users[0].roomID(d))
		}
	}
	return list
}

// hasRoom asks whether a disk has room, once for its first user. The other
// users only point at a full one. So does a disk in the same pool as an earlier
// full one, whose question is in pool.
func (p planner) hasRoom(d disk, pool []string) []question {
	owner := d.users[0].roomID(d)
	list := []question{{
		id: owner, topic: pack.Storage, app: d.users[0].name, container: d.users[0].container.Name, first: pool,
		askWith: func(ctx context.Context, earlier func(string) Result) answer {
			found := p.measure(ctx, d)
			for _, id := range pool {
				if cause := causeOf(earlier(id)); cause != "" && found.status == pack.Broken {
					return blocked(cause)
				}
			}
			return found
		},
	}}
	for _, a := range d.users[1:] {
		list = append(list, question{
			id: a.roomID(d), topic: pack.Storage, app: a.name, container: a.container.Name, first: []string{owner},
			askWith: func(_ context.Context, earlier func(string) Result) answer {
				if cause := causeOf(earlier(owner)); cause != "" {
					return blocked(cause)
				}
				return answer{status: pack.Skipped, moot: true}
			},
		})
	}
	return list
}

func (a app) roomID(d disk) string { return a.id("room") + "@" + clean(d.Path) }

func (p planner) measure(ctx context.Context, d disk) answer {
	at := clean(d.Path)
	space, state := p.cfg.Space(ctx, d.Path)
	if state != mounts.Live || space.Total == 0 {
		return answer{status: pack.Unknown, say: fmt.Sprintf("Croft can't tell how much room is left on the disk at %s.", at), short: "Croft can't measure the disk at " + at, evidence: []string{fmt.Sprintf("%s is %s.", at, state)}}
	}
	left := fmt.Sprintf("%s of %s", amount(space.Free), amount(space.Total))
	if !full(space) {
		roomy := answer{status: pack.OK, say: fmt.Sprintf("The disk at %s has %s free.", at, left), short: amount(space.Free) + " free on the disk at " + at}
		if scarce(space) && d.users[0].downloads() {
			roomy.remark = "That isn't much. One large film can take 50 GB."
		}
		return roomy
	}
	var names []string
	for _, a := range d.users {
		names = append(names, a.name)
	}
	saves := names[0] + " saves files on it."
	if last := len(names) - 1; last > 0 {
		saves = strings.Join(names[:last], ", ") + " and " + names[last] + " save files on it."
	}
	fault := answer{
		status: pack.Broken, down: d.users[0].downloads(), fullDisk: d.Path, say: fmt.Sprintf("The disk at %s is full.", at),
		evidence: []string{fmt.Sprintf("It has %s free.", left), saves},
		fix:      &Fix{Say: "Delete something you don't need from it, or move files to another disk. Croft never chooses what to delete."},
	}
	if space.NoMoreFiles {
		fault.evidence[0] = fmt.Sprintf("It has %s free, but it can't hold any more files, however small.", left)
		fault.fix.Say = "Delete files you don't need from it. Many small ones help more than one large one. Croft never chooses what to delete."
	}
	return fault
}

func full(s mounts.Space) bool { return s.Free < min(tight, s.Total/100) || s.NoMoreFiles }

func scarce(s mounts.Space) bool { return s.Free < low && s.Free < s.Total/10 }

// amount writes a number of bytes the way that people do.
func amount(bytes uint64) string {
	size, unit := float64(bytes), 0
	units := []string{"bytes", "KB", "MB", "GB", "TB", "PB"}
	for size >= 1000 && unit < len(units)-1 {
		size, unit = size/1000, unit+1
	}
	if unit == 0 || size >= 10 {
		return fmt.Sprintf("%.0f %s", size, units[unit])
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", size), ".0") + " " + units[unit]
}
