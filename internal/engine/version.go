package engine

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/pack"
)

// These read a version from the start of a text, such as "v3.5.2",
// "version-7.0.3.10918" or "4.0.17-ls300". What a builder adds behind it is left out.
var (
	dotted = regexp.MustCompile(`^(?:version-)?v?(\d+(?:\.\d+)+(?:-(?:alpha|beta|rc)[.\d]*)?)`)
	// whole has at least three numbers. A shorter one, such as 10 or 10.11, is
	// often a tag that moves on to the next version.
	whole  = regexp.MustCompile(`^(?:version-)?v?\d+(?:\.\d+){2}`)
	single = regexp.MustCompile(`^v?(\d+)(?:-|$)`)
)

// version is the version that the app runs, or "" if nothing names it.
func (a app) version() string {
	c := a.container
	_, digest, _ := strings.Cut(c.Image, "@")
	return versionOf(a.pack, c.Image, digest, c.Env[a.pack.Recognise.VersionEnv], c.Version)
}

// versionOf returns the version of an image, or "" if nothing names it. A digest
// names none, unless the pack knows it. said is what the image says about
// itself. That can be about something that it was built from, so a whole version
// in its tag comes first.
func versionOf(p pack.Pack, image, digest string, said ...string) string {
	name, _, _ := strings.Cut(image, "@")
	_, tag := splitTag(name)
	var texts []string
	if whole.MatchString(tag) {
		texts = append(texts, tag)
	}
	if p.Run != nil && digest != "" && p.Run.Digest == digest {
		texts = append(texts, p.Run.Version)
	}
	for _, text := range slices.Concat(texts, said, []string{tag}) {
		if found := dotted.FindStringSubmatch(text); found != nil {
			return found[1]
		}
	}
	if found := single.FindStringSubmatch(tag); found != nil {
		return found[1]
	}
	return ""
}

// newVersion is the version that an update brings, or "" if nothing names it.
// An image can change without a new version, and then there is nothing to say.
func newVersion(ctx context.Context, cfg Config, a app, image, digest string) string {
	tagged, _, pinned := strings.Cut(image, "@")
	name, tag := splitTag(tagged)
	if !pinned && !whole.MatchString(tag) {
		image = name // This tag moved on, so it can't tell the two versions apart.
	}
	// Docker knows what is in the new image only if somebody downloaded it already.
	found := versionOf(a.pack, image, digest, cfg.Docker.Version(ctx, name+"@"+digest))
	if found == a.version() {
		return ""
	}
	return found
}

// splitTag splits an image's name from its tag.
func splitTag(image string) (name, tag string) {
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		return image[:i], image[i+1:]
	}
	return image, ""
}
