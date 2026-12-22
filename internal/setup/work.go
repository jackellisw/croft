package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// written is what Croft notes in the Compose file, to read the stack back from it.
type written struct {
	Wanted `yaml:",inline"`
	// Ports are the ports on this machine, by app and name.
	Ports map[string]int `yaml:"ports"`
}

// sum starts the last line of the file. It holds a checksum of the rest.
const sum = "# Croft checks with this that it wrote the file: "

func seal(text []byte) []byte {
	hash := sha256.Sum256(text)
	return append(text, sum+hex.EncodeToString(hash[:])+"\n"...)
}

// ErrNotOurs means that Croft can't build on a Compose file.
var ErrNotOurs = errors.New("croft didn't write it, or someone has changed it since")

// Written reads a stack back from the Compose file that Croft wrote for it.
func Written(file []byte, packs []pack.Pack) (Stack, error) {
	at := strings.LastIndex(string(file), sum)
	if at < 0 || string(seal(slices.Clone(file[:at]))) != string(file) {
		return Stack{}, ErrNotOurs
	}
	var all struct {
		Croft    written `yaml:"x-croft"`
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Load(file, &all); err != nil {
		return Stack{}, err
	}
	s, err := check(all.Croft.Wanted, packs)
	if err != nil {
		return Stack{}, err
	}
	s.text, s.outside, s.images = string(file), all.Croft.Ports, map[string]string{}
	for id, service := range all.Services {
		s.images[id] = service.Image
	}
	return s, nil
}

// Work is everything it takes to get from one stack to another, and back.
type Work struct {
	// Title says what it is for, and Say what the user should know about it.
	Title, Say string
	Steps      []engine.Step
	Back       []engine.Return
	// Undo says what going back does. Done and Undone are true after each.
	Undo, Done, Undone string
	// Finish lists what is left for the user to do.
	Finish []string
}

// Work plans the way to s. old is the stack that is there now, if Croft built one.
func (s Stack) Work(old *Stack) (Work, error) {
	if old != nil {
		if old.UID != s.UID || old.GID != s.GID {
			return Work{}, fmt.Errorf("the files in %s belong to user %d:%d. Croft can't give them to another one", s.Folder, old.UID, old.GID)
		}
		// An app that is there keeps its version and its ports. Another version
		// needs a copy of its settings first, and that is what an update does.
		s.images, s.outside = old.images, old.outside
	}
	file, err := s.Compose()
	if err != nil {
		return Work{}, err
	}
	text := string(file)
	links, err := s.entries()
	if err != nil {
		return Work{}, err
	}
	w := Work{Title: "Build a new stack in " + s.Folder + ".", Done: "Your apps are running."}
	var before []engine.Step
	if old != nil {
		if before, err = old.entries(); err != nil {
			return Work{}, err
		}
		w.Title, w.Say = s.differs(*old, text)
	}
	do := func(step engine.Step) { w.Steps = append(w.Steps, step) }

	do(engine.Step{Do: engine.MakeFolders, Folders: &engine.Folders{In: s.Folder, Paths: s.folders(), UID: s.UID, GID: s.GID}})
	added := without(s.Apps, old)
	if old != nil && old.text == text {
		added = s.Apps // The last try may have stopped halfway.
	}
	if w.Finish, err = s.finish(added); err != nil {
		return Work{}, err
	}
	for _, p := range added {
		do(engine.Step{Do: engine.Pull, Image: s.image(p)})
	}
	for _, p := range s.Apps {
		if err := s.firstFiles(p, do); err != nil {
			return Work{}, err
		}
	}
	// An app that goes away leaves the others first, while they still answer.
	var restore []engine.Return
	for _, step := range gone(before, links, s) {
		remove := step
		remove.Do = engine.Remove
		do(remove)
		restore = append(restore, engine.Return{Step: step, From: len(w.Steps)})
	}
	write := func(old, text string) engine.Step {
		return engine.Step{Do: engine.WriteFile, File: &engine.File{Path: s.File(), Old: old, Text: text, UID: s.UID, GID: s.GID}}
	}
	was := ""
	if old != nil {
		was = old.text
	}
	do(write(was, text))
	replaced := len(w.Steps)
	up := engine.Step{Do: engine.ComposeAll, Compose: s.compose()}
	do(up)
	running := len(w.Steps)
	for _, step := range links {
		if same(before, step) {
			step.Entry.Again = true
		}
		do(step)
	}

	switch {
	case old == nil:
		w.Back = []engine.Return{{Step: engine.Step{Do: engine.ComposeDown, Compose: s.compose()}, From: running}}
		w.Undo = "To take the stack away again, run: croft undo. Everything in " + s.Folder + " stays, with the settings and films in it."
		w.Undone = "The apps are gone. Everything in " + s.Folder + " is still there."
	case was == text:
		w.Undo = "There is nothing to undo. This only makes sure that everything is as croft.yaml says."
	default:
		for i, step := range w.Steps {
			if step.Do == engine.Add && !step.Entry.Again && !leaves(step.Container, s, *old) && step.Entry.Delete != "" {
				step.Do = engine.Remove
				w.Back = append(w.Back, engine.Return{Step: step, From: i + 1})
			}
		}
		w.Back = append(w.Back, engine.Return{Step: write(text, was), From: replaced}, engine.Return{Step: up, From: replaced})
		w.Back = append(w.Back, restore...)
		w.Undo = "To go back, run: croft undo. No settings or films are deleted, not even those of an app that goes away."
		w.Undone = "The stack is as it was. Your croft.yaml still asks for the change, so take it out there too."
	}
	return w, nil
}

func (s Stack) compose() *docker.Compose {
	return &docker.Compose{Project: Project, Dir: s.Folder, Files: []string{s.File()}}
}

// firstFiles writes the settings that an app needs before its first start.
func (s Stack) firstFiles(p pack.Pack, do func(engine.Step)) error {
	for _, f := range p.Run.Files {
		filled, err := engine.Fill(f.Text, s.values(p, nil))
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		do(engine.Step{Do: engine.WriteFile, Container: p.ID, File: &engine.File{
			Path: s.onMachine(p, f.Path), Text: fmt.Sprint(filled), UID: s.UID, GID: s.GID, Settings: true,
		}})
	}
	return nil
}

// differs says what changes between the old stack and s.
func (s Stack) differs(old Stack, text string) (title, say string) {
	if old.text == text {
		return "Make sure that the stack in " + s.Folder + " is as croft.yaml says.", ""
	}
	var parts, notes []string
	if added := without(s.Apps, &old); len(added) > 0 {
		parts = append(parts, "add "+names(added))
	}
	if removed := without(old.Apps, &s); len(removed) > 0 {
		parts = append(parts, "remove "+names(removed))
		notes = append(notes, "The settings of "+names(removed)+" stay in "+s.Folder+"/settings.")
	}
	stopped := slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool {
		return !slices.Contains(s.paused, p.ID) || slices.Contains(old.paused, p.ID)
	})
	if len(stopped) > 0 {
		parts = append(parts, "send no new downloads to "+names(stopped))
		notes = append(notes, "What "+names(stopped)+" already has stays there. Croft doesn't delete anything from your library.")
	}
	if len(parts) == 0 {
		return "Change the stack in " + s.Folder + ".", ""
	}
	return "Change the stack in " + s.Folder + ": " + strings.Join(parts, ", ") + ".", strings.Join(notes, " ")
}

