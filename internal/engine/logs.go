package engine

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Logs returns the last lines that an app wrote, without the secrets that
// Croft knows or recognises. It reads only the logs of apps that Croft knows.
func Logs(ctx context.Context, cfg Config, container string, lines int) ([]string, error) {
	p, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == container })
	if i < 0 {
		return nil, fmt.Errorf("croft doesn't know an app in a container called %q", container)
	}
	found, err := cfg.Docker.Logs(ctx, p.apps[i].container.ID, lines)
	if err != nil {
		return nil, err
	}
	// An app's log can quote the key of any app it talks to.
	keys := slices.Collect(maps.Values(cfg.Keys))
	for _, a := range p.apps {
		if a.pack.API != nil {
			keys = append(keys, p.findKey(ctx, a).key, p.keyForApps(ctx, a))
		}
	}
	replace := hider(keys)
	for i, line := range found {
		found[i] = shorten(scrub(replace(line)))
	}
	return found, nil
}

// These find secrets by how they look. They hide too much rather than too little.
var (
	named  = regexp.MustCompile(`(?i)((?:api[-_ ]?key|token|passw(?:or)?d|pass|secret|cookie|session|user(?:name)?|e-?mail)["']?\s*[:=]\s*["']?)[^\s"',;&<>()\[\]{}]+`)
	bearer = regexp.MustCompile(`(?i)(authorization["']?\s*[:=]\s*["']?(?:[a-z]+\s+)?|bearer\s+|basic\s+)[a-z0-9+/=._~-]{6,}`)
	random = regexp.MustCompile(`\b(?:[0-9a-fA-F]{20,}|[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|[A-Za-z0-9_-]{32,})\b`)
	email  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	// A login on a line of its own, and an address with a password as part of its path.
	pair   = regexp.MustCompile(`\b([\w-]+:)[A-Za-z0-9]{20,}\b`)
	inPath = regexp.MustCompile(`(/s/)[^/\s?"']+`)
	colour = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
)

func scrub(line string) string {
	line = strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, colour.ReplaceAllString(line, ""))
	line = clean(line)
	line = bearer.ReplaceAllString(line, "$1"+hidden)
	line = named.ReplaceAllString(line, "$1"+hidden)
	line = pair.ReplaceAllString(line, "$1"+hidden)
	line = inPath.ReplaceAllString(line, "$1"+hidden)
	line = email.ReplaceAllString(line, hidden)
	return random.ReplaceAllString(line, hidden)
}
