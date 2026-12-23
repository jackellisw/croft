package setup

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Moved is what a stack keeps from the container that its first apps came out
// of. Those apps go on with their old settings, which have the old paths in them.
type Moved struct {
	// From is the name of that container.
	From string `yaml:"from"`
	// Apps are the pack IDs of the ones that came over.
	Apps []string `yaml:"apps"`
	// Shares are its folders, as in a Compose file. Every app sees them at the same place.
	Shares []string `yaml:"shares,omitempty"`
	// Ports are where such an app listens in its container, by app and name, if
	// that isn't the usual port.
	Ports map[string]int `yaml:"ports,omitempty"`
}

// share matches a folder of this machine at a place in a container.
var share = regexp.MustCompile(`^(/[A-Za-z0-9_.@+][A-Za-z0-9_.@+ -]*)+:((/[A-Za-z0-9_.@+][A-Za-z0-9_.@+ -]*)+)(:ro)?(:rslave|,rslave)?$`)

func (m *Moved) check() []error {
	if m == nil {
		return nil
	}
	var errs []error
	for _, text := range m.Shares {
		if !share.MatchString(text) {
			errs = append(errs, fmt.Errorf("moved.shares: %q must look like /srv/media:/media", text))
		}
	}
	for name, port := range m.Ports {
		if port < 1 || port > 65535 {
			errs = append(errs, fmt.Errorf("moved.ports: %s has no usable port", name))
		}
	}
	return errs
}

// cameOver reports whether the app came out of the old container.
func (s Stack) cameOver(p pack.Pack) bool {
	return s.wanted.Moved != nil && slices.Contains(s.wanted.Moved.Apps, p.ID)
}

// Moved returns the name of the container that apps in this stack came out of,
// and those that are still here. The name is empty if there was none.
func (s Stack) Moved() (from string, apps []pack.Pack) {
	if s.wanted.Moved == nil {
		return "", nil
	}
	return s.wanted.Moved.From, slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool { return !s.cameOver(p) })
}

// inner is the port that an app listens on in its container.
func (s Stack) inner(p pack.Pack, name string) int {
	if s.cameOver(p) {
		return cmp.Or(s.wanted.Moved.Ports[p.ID+"/"+name], p.Run.Ports[name])
	}
	return p.Run.Ports[name]
}

// withOldShares adds the old folders to the ones of an app that came later, so
// that it finds the films at the paths that the others tell it. Its own folders win.
func (s Stack) withOldShares(p pack.Pack, own []string) []string {
	if s.wanted.Moved == nil {
		return own
	}
	var taken []string
	for _, folder := range p.Run.Folders {
		taken = append(taken, folder)
	}
	for _, text := range own {
		taken = append(taken, strings.Split(text, ":")[1])
	}
	list := own
	for _, text := range s.wanted.Moved.Shares {
		at := strings.Split(text, ":")[1]
		if !slices.ContainsFunc(taken, func(other string) bool { return inFolder(at, other) || inFolder(other, at) }) {
			list = append(list, text)
		}
	}
	return list
}

func inFolder(p, folder string) bool { return p == folder || strings.HasPrefix(p, folder+"/") }

// From makes the stack that apps from another container move to.
func From(m engine.Moving, folder, timezone string, known []pack.Pack) (Stack, error) {
	moved := &Moved{From: m.Container.Name}
	w := Wanted{Folder: folder, User: fmt.Sprintf("%d:%d", m.UID, m.GID), Timezone: timezone, Open: &[]string{}, Moved: moved}
	outside := map[string]int{}
	for _, a := range m.Apps {
		name := a.Pack.ID + "/" + a.Pack.API.Port
		w.Apps, moved.Apps = append(w.Apps, a.Pack.ID), append(moved.Apps, a.Pack.ID)
		if a.Port.Inside != a.Pack.Run.Ports[a.Pack.API.Port] {
			if moved.Ports == nil {
				moved.Ports = map[string]int{}
			}
			moved.Ports[name] = a.Port.Inside
		}
		if a.Port.Outside != 0 {
			outside[name] = a.Port.Outside
			if a.Port.IP == "" {
				*w.Open = append(*w.Open, a.Pack.ID)
			}
		}
	}
	for _, m := range m.Shares {
		moved.Shares = append(moved.Shares, shareOf(m))
	}
	s, err := New(w, known)
	s.outside = outside
	return s, err
}

// shareOf writes a share the way Compose wants it.
func shareOf(m docker.Mount) string {
	text := m.Source + ":" + m.Destination
	var options []string
	if !m.RW {
		options = append(options, "ro")
	}
	if m.Propagation != "" && !strings.Contains(m.Propagation, "private") {
		options = append(options, "rslave") // A mount can come back while the app runs. None goes the other way.
	}
	if len(options) > 0 {
		text += ":" + strings.Join(options, ",")
	}
	return text
}

