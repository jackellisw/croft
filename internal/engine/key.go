package engine

import (
	"context"
	"path"
	"strings"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/pack"
)

// findKey returns the key for a's API, or why there is none. A key that the
// user gave Croft comes first, then the places the pack lists.
func (p planner) findKey(ctx context.Context, a app) (key string, why []string) {
	if key := p.cfg.Keys[a.container.Name]; key != "" {
		return key, nil
	}
	for _, source := range a.pack.API.Key {
		if source.Env != "" {
			if key := a.container.Env[source.Env]; key != "" {
				return key, nil
			}
			continue
		}
		root, file, ok := a.settings(source.File)
		if !ok {
			why = append(why, source.File+" isn't shared with this machine.")
			continue
		}
		key, state := p.cfg.ReadKey(ctx, root, file, source)
		switch state {
		case appkey.Found:
			return key, nil
		case appkey.Denied:
			why = append(why, "Croft isn't allowed to read "+path.Join(root, file)+".")
		case appkey.Missing:
			why = append(why, "There is no key in "+path.Join(root, file)+".")
		default:
			why = append(why, "Croft couldn't read "+path.Join(root, file)+".")
		}
	}
	return "", why
}

// settings finds a file from inside the container on this machine. It returns
// the shared folder and the file's path below it.
func (a app) settings(inside string) (root, file string, ok bool) {
	m, ok := a.mountFor(inside)
	if !ok {
		return "", "", false
	}
	if file = strings.TrimPrefix(strings.TrimPrefix(path.Clean(inside), path.Clean(m.Destination)), "/"); file == "" {
		return path.Dir(m.Source), path.Base(m.Source), true // The file itself is shared.
	}
	return m.Source, file, true
}

// keyVariables lists the environment variables that can hold a key.
func keyVariables(packs []pack.Pack) []string {
	var names []string
	for _, p := range packs {
		if p.API == nil {
			continue
		}
		for _, source := range p.API.Key {
			if source.Env != "" {
				names = append(names, source.Env)
			}
		}
	}
	return names
}
