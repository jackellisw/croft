package setup

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Newer finds the image to update an app in s to, and writes the Compose file
// that names it. Nothing else in the file changes, so no other app starts again.
func (s Stack) Newer(container string, packs []pack.Pack) (engine.Pinned, error) {
	i := slices.IndexFunc(packs, func(p pack.Pack) bool { return s.has(p.ID) && s.container(p) == container && p.Run != nil })
	if i < 0 || s.images[packs[i].ID] == "" {
		return engine.Pinned{}, engine.Refusal("Croft didn't build container " + container)
	}
	has, next := s.images[packs[i].ID], Stack{}.image(packs[i])
	if has == next {
		return engine.Pinned{}, engine.UpToDate
	}
	if compareVersions(version(next), version(has)) < 0 {
		return engine.Pinned{}, engine.Refusal(packs[i].Name + " is newer than this Croft knows. Get a newer Croft first")
	}
	text := s.text[:strings.LastIndex(s.text, sum)]
	if strings.Count(text, has) != 1 {
		return engine.Pinned{}, engine.Refusal("Croft can't find the image of " + packs[i].Name + " in the Compose file")
	}
	text = string(seal([]byte(strings.Replace(text, has, next, 1))))
	return engine.Pinned{Image: next, File: engine.File{Path: s.File(), Old: s.text, Text: text, UID: s.UID, GID: s.GID}}, nil
}

// version returns the tag of an image that has a tag and a digest.
func version(image string) string {
	image, _, _ = strings.Cut(image, "@")
	return image[strings.LastIndex(image, ":")+1:]
}

var digits = regexp.MustCompile(`[0-9]+`)

// compareVersions compares the numbers in two versions, from left to right.
func compareVersions(a, b string) int {
	numbers := func(text string) []int {
		var list []int
		for _, found := range digits.FindAllString(text, -1) {
			n, _ := strconv.Atoi(found) // One that is too large counts as the largest.
			list = append(list, n)
		}
		return list
	}
	return slices.CompareFunc(numbers(a), numbers(b), cmp.Compare[int])
}
