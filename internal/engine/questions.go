package engine

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// A planner turns the apps into questions.
type planner struct {
	cfg        Config
	containers []docker.Container
	apps       []app
	table      []mounts.Entry
	// clients holds one client for each app, by container name.
	clients map[string]*client
}

// questions lists what to find out. Anything a question depends on comes before it.
func (p planner) questions() []question {
	list := p.rooms()
	for _, a := range p.apps {
		disks := p.settingsDisks(a)
		list = append(list, question{id: a.id("running"), app: a.name, container: a.container.Name, first: disks,
			askWith: func(ctx context.Context, earlier func(string) Result) answer {
				return p.stopped(ctx, a, disks, earlier)
			}})
	}
	for _, a := range p.apps {
		if a.provides() {
			list = append(list, question{
				id: a.id("mount"), app: a.name, container: a.container.Name, after: []string{a.id("running")},
				ask: func(ctx context.Context) answer { return p.mountWorks(ctx, a) },
			})
		}
	}
	for _, a := range p.apps {
		list = append(list, p.sees(a)...)
		list = append(list, p.sharesNetwork(a)...)
	}
	// An app that uses a VPN waits for every check of it, so the VPN comes first.
	inOrder := slices.Clone(p.apps)
	slices.SortStableFunc(inOrder, func(a, b app) int { return rankVPN(a) - rankVPN(b) })
	for _, a := range inOrder {
		c := p.newClient(a)
		p.clients[a.container.Name] = c
		list = append(list, p.throughVPN(a)...)
		for _, k := range a.pack.Checks {
			after := []string{a.id("running")}
			if p.borrows(a) {
				after = append(after, a.id("network"))
			}
			for _, id := range k.After {
				after = append(after, p.idsFor(a, id)...)
			}
			switch {
			case k.Read != "":
				list = append(list, p.playback(a, c, k, after)...)
				continue
			case k.Paths != "":
				list = append(list, p.folders(a, c, k, after)...)
				continue
			}
			list = append(list, question{
				id: a.id(k.ID), app: a.name, container: a.container.Name, after: after,
				ask: func(ctx context.Context) answer { return p.check(ctx, a, c, k) },
			})
		}
	}
	for _, a := range p.apps {
		for _, l := range a.pack.Links {
			list = append(list, p.reaches(a, l)...)
			list = append(list, p.linksFiles(a, l)...)
		}
	}
	return list
}

// idsFor returns the questions behind a name in a check's after list. A link has several.
func (p planner) idsFor(a app, name string) []string {
	ids := []string{a.id(name)}
	for _, l := range a.pack.Links {
		if l.ReachID() == name {
			for _, b := range p.peers(a, l) {
				ids = append(ids, a.id(name)+"@"+b.container.Name)
			}
		}
	}
	return ids
}

func rankVPN(a app) int {
	if a.pack.Job == pack.VPN {
		return 0
	}
	return 1
}

func (a app) id(check string) string { return a.container.Name + "/" + check }

func (p planner) running(ctx context.Context, a app) answer {
	s, name := a.container.State, a.container.Name
	found := answer{status: pack.Broken, down: true}
	problem := ""
	switch {
	case s.Restarting:
		problem = "keeps restarting"
		found.fix = a.readLogs()
	case s.Paused:
		problem = "is paused"
		found.fix = a.simply("Let it run again.", Unpause)
	case !s.Running:
		problem = "stopped"
		found.fix = a.simply("Start it again.", Start)
		if !s.FinishedAt.IsZero() {
			found.stopped = &s.FinishedAt
		}
	default:
		return answer{status: pack.OK, say: a.name + " is running."}
	}
	found.say = fmt.Sprintf("%s %s.", a.name, problem)
	found.evidence = []string{fmt.Sprintf("Container %s %s. Its last exit code was %d.", name, problem, s.ExitCode)}
	if a.provides() {
		found.say = fmt.Sprintf("The mount died because %s %s.", a.name, problem)
		if dead := p.deadMounts(ctx, a); len(dead) > 0 && !s.Paused {
			found.evidence = append(found.evidence, "It left a dead mount at "+strings.Join(dead, " and ")+".")
			found.fix = a.clearAndRestart("dead", dead)
		}
	}
	return found
}

