package engine

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// About is what a person sees of an app beside its checks. Croft gets it from
// Docker and the pack, and never looks inside a folder for it.
type About struct {
	Pack  string     `json:"pack"`
	What  string     `json:"what"`
	Group pack.Group `json:"group"`
	// Port is where its page is on this machine. It is 0 without one.
	Port    int      `json:"port,omitempty"`
	Version string   `json:"version,omitempty"`
	Folders []Shared `json:"folders,omitempty"`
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

// about describes an app. fault returns the cause behind the result with an ID, or "".
func (p planner) about(a app, fault func(id string) string) About {
	about := About{
		Pack: a.pack.ID, What: a.pack.What, Group: a.pack.Group(),
		Port: p.page(a), Version: a.version(), Folders: p.folderNames(a),
	}
	about.Restart, about.NoRestart = p.restartAll(a.container, fault, nil)
	return about
}

// page returns the port on this machine that leads to a's own page.
func (p planner) page(a app) int {
	if a.pack.Run == nil {
		return 0
	}
	inside, ok := a.pack.Run.Ports[pack.Page]
	if !ok {
		return 0
	}
	if a.pack.API != nil && a.pack.API.Port == pack.Page {
		inside = a.port // Its settings can have another one.
	}
	home := p.home(a.container)
	if home.HostNetwork {
		return inside
	}
	found := 0
	for _, o := range home.Published {
		// An address of its own can be one that only this machine can use.
		if o.Inside == inside && (found == 0 || o.IP == "") {
			found = o.Outside
			if o.IP == "" {
				break
			}
		}
	}
	return found
}

// These find a version at the start of a tag, such as "v3.5.2" or
// "version-7.0.3.10918". A tag that is only one number says less than the
// image's label does.
var (
	version  = regexp.MustCompile(`^(?:version-)?v?(\d+(?:\.\d+)+(?:-(?:alpha|beta|rc)[.\d]*)?)`)
	oneLevel = regexp.MustCompile(`^v?(\d+)(?:-|$)`)
)

// version returns the version that a runs, or "" if nothing says so.
func (a app) version() string {
	image, _, _ := strings.Cut(a.container.Image, "@")
	tag := ""
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		tag = image[i+1:]
	}
	for _, text := range []string{tag, a.container.Env[a.pack.Recognise.VersionEnv], a.container.Version} {
		if found := version.FindStringSubmatch(text); found != nil {
			return found[1]
		}
	}
	if found := oneLevel.FindStringSubmatch(tag); found != nil {
		return found[1]
	}
	return ""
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
func (p planner) restartAll(c docker.Container, fault func(id string) string, earlier []string) ([]Step, Refusal) {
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
		if no := p.keepsFromStarting(a, fault); no != "" {
			return nil, no
		}
	}
	steps := []Step{a.step(Restart)}
	earlier = append(earlier, c.ID)
	for _, other := range p.containers {
		uses := other.NetworkOf != "" && (other.NetworkOf == c.ID || other.NetworkOf == c.Name)
		if !uses || !other.State.Running || slices.Contains(earlier, other.ID) {
			continue
		}
		more, no := p.restartAll(other, fault, earlier)
		if no != "" {
			return nil, no
		}
		steps = append(steps, more...)
	}
	return steps, ""
}

// keepsFromStarting says why a might not work again after a restart, or why
// another app might not. It returns "" if there is no such reason.
func (p planner) keepsFromStarting(a app, fault func(id string) string) Refusal {
	broken := func(ids ...string) bool {
		return slices.ContainsFunc(ids, func(id string) bool { return fault(id) != "" })
	}
	switch {
	case broken(p.settingsDisks(a)...):
		return Refusal(a.name + " might not start again, because the disk with its settings is full")
	case broken(p.databaseWorks(a)...):
		return Refusal(a.name + " might not start again, because its database doesn't work")
	}
	for _, provider := range p.apps {
		mine := provider.container.ID == a.container.ID
		if provider.provides() && (mine || a.uses(provider)) && broken(provider.id("running"), provider.id("mount")) {
			return Refusal(a.name + " might not start again, because the mount of " + provider.name + " doesn't work. Fix that first")
		}
	}
	if !a.provides() {
		return ""
	}
	// Croft can't tell when the mount is back, so it can't restart these after it.
	for _, o := range p.containers {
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