func names(apps []pack.Pack) string {
	var list []string
	for _, p := range apps {
		list = append(list, p.Name)
	}
	return strings.Join(list, " and ")
}

// without returns the apps that aren't in other.
func without(apps []pack.Pack, other *Stack) []pack.Pack {
	if other == nil {
		return apps
	}
	return slices.DeleteFunc(slices.Clone(apps), func(p pack.Pack) bool { return other.has(p.ID) })
}

func (s Stack) has(id string) bool {
	return slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return p.ID == id })
}

// leaves reports whether a container is only in one of the two stacks. What it
// has in it comes and goes with it.
func leaves(container string, a, b Stack) bool { return !a.has(container) || !b.has(container) }

// gone returns the entries that are in before and not in after, from apps that stay.
func gone(before, after []engine.Step, s Stack) []engine.Step {
	return slices.DeleteFunc(slices.Clone(before), func(step engine.Step) bool {
		return !s.has(step.Container) || step.Entry.Delete == "" || same(after, step)
	})
}

// same reports whether the list has the entry too.
func same(list []engine.Step, step engine.Step) bool {
	return slices.ContainsFunc(list, func(other engine.Step) bool {
		return other.Container == step.Container && other.Entry.List == step.Entry.List && reflect.DeepEqual(other.Entry.Same, step.Entry.Same)
	})
}