// The lines that a person reads for a move.
const (
	partDownload = "Download the apps"
	partStop     = "Stop the old one"
	partConnect  = "Start the apps and connect them again"
)

// Move plans how the apps get from the old container to s. It also names the
// line that a person reads for each step.
//
// Nothing that the person uses changes before the old container stops. From
// there on, every way back ends with starting it again.
func (s Stack) Move(m engine.Moving, now Now) (w Work, parts []string, err error) {
	s.busy = now.Ports
	if s.runs(now) {
		return Work{}, nil, errors.New("croft built a stack here already, so the apps have nowhere to go")
	}
	file, err := s.Compose()
	if err != nil {
		return Work{}, nil, err
	}
	w = Work{
		Title: "Move to separate apps.", Say: "The old one stays complete until you delete it.", Ports: s.Ports(),
		Done:   "You've moved. The old one is stopped and still complete.",
		Undo:   "To go back, choose Go back on the page. Croft then starts the old one again. What the new apps did since then isn't in it.",
		Undone: "The old one runs again.",
		Costs:  "What the new apps did since the move isn't in the old one.",
	}
	do := func(part string, step engine.Step) int {
		w.Steps, parts = append(w.Steps, step), append(parts, part)
		return len(w.Steps)
	}
	partCopy := fmt.Sprintf("Copy the settings of %d apps", len(m.Apps))
	if len(m.Apps) == 1 {
		partCopy = "Copy the settings of 1 app"
	}
	for _, p := range s.Apps {
		step, needed, err := s.download(p, now)
		if err != nil {
			return Work{}, nil, err
		}
		if needed {
			do(partDownload, step)
		}
	}
	do(partDownload, engine.Step{Do: engine.MakeFolders, Folders: &engine.Folders{In: s.Folder, Paths: s.folders(), Private: []string{s.Folder + settings}, UID: s.UID, GID: s.GID}})
	var copies []engine.Step
	for _, a := range m.Apps {
		to := path.Dir(s.onMachine(a.Pack, a.Pack.Moves.To+"/x"))
		if now.Used(to) {
			return Work{}, nil, fmt.Errorf("there is something in %s already. Croft doesn't write over it", to)
		}
		image := s.image(a.Pack)
		copies = append(copies,
			engine.Step{Do: engine.Copy, Image: image, Container: s.container(a.Pack), From: engine.Folder{Path: a.Folder, Exact: true}, To: engine.Folder{Path: to}},
			engine.Step{Do: engine.GiveOwner, Image: image, Container: s.container(a.Pack), Folders: &engine.Folders{In: to, UID: s.UID, GID: s.GID}})
	}
	measure := engine.Step{Do: engine.Measure, Image: copies[0].Image, From: copies[0].From, To: engine.Folder{Path: s.Folder}}
	for _, a := range m.Apps[1:] {
		measure.Also = append(measure.Also, engine.Folder{Path: a.Folder, Exact: true})
	}
	do(partDownload, measure)

	old := engine.Step{Do: engine.StopOld, Container: m.Container.Name, ID: m.Container.ID}
	stopped := do(partStop, old)
	for _, step := range copies {
		do(partCopy, step)
	}
	if err := s.keepList(now, func(step engine.Step) { do(partConnect, step) }); err != nil {
		return Work{}, nil, err
	}
	text := string(file)
	do(partConnect, engine.Step{Do: engine.WriteFile, File: &engine.File{Path: s.File(), Text: text, UID: s.UID, GID: s.GID}})
	started := do(partConnect, engine.Step{Do: engine.ComposeAll, Compose: s.compose()})
	for _, a := range m.Apps {
		if a.Welcome != nil {
			do(partConnect, engine.Step{Do: engine.Add, Container: s.container(a.Pack), Entry: a.Welcome})
		}
	}
	for _, a := range m.Apps {
		for _, e := range a.Entries {
			do(partConnect, engine.Step{Do: engine.Move, Container: s.container(a.Pack), Entry: &e})
		}
	}
	old.Do = engine.StartOld
	w.Back = []engine.Return{{Step: s.Down(text), From: started}, {Step: old, From: stopped}}
	return w, parts, nil
}

// Down is the step that takes the containers of the stack away. text is what
// its Compose file says now.
func (s Stack) Down(text string) engine.Step {
	return engine.Step{Do: engine.ComposeDown, Compose: s.compose(), File: &engine.File{Path: s.File(), Old: text, Text: text}}
}

// Up is the step that starts everything in the Compose file.
func (s Stack) Up() engine.Step { return engine.Step{Do: engine.ComposeAll, Compose: s.compose()} }

// Text is what the Compose file said when Croft read the stack from it.
func (s Stack) Text() string { return s.text }