// deadMounts returns the paths of the app's mounts that have no program behind
// them any more. A mount inside another one comes first.
func (p planner) deadMounts(ctx context.Context, a app) []string {
	var dead []string
	for _, e := range slices.Backward(p.mountsOf(a)) {
		if p.cfg.Probe(ctx, e.Path) == mounts.Dead {
			dead = append(dead, e.Path)
		}
	}
	return dead
}

// Docker allows only letters, digits, "_", "." and "-" in a container's name,
// so the commands below can't hold anything else. A path can, so
// clearAndRestart puts one in a command only if it is plain.
var plainPath = regexp.MustCompile(`^/[A-Za-z0-9/_.-]*$`)

// clearAndRestart is for an app that can't mount again over what it left
// behind. state says what is wrong with the mounts at these paths. Croft clears
// them itself only if the app's own command names them, because another program
// can mount something in the same folder.
func (a app) clearAndRestart(state string, paths []string) *Fix {
	command := ""
	var steps []Step
	mine := true
	for _, path := range paths {
		if !plainPath.MatchString(path) {
			return &Fix{Say: fmt.Sprintf("Unmount %q, which is %s, then start %s again.", path, state, a.name)}
		}
		command += "sudo umount -l " + path + " && "
		mine = mine && a.names(mounts.Entry{Path: path})
		if slices.ContainsFunc(paths, func(outer string) bool { return outer != path && within(path, outer) }) {
			continue // It goes when the one around it goes, and Docker can't share a folder that is dead.
		}
		clear := a.step(Unmount)
		clear.Image, clear.Path = a.container.ImageID, path
		steps = append(steps, clear)
	}
	restart := a.step(Restart)
	fix := &Fix{Say: "Clear the " + state + " mount, then start " + a.name + " again.", Command: command + restart.Command()}
	if mine {
		fix.Steps = append(steps, restart)
	}
	return fix
}

func (a app) readLogs() *Fix {
	return &Fix{Say: "See what it says about the problem.", Command: "docker logs --tail 50 " + a.container.Name}
}

func (a app) restart() *Fix {
	return a.simply("Restart it.", Restart)
}

func (p planner) mountWorks(ctx context.Context, a app) answer {
	found := p.mountsOf(a)
	if len(found) == 0 {
		return answer{status: pack.Broken, down: true, say: a.name + " is running, but it hasn't mounted anything.", fix: a.readLogs()}
	}
	for _, e := range found {
		state := p.cfg.Probe(ctx, e.Path)
		evidence := []string{fmt.Sprintf("%s is %s.", e.Path, state)}
		switch state {
		case mounts.Live:
		case mounts.Dead:
			if p.sharesFolder(a) && !a.names(e) {
				return answer{status: pack.Unknown, say: "Croft found a dead mount, but can't tell which app it belongs to.", evidence: evidence}
			}
			return answer{status: pack.Broken, down: true, say: "The mount died, although " + a.name + " is still running.", evidence: evidence, fix: a.clearAndRestart("dead", p.deadMounts(ctx, a))}
		case mounts.Stuck:
			stuck := answer{status: pack.Broken, down: true, say: "The mount isn't responding.", evidence: evidence, fix: a.restart()}
			if !p.sharesFolder(a) || a.names(e) {
				// An app that hangs has to be killed, and then it leaves the mount behind.
				stuck.fix = a.clearAndRestart("stuck", []string{e.Path})
			}
			return stuck
		default:
			return answer{status: pack.Unknown, say: "Croft can't look inside the mount.", evidence: evidence}
		}
	}
	return answer{status: pack.OK, say: "The mount works."}
}
