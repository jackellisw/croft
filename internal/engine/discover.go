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
}

func recognise(containers []docker.Container, packs []pack.Pack) (apps []app, unknown []string) {
	unknown = []string{}
	count := map[string]int{}
	for _, c := range containers {
		i := slices.IndexFunc(packs, func(p pack.Pack) bool { return matches(p.Recognise, c) })
		if i < 0 {
			unknown = append(unknown, c.Name)
			continue
		}
		apps = append(apps, app{container: c, pack: packs[i], name: packs[i].Name})
		count[packs[i].ID]++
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

func matches(r pack.Recognise, c docker.Container) bool {
	if r.Command != "" && !slices.Contains(strings.Fields(strings.Join(c.Args, " ")), r.Command) {
		return false
	}
	name := imageName(c.Image)
	return slices.ContainsFunc(r.Images, func(pattern string) bool {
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

// provides reports whether the app's container shares its mounts with the machine.
func (a app) provides() bool { return len(a.pack.Provides) > 0 }

// sharedMounts returns the FUSE mounts in table that sit in a folder the app shares back to the machine.
func (a app) sharedMounts(table []mounts.Entry) []mounts.Entry {
	var found []mounts.Entry
	for _, e := range table {
		if e.FUSE() && slices.ContainsFunc(a.sharedFolders(), func(f string) bool { return within(e.Path, f) }) {
			found = append(found, e)
		}
	}
	return found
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
	best := docker.Mount{}
	for _, m := range a.container.Mounts {
		if within(inside, m.Destination) && len(m.Destination) > len(best.Destination) {
			best = m
		}
	}
	if best.Destination == "" {
		return "", false
	}
	return path.Join(best.Source, strings.TrimPrefix(path.Clean(inside), best.Destination)), true
}

func within(p, folder string) bool {
	p, folder = path.Clean(p), path.Clean(folder)
	return p == folder || strings.HasPrefix(p, strings.TrimSuffix(folder, "/")+"/")
}
