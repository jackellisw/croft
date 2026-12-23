package engine

import (
	"context"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/pack"
)

// A foundKey is the key for one app's API, or why there is none.
type foundKey struct {
	key string
	// own means the key is the one in the app's own settings. An app can accept
	// other keys too, so only this one can show that a third app holds a wrong key.
	own bool
	why []string
}

// findKey looks for the key for a's API. A key that the user gave Croft comes
// first, then the places the pack lists.
func (p planner) findKey(ctx context.Context, a app) foundKey {
	if key := p.cfg.Keys[a.container.Name]; key != "" {
		return foundKey{key: key}
	}
	return p.readKey(ctx, a, a.pack.API.Key)
}

// keyForApps looks for the key that other apps send to a. It is the one in a's
// own settings, never one that the user gave Croft. An app that has none to read
// gets the one that Croft made in it.
func (p planner) keyForApps(ctx context.Context, a app) string {
	if len(a.pack.API.KeyForApps) > 0 {
		return p.readKey(ctx, a, a.pack.API.KeyForApps).key
	}
	if found := p.findKey(ctx, a); found.own || a.pack.MakesKey() {
		return found.key
	}
	return ""
}

// readKey goes through the places where a's settings can hold a key.
func (p planner) readKey(ctx context.Context, a app, sources []pack.KeySource) foundKey {
	var why []string
	for _, source := range sources {
		if source.Env != "" {
			if key := a.container.Env[source.Env]; key != "" {
				return foundKey{key: key, own: true}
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
			return foundKey{key: key, own: true}
		case appkey.Denied:
			why = append(why, "Croft isn't allowed to read "+path.Join(root, file)+".")
		case appkey.Missing:
			why = append(why, "There is no key in "+path.Join(root, file)+".")
		default:
			why = append(why, "Croft couldn't read "+path.Join(root, file)+".")
		}
	}
	return foundKey{why: why}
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

// hideKeys takes every key that Croft holds out of the results. An app's own
// messages can quote one. It also cuts what is too long.
func (p planner) hideKeys(results []Result) {
	replace := p.hider()
	hide := func(text string) string { return shorten(replace(text)) }
	for i := range results {
		r := &results[i]
		r.Say, r.Short = hide(r.Say), hide(r.Short)
		for j := range r.Evidence {
			r.Evidence[j] = hide(r.Evidence[j])
		}
		for j := range r.Notes {
			r.Notes[j] = hide(r.Notes[j])
		}
		if r.Fix != nil {
			r.Fix = &Fix{hide(r.Fix.Say), replace(r.Fix.Command), r.Fix.Steps}
		}
	}
}

// hider returns a function that takes every key that Croft holds out of a text.
func (p planner) hider() func(string) string {
	keys := slices.Collect(maps.Values(p.cfg.Keys))
	for _, c := range p.clients {
		keys = append(keys, c.found.key)
	}
	return hider(keys)
}

// hider returns a function that takes these keys out of a text.
func hider(keys []string) func(string) string {
	const shortest = 8 // A shorter text could be an ordinary word.
	var pairs []string
	for _, key := range keys {
		if len(key) >= shortest {
			pairs = append(pairs, key, hidden)
		}
	}
	return strings.NewReplacer(pairs...).Replace
}

// variables lists the environment variables that Croft reads. They hold a key,
// a place, a version, the number of the user that an app runs as, or a setting
// that a check looks at.
func variables(packs []pack.Pack) []string {
	var names []string
	for _, p := range packs {
		if p.Recognise.VersionEnv != "" {
			names = append(names, p.Recognise.VersionEnv)
		}
		if p.Run != nil {
			names = append(names, p.Run.UserEnv...)
		}
		for _, k := range p.Checks {
			names = append(names, k.Variables...)
		}
		for _, s := range p.Settings() {
			for _, source := range s.In {
				if source.Env != "" {
					names = append(names, source.Env)
				}
			}
		}
		if p.API == nil {
			continue
		}
		sources := slices.Concat(p.API.Key, p.API.KeyForApps, p.API.PortIn)
		for _, l := range p.Links {
			if l.Settings != nil {
				sources = slices.Concat(sources, l.Settings.Host, l.Settings.Port, l.Settings.Hidden)
			}
		}
		for _, source := range sources {
			if source.Env != "" {
				names = append(names, source.Env)
			}
		}
	}
	return names
}
