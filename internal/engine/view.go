package engine

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// sees asks whether the app's container has the same mounts as this machine. A
// container that started before the mount can have an empty folder in its place.
func (p planner) sees(a app) []question {
	var list []question
	for _, provider := range p.providersFor(a) {
		mount := provider.id("mount")
		list = append(list, question{
			id: a.seesID(provider), app: a.name, container: a.container.Name, place: provider.container.Name,
			after: []string{a.id("running")}, first: []string{mount},
			askWith: func(_ context.Context, earlier func(string) Result) answer {
				found := p.compareMounts(a, provider)
				if cause := causeOf(earlier(mount)); cause != "" && !found.moot {
					return blocked(cause)
				}
				return found
			},
		})
	}
	return list
}

func (a app) seesID(provider app) string { return a.id("sees-mount") + "@" + provider.container.Name }

func (p planner) compareMounts(a, provider app) answer {
	none := answer{status: pack.Skipped, moot: true}
	if a.container.State.Pid == 0 {
		return none
	}
	table, err := p.cfg.ContainerMounts(a.container.State.Pid)
	if err != nil {
		return answer{status: pack.Unknown, say: "Croft can't tell whether " + a.name + " sees the mount.", evidence: []string{"This machine doesn't let Croft read the container's list of mounts."}}
	}
	looked := false
	for _, e := range p.mountsOf(provider) {
		m, inside, ok := a.shareOf(e.Path)
		if !ok {
			continue // The container never had this one.
		}
		looked = true
		if filesystem(table, inside).Device == e.Device {
			continue
		}
		fix := &Fix{Say: "Restart it, so that it picks up the mount.", Command: "docker restart " + a.container.Name}
		if !strings.Contains(m.Propagation, "slave") && !strings.Contains(m.Propagation, "shared") {
			fix.Say = fmt.Sprintf("Restart it, so that it picks up the mount. This will happen again until you add :rslave after %s in your Compose file.", clean(m.Destination))
		}
		return answer{
			status: pack.Broken, down: a.plays(), fix: fix,
			say:      a.name + " can't see the mount, although this machine can.",
			evidence: []string{fmt.Sprintf("%s on this machine should be %s in container %s, but the container has a different folder there.", e.Path, clean(inside), a.container.Name)},
		}
	}
	if !looked {
		return none
	}
	return answer{status: pack.OK, say: a.name + " sees the same mount as this machine."}
}

// plays reports whether Croft can test playback through the app.
func (a app) plays() bool {
	return slices.ContainsFunc(a.pack.Checks, func(k pack.Check) bool { return k.Read != "" })
}

// shareOf returns where the container should have what is at host on this
// machine, and the share that puts it there.
func (a app) shareOf(host string) (docker.Mount, string, bool) {
	for _, m := range a.container.Mounts {
		switch {
		case within(host, m.Source):
			return m, path.Join(m.Destination, strings.TrimPrefix(path.Clean(host), path.Clean(m.Source))), true
		case within(m.Source, host):
			return m, m.Destination, true
		}
	}
	return docker.Mount{}, "", false
}

// ordinary lists the filesystems whose owners and modes mean what they say.
var ordinary = []string{"ext2", "ext3", "ext4", "xfs", "btrfs", "zfs", "f2fs", "tmpfs"}

// cannotWrite returns a fault if a's user can't save files in a folder. It
// returns nil if the user can, or if Croft isn't sure.
func (p planner) cannotWrite(ctx context.Context, a app, inside string) *answer {
	m, ok := a.mountFor(inside)
	host, _ := a.hostPath(inside)
	if !ok {
		return nil
	}
	fault := answer{status: pack.Broken, say: fmt.Sprintf("%s isn't allowed to save files in %s.", a.name, clean(inside))}
	if !m.RW {
		fault.evidence = []string{fmt.Sprintf("Container %s shares %s as read-only.", a.container.Name, clean(m.Destination))}
		fault.fix = &Fix{Say: "Remove :ro from that folder in your Compose file, and start the container again."}
		return &fault
	}
	user, group, ok := a.user()
	if !ok || user == 0 || !p.cfg.SameUsers(a.container.State.Pid) || a.container.ExtraGroups || !slices.Contains(ordinary, filesystem(p.table, host).Type) {
		return nil
	}
	owner, state := p.cfg.Owner(ctx, host)
	if state != mounts.Live || owner.Extra {
		return nil
	}
	shift := 0 // Everyone else.
	switch {
	case owner.UID == user:
		shift = 6
	case owner.GID == group:
		shift = 3
	case owner.Mode>>3&0o3 == 0o3:
		return nil // The folder's group can write, and the user might be in it.
	}
	if owner.Mode>>shift&0o3 == 0o3 {
		return nil // Saving a file needs both write and enter.
	}
	fault.evidence = []string{fmt.Sprintf("%s runs as user %d and group %d. %s on this machine belongs to user %d and group %d, with mode %o.", a.name, user, group, clean(host), owner.UID, owner.GID, owner.Mode)}
	fault.fix = &Fix{Say: fmt.Sprintf("Let user %d write to %s on this machine.", user, clean(host))}
	return &fault
}

// user returns the user and group that the app runs as, if its settings say so.
func (a app) user() (user, group int, ok bool) {
	names := a.pack.Run.UserEnv
	if len(names) != 2 {
		return 0, 0, false
	}
	user, badUser := strconv.Atoi(a.container.Env[names[0]])
	group, badGroup := strconv.Atoi(a.container.Env[names[1]])
	return user, group, badUser == nil && badGroup == nil
}
