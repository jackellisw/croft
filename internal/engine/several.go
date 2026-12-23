package engine

import (
	"context"
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/pack"
)

// Several is one container that holds several apps. Croft can't check those,
// because each app needs a container of its own for that.
type Several struct {
	Container docker.Container
	Held      []Held
	// Unseen are shared folders that Croft couldn't look into, or didn't want to.
	// There can be more apps in those.
	Unseen []string
}

// A Held is one app in such a container. Folder has its settings on this machine.
type Held struct {
	Pack   pack.Pack
	Folder string
}

// FindSeveral looks for a container with several apps, by the names of their
// files. It opens no file and calls no app. Without one, the answer has no
// container, and Unseen says where else one could be.
func FindSeveral(ctx context.Context, cfg Config) (Several, error) {
	p, _, err := inStack(ctx, cfg)
	if err != nil {
		return Several{}, err
	}
	return p.several(ctx), ctx.Err()
}

func (p planner) several(ctx context.Context) Several {
	var wants []appkey.Want
	for _, one := range p.cfg.Packs {
		if files := filesOf(one); len(files) > 0 {
			wants = append(wants, appkey.Want{ID: one.ID, Names: namesOf(one), Files: files})
		}
	}
	var none Several
	for _, c := range p.containers {
		if _, known := Known(c, p.cfg.Packs); known || !c.State.Running {
			continue
		}
		s := p.held(ctx, c, wants)
		if len(packsIn(s.Held)) > 1 {
			return s
		}
		for _, folder := range s.Unseen {
			if !slices.Contains(none.Unseen, folder) {
				none.Unseen = append(none.Unseen, folder)
			}
		}
	}
	return none
}

// held looks for the settings of apps in what a container shares.
func (p planner) held(ctx context.Context, c docker.Container, wants []appkey.Want) Several {
	s := Several{Container: c}
	for _, m := range c.Mounts {
		if ofSystem(m) {
			continue
		}
		if p.cfg.Seek == nil || filesystem(p.table, m.Source).Far() {
			s.Unseen = append(s.Unseen, m.Source)
			continue
		}
		found, whole := p.cfg.Seek(ctx, m.Source, []string{path.Base(m.Source), path.Base(m.Destination)}, wants)
		if !whole {
			s.Unseen = append(s.Unseen, m.Source)
		}
		for _, place := range found {
			folder := path.Join(m.Source, place.Folder)
			i := slices.IndexFunc(p.cfg.Packs, func(known pack.Pack) bool { return known.ID == place.ID })
			// Two shares can lead to one folder.
			if i >= 0 && !slices.ContainsFunc(s.Held, func(h Held) bool { return h.Folder == folder && h.Pack.ID == place.ID }) {
				s.Held = append(s.Held, Held{Pack: p.cfg.Packs[i], Folder: folder})
			}
		}
	}
	slices.SortFunc(s.Held, func(a, b Held) int { return strings.Compare(a.Pack.Name+a.Folder, b.Pack.Name+b.Folder) })
	return s
}

// packsIn lists the IDs of the apps, each once.
func packsIn(held []Held) []string {
	var ids []string
	for _, h := range held {
		if !slices.Contains(ids, h.Pack.ID) {
			ids = append(ids, h.Pack.ID)
		}
	}
	return ids
}

// ofSystem reports whether a share is a part of this machine's own system.
func ofSystem(m docker.Mount) bool {
	in := func(folder string) bool { return within(m.Source, folder) || within(m.Destination, folder) }
	return m.Source == "" || path.Clean(m.Source) == "/" || path.Clean(m.Destination) == "/" || slices.ContainsFunc(notFilms, in)
}

// filesOf returns the files that show where an app has its settings.
func filesOf(p pack.Pack) []string {
	if p.Moves != nil {
		return p.Moves.Files
	}
	if p.API == nil || p.Run == nil {
		return nil
	}
	for _, source := range p.API.Key {
		for _, folder := range p.Run.Folders {
			if rest, ok := strings.CutPrefix(source.File, folder+"/"); ok {
				return []string{rest}
			}
		}
	}
	return nil
}

// namesOf returns the names that a folder with the app's settings can have.
func namesOf(p pack.Pack) []string {
	names := []string{p.ID, strings.ToLower(p.Name), p.Name}
	for _, image := range p.Recognise.Images {
		if name := path.Base(image); !strings.ContainsAny(name, `*?[\`) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return slices.DeleteFunc(slices.Compact(names), func(name string) bool { return strings.Contains(name, "/") })
}
