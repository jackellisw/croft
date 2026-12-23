package engine

import (
	"cmp"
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
	// outside has the containers that Croft doesn't look after. A change must not hurt them.
	outside []docker.Container
	apps    []app
	// main is the container that Config.Main picks, or empty.
	main  string
	table []mounts.Entry
	// clients holds one client for each app, by container name.
	clients map[string]*client
}

// questions lists what to find out. Nothing a question depends on may depend on it.
func (p planner) questions() []question {
	list := p.rooms()
	for _, a := range p.apps {
		disks, data := p.settingsDisks(a), p.databaseWorks(a)
		list = append(list, question{id: a.id("running"), topic: pack.Running, app: a.name, container: a.container.Name, first: slices.Concat(disks, data),
			askWith: func(ctx context.Context, earlier func(string) Result) answer {
				return p.stopped(ctx, a, disks, data, earlier)
			}})
	}
	for _, a := range p.apps {
		if a.provides() {
			behind := p.behind(a)
			list = append(list, question{
				id: a.id("mount"), topic: pack.Storage, app: a.name, container: a.container.Name, after: []string{a.id("running")}, first: slices.Concat(behind...),
				askWith: func(ctx context.Context, earlier func(string) Result) answer {
					fault := faultBehind(behind, earlier)
					if fault != "" && earlier(fault).Loading {
						return blocked(fault) // The mount can look empty, dead or stuck now, and it is none of them.
					}
					return p.mountWorks(ctx, a, fault)
				},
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
			for _, l := range a.pack.Links {
				if l.Settings != nil {
					after = append(after, p.idsFor(a, l.ReachID())...)
				}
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
			var links []string
			for _, l := range a.pack.Links {
				if slices.Contains(k.After, l.ReachID()) {
					links = append(links, p.idsFor(a, l.ReachID())...)
				}
			}
			list = append(list, question{
				id: a.id(k.ID), topic: a.pack.TopicOf(k), app: a.name, container: a.container.Name, first: links,
				after: slices.DeleteFunc(after, func(id string) bool { return slices.Contains(links, id) }),
				askWith: func(ctx context.Context, earlier func(string) Result) answer {
					cause := ""
					for _, id := range links {
						cause = cmp.Or(cause, causeOf(earlier(id)))
					}
					found := p.check(ctx, a, c, k)
					// One app that is down must not hide what a says about another.
					if cause == "" || found.status == pack.Broken && p.aboutAnother(ctx, a, k, found.say, earlier) {
						return found
					}
					return blocked(cause)
				},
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
		found.short = strings.TrimSuffix(found.say, ".")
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

// behind returns, for each app that the films in a's mount can come from, the
// questions that show whether that app works. An app that streams films and
// mounts them itself is the only one behind its own mount.
func (p planner) behind(a app) [][]string {
	var all [][]string
	for _, b := range p.gets(a) {
		ids := []string{b.id("running")}
		var names []string
		for _, k := range b.pack.Checks {
			// Any other check can depend on a mount itself.
			own := !slices.ContainsFunc(k.After, func(name string) bool { return !slices.Contains(names, name) })
			if own && k.Read == "" && k.Paths == "" {
				names, ids = append(names, k.ID), append(ids, b.id(k.ID))
			}
		}
		all = append(all, ids)
	}
	return all
}

// gets returns the apps that can get the films in a's mount.
func (p planner) gets(a app) []app {
	streams := func(b app) bool { return b.pack.Source.Streams() }
	return slices.DeleteFunc(slices.Clone(p.apps), func(b app) bool {
		return !streams(b) || b.container.ID != a.container.ID && (streams(a) || b.provides())
	})
}

// faultBehind returns the fault that keeps films from a mount, or "". While one
// of the apps behind it works, Croft can't tell which of them the mount uses.
func faultBehind(behind [][]string, earlier func(string) Result) string {
	fault := ""
	for _, ids := range behind {
		i := slices.IndexFunc(ids, func(id string) bool { return causeOf(earlier(id)) != "" })
		if i < 0 {
			return ""
		}
		fault = cmp.Or(fault, causeOf(earlier(ids[i])))
	}
	return fault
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

// mountWorks looks at the mounts of a. behind is the fault of the app that the
// films come from, if there is one. A mount can't answer without that app.
func (p planner) mountWorks(ctx context.Context, a app, behind string) answer {
	found := p.mountsOf(a)
	if len(found) == 0 {
		return answer{status: pack.Broken, down: true, say: a.name + " is running, but it hasn't mounted anything.", short: a.name + " hasn't mounted anything", fix: a.readLogs()}
	}
	for _, e := range found {
		state := p.cfg.Probe(ctx, e.Path)
		evidence := []string{fmt.Sprintf("%s is %s.", e.Path, state)}
		if behind != "" && state != mounts.Live && state != mounts.Dead {
			return blocked(behind)
		}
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
