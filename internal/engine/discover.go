package engine

import (
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// An app is a container that a pack recognises.
type app struct {
	container docker.Container
	pack      pack.Pack
	// name is what people see. It includes the container's name when the stack has two of the same app.
	name string
	// port is where the app's API listens inside its network. It is 0 without an API.
	port int
	// inward means that the API answers only calls from the same network.
	inward bool
	// database is where the app's settings say that it keeps its data. It is nil
	// if they name no database.
	database *connection
}

func recognise(containers []docker.Container, packs []pack.Pack) (apps []app, unknown []string) {
	unknown = []string{}
	count := map[string]int{}
	for _, c := range containers {
		known, ok := Known(c, packs)
		if !ok {
			unknown = append(unknown, c.Name)
			continue
		}
		apps = append(apps, app{container: c, pack: known, name: known.Name})
		count[known.ID]++
	}
	for i, a := range apps {
		if count[a.pack.ID] > 1 {
			apps[i].name += " (" + a.container.Name + ")"
		}
	}
	slices.SortFunc(apps, func(a, b app) int { return strings.Compare(a.container.Name, b.container.Name) })
	slices.Sort(unknown)
	return apps, unknown
}

// Known reports whether a pack knows the app in a container.
func Known(c docker.Container, packs []pack.Pack) (pack.Pack, bool) {
	i := slices.IndexFunc(packs, func(p pack.Pack) bool { return matches(p.Recognise, c) })
	if i < 0 {
		return pack.Pack{}, false
	}
	known := packs[i]
	if m := known.Recognise.Moved; m != nil && imageIn(m.Images, c) {
		known = known.MovedTo(m.Folders)
	}
	return known, true
}

func matches(r pack.Recognise, c docker.Container) bool {
	if r.Command != "" && !slices.Contains(strings.Fields(strings.Join(c.Args, " ")), r.Command) {
		return false
	}
	return imageIn(r.Images, c)
}

// imageIn reports whether the container's image has one of these names.
func imageIn(images []string, c docker.Container) bool {
	name := imageName(c.Image)
	return slices.ContainsFunc(images, func(pattern string) bool {
		ok, _ := path.Match(pattern, name) // The loader has checked the pattern.
		return ok
	})
}

// imageName removes the registry, tag and digest: "example.org:5000/a/b:1@sha256:0" is "a/b".
func imageName(image string) string {
	image, _, _ = strings.Cut(image, "@")
	if first, rest, ok := strings.Cut(image, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		image = rest
	}
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

// provides reports whether the app gives the others a mount. For an app that
// gets the films itself that is optional, because another app can mount them.
// Such an app does it only if it shares a folder back to the machine.
func (a app) provides() bool {
	onlyMounts := a.pack.Job == pack.StreamMount && a.pack.Source == ""
	return len(a.pack.Provides) > 0 && (onlyMounts || len(a.sharedFolders()) > 0)
}

// mountsOf returns the FUSE mounts that a provides. They sit in a folder that a
// shares back to the machine. Several apps can share one folder. Then a mount
// belongs to the app whose command names its path.
func (p planner) mountsOf(a app) []mounts.Entry {
	var named, unclaimed []mounts.Entry
	for i, e := range p.table {
		switch {
		case slices.ContainsFunc(p.table[i+1:], func(later mounts.Entry) bool { return later.Path == e.Path }):
			// Another mount covers this one, so nobody sees it.
		case !e.FUSE() || !slices.ContainsFunc(a.sharedFolders(), func(f string) bool { return within(e.Path, f) }):
		case a.names(e):
			named = append(named, e)
		case !slices.ContainsFunc(p.apps, func(other app) bool { return other.provides() && other.names(e) }):
			unclaimed = append(unclaimed, e)
		}
	}
	if len(named) > 0 || len(a.saysWhere()) > 0 {
		return named
	}
	return unclaimed
}

// saysWhere returns the places in the folders it shares that the app's command
// names. Then a mount anywhere else belongs to another program.
func (a app) saysWhere() []string {
	var places []string
	for _, arg := range a.container.Args {
		host, ok := a.hostPath(arg)
		if ok && strings.HasPrefix(arg, "/") && slices.ContainsFunc(a.sharedFolders(), func(f string) bool { return within(host, f) }) {
			places = append(places, host)
		}
	}
	return places
}

// names reports whether the app's command mentions the place where e is mounted.
func (a app) names(e mounts.Entry) bool {
	return slices.ContainsFunc(a.container.Args, func(arg string) bool {
		host, ok := a.hostPath(arg)
		return ok && strings.HasPrefix(arg, "/") && host == path.Clean(e.Path)
	})
}

// sharesFolder reports whether another app could also have made a's mounts.
func (p planner) sharesFolder(a app) bool {
	return slices.ContainsFunc(p.apps, func(other app) bool {
		return other.provides() && other.container.Name != a.container.Name && slices.ContainsFunc(other.sharedFolders(), func(f string) bool {
			return slices.ContainsFunc(a.sharedFolders(), func(mine string) bool { return within(f, mine) || within(mine, f) })
		})
	})
}

func (a app) sharedFolders() []string {
	var folders []string
	for _, m := range a.container.Mounts {
		if m.Propagation == "rshared" || m.Propagation == "shared" {
			folders = append(folders, m.Source)
		}
	}
	return folders
}

// uses reports whether the app needs a folder that provider provides, and can see where provider puts it.
func (a app) uses(provider app) bool {
	needs := slices.ContainsFunc(a.pack.Needs, func(n pack.Need) bool {
		return n.Folder != "" && slices.Contains(provider.pack.Provides, n.Folder)
	})
	return needs && slices.ContainsFunc(a.container.Mounts, func(m docker.Mount) bool {
		return slices.ContainsFunc(provider.sharedFolders(), func(f string) bool {
			return within(m.Source, f) || within(f, m.Source)
		})
	})
}

// hostPath turns a path inside the container into one on the machine.
func (a app) hostPath(inside string) (string, bool) {
	m, ok := a.mountFor(inside)
	if !ok {
		return "", false
	}
	return path.Join(m.Source, strings.TrimPrefix(path.Clean(inside), path.Clean(m.Destination))), true
}

// mountFor returns the shared folder that holds a path inside the container.
func (a app) mountFor(inside string) (docker.Mount, bool) {
	best := docker.Mount{}
	for _, m := range a.container.Mounts {
		if within(inside, m.Destination) && len(m.Destination) > len(best.Destination) {
			best = m
		}
	}
	return best, best.Destination != ""
}

func within(p, folder string) bool {
	p, folder = path.Clean(p), path.Clean(folder)
	return p == folder || strings.HasPrefix(p, strings.TrimSuffix(folder, "/")+"/")
}
