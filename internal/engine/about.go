package engine

import (
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// About is what a person sees of an app beside its checks. Croft gets it from
// Docker and the pack, and never looks inside a folder for it.
type About struct {
	What  string     `json:"what"`
	Group pack.Group `json:"group"`
	// Port is where its page is on this machine. It is 0 without one, and while
	// the app is stopped.
	Port int `json:"port,omitempty"`
	// Everywhere means that other devices at home can open that page too. At is
	// the one address of this machine that it answers on, if it isn't all of them.
	Everywhere bool     `json:"everywhere,omitempty"`
	At         string   `json:"at,omitempty"`
	Folders    []Shared `json:"folders,omitempty"`
	// Restart are the steps that restart the app, and every container that
	// would lose its network by that. Without any, NoRestart says why.
	Restart   []Step  `json:"-"`
	NoRestart Refusal `json:"-"`
}

// Shared is a folder on this machine that an app can use.
type Shared struct {
	Path string `json:"path"`
	// What is a plain name for it.
	What string `json:"what"`
}

// about describes an app. found returns the result with an ID.
func (p planner) about(a app, found func(id string) Result) About {
	about := About{
		What: a.pack.What, Group: a.pack.Group(),
		Folders: p.folderNames(a),
	}
	about.Port, about.At = p.page(a)
	about.Everywhere = about.Port != 0 && about.At == ""
	about.Restart, about.NoRestart = p.restartAll(a.container, found, nil)
	return about
}

// page returns the port on this machine that leads to a's own page, and the
// address if only one leads there.
func (p planner) page(a app) (port int, at string) {
	home := p.home(a.container)
	if a.pack.Run == nil || !a.container.State.Running || !home.State.Running {
		return 0, ""
	}
	inside, ok := a.pack.Run.Ports[pack.Page]
	if !ok {
		return 0, ""
	}
	if a.pack.API != nil && a.pack.API.Port == pack.Page {
		inside = a.port // Its settings can have another one.
	}
	if home.HostNetwork {
		return inside, ""
	}
	for _, o := range home.Published {
		switch {
		case o.Inside != inside:
		case o.IP == "":
			return o.Outside, ""
		case port == 0:
			port, at = o.Outside, o.IP
		}
	}
	return port, at
}

// system lists folders of the machine itself. An app that has a file from there,
// such as the clock's, doesn't keep anything in it.
var system = []string{"/etc", "/dev", "/proc", "/sys", "/run", "/var/run"}

// folderNames lists the folders on this machine that a container shares.
func (p planner) folderNames(a app) []Shared {
	var found []Shared
	for _, m := range a.container.Mounts {
		at := path.Clean(m.Source)
		isSystem := slices.ContainsFunc(system, func(folder string) bool { return within(at, folder) })
		if m.Name != "" || !path.IsAbs(m.Source) || isSystem || slices.ContainsFunc(found, func(s Shared) bool { return s.Path == at }) {
			continue
		}
		found = append(found, Shared{Path: at, What: p.folderName(a, m)})
	}
	slices.SortFunc(found, func(a, b Shared) int { return strings.Compare(a.Path, b.Path) })
	return found
}

func (p planner) folderName(a app, m docker.Mount) string {
	if a.pack.Run != nil {
		for name, inside := range a.pack.Run.Folders {
			switch {
			case !within(m.Destination, inside):
			case name == "config":
				return "Settings"
			default:
				return plainName(name)
			}
		}
	}
	for _, provider := range p.apps {
		if !provider.provides() {
			continue
		}
		if slices.ContainsFunc(p.mountsOf(provider), func(e mounts.Entry) bool {
			return within(m.Source, e.Path) || path.Dir(e.Path) == path.Clean(m.Source)
		}) {
			return "Streamed films"
		}
	}
	return plainName(path.Base(path.Clean(m.Source)))
}

// plainName turns a folder's name into words.
func plainName(name string) string {
	name = strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ").Replace(clean(name)))
	switch name {
	case "", "/":
		return "Everything"
	case "tv":
		return "TV"
	}
	first := []rune(name)
	return strings.ToUpper(string(first[:1])) + string(first[1:])
}

// restartAll returns the steps that restart a container, and then every one that
// uses its network, because those lose it. It refuses if something could stay
// broken afterwards. earlier lists the containers that a step restarts already.
func (p planner) restartAll(c docker.Container, found func(id string) Result, earlier []string) ([]Step, Refusal) {
	a, known := p.appIn(c)
	if !known {
		a = app{container: c, name: "container " + c.Name}
	}
	if !c.State.Running || c.State.Paused || c.State.Restarting {
		return nil, Refusal(a.name + " isn't running")
	}
	if home := p.home(c); c.NetworkOf != "" && (home.ID == c.ID || !home.State.Running) {
		return nil, Refusal(a.name + " couldn't start again, because the network that it uses is gone")
	}
	if known {
		if no := p.keepsFromStarting(a, found); no != "" {
			return nil, no
		}
	}
	for _, other := range p.outside {
		if other.State.Running && usesNetwork(other, c) {
			return nil, Refusal("container " + other.Name + ", which isn't in this stack, uses its network")
		}
	}
	steps := []Step{a.step(Restart)}
	earlier = append(earlier, c.ID)
	for _, other := range p.containers {
		if !usesNetwork(other, c) || !other.State.Running || slices.Contains(earlier, other.ID) {
			continue
		}
		more, no := p.restartAll(other, found, earlier)
		if no != "" {
			return nil, no
		}
		steps = append(steps, more...)
	}
	return steps, ""
}

// keepsFromStarting says why a might not work again after a restart, or why
// another app might not. It returns "" if there is no such reason.
func (p planner) keepsFromStarting(a app, found func(id string) Result) Refusal {
	broken := func(ids ...string) bool {
		return slices.ContainsFunc(ids, func(id string) bool { return causeOf(found(id)) != "" })
	}
	loading := func(b app) bool {
		return slices.ContainsFunc(b.pack.Checks, func(k pack.Check) bool { return found(b.id(k.ID)).Loading })
	}
	switch {
	case loading(a):
		return Refusal(a.name + " isn't ready yet, and a restart would make it begin again")
	case broken(p.settingsDisks(a)...):
		return Refusal(a.name + " might not start again, because the disk with its settings is full")
	case broken(p.databaseWorks(a)...):
		return Refusal(a.name + " might not start again, because its database doesn't work")
	}
	for _, provider := range p.apps {
		mine := provider.container.ID == a.container.ID
		if !provider.provides() || !mine && !a.uses(provider) {
			continue
		}
		if behind := found(causeOf(found(provider.id("mount")))); behind.Loading {
			return Refusal("the films from " + behind.App + " aren't there yet. Wait until it is ready")
		}
		if broken(provider.id("running"), provider.id("mount")) {
			return Refusal(a.name + " might not start again, because the mount of " + provider.name + " doesn't work. Fix that first")
		}
	}
	if !a.provides() {
		return ""
	}
	// Croft can't tell when the mount is back, so it can't restart these after it.
	for _, o := range slices.Concat(p.containers, p.outside) {
		other, known := p.appIn(o)
		if !known {
			other = app{container: o, name: "container " + o.Name}
		}
		if o.ID == a.container.ID || !o.State.Running || known && !other.uses(a) || other.follows(a) {
			continue
		}
		return Refusal(other.name + " would lose the streamed films, because it only sees a mount that was there first")
	}
	return ""
}
