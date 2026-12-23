package setup

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// New makes a stack from choices that nobody wrote down yet. Its plan writes
// them to a croft.yaml, so that the person can change the stack later.
func New(w Wanted, packs []pack.Pack) (Stack, error) {
	w.Format = Format
	s, err := check(w, packs)
	if err != nil {
		return Stack{}, err
	}
	s.unlisted = true
	return s, nil
}

// choices is what the user wants, with the accounts that the stack has now.
func (s Stack) choices() Wanted {
	w := s.wanted
	w.Accounts = s.listed
	return w
}

// List is where New keeps the choices.
func (s Stack) List() string { return s.Folder + "/croft.yaml" }

// keepList writes the choices down. It replaces the ones from an earlier try,
// but nothing that somebody has edited.
func (s Stack) keepList(now Now, do func(engine.Step)) error {
	if !s.unlisted {
		return nil
	}
	text, err := yaml.Dump(s.choices())
	if err != nil {
		return err
	}
	list := string(engine.Seal(append([]byte("# What Croft built this stack from. To change the stack, edit this file and run\n# croft setup with it.\n"), text...)))
	there, err := now.Read(s.List())
	if err != nil {
		return err
	}
	if there != nil && !engine.Sealed(there) {
		return fmt.Errorf("there is a file at %s already, and Croft didn't write it. Use it with croft setup, or move it away", s.List())
	}
	do(engine.Step{Do: engine.WriteFile, File: &engine.File{Path: s.List(), Old: string(there), Text: list, UID: s.UID, GID: s.GID}})
	return nil
}

// A Summary says in short what a new stack is made of.
type Summary struct {
	Apps    []string
	Folders []Place
	// Links are the pairs of apps that Croft connects, in words.
	Links []string
	// Accounts says which app gets which account.
	Accounts []string
	// Access says which apps get more than an ordinary container, and why.
	Access []string
	// Open names the apps that other devices at home can reach, and Shut those
	// that stay on this machine because Croft can't give them a login.
	Open, Shut []string
	// Ports says where each app answers on this machine.
	Ports []Port
	// WarmUp means that reading the start of a film makes it start sooner here.
	WarmUp bool
}

// A Port is where an app answers on this machine.
type Port struct {
	App  string
	Port int
}

// Ports lists the port of each app. It is the usual one, unless that is taken.
func (s Stack) Ports() []Port {
	var list []Port
	ports := s.ports()
	for _, p := range s.Apps {
		for _, name := range slices.Sorted(maps.Keys(p.Run.Ports)) {
			list = append(list, Port{p.Name, ports[p.ID+"/"+name].outside})
		}
	}
	return list
}

// A Place is a folder, and what it is for.
type Place struct{ Path, Say string }

// Summary describes the stack for a person who is about to approve it.
func (s Stack) Summary() (Summary, error) {
	sum := Summary{Ports: s.Ports(), WarmUp: s.warmsUp()}
	for _, p := range s.Apps {
		sum.Apps = append(sum.Apps, p.Name)
		if m := p.Run.Permissions; m != nil {
			gets := slices.Concat(m.Capabilities, m.Devices, m.Security)
			sum.Access = append(sum.Access, fmt.Sprintf("%s gets %s. %s", p.Name, strings.Join(gets, ", "), m.Why))
		}
		switch {
		case s.mayOpen(p):
			sum.Open = append(sum.Open, p.Name)
		case s.wanted.OpenWithLogin && p.Run.Ports[pack.Page] != 0:
			sum.Shut = append(sum.Shut, p.Name)
		}
	}
	in := s.Folder + shared + "/"
	sum.Folders = []Place{{in + pack.Library, "for " + s.keeps()}, {in + pack.Downloads, "for downloads"}}
	if s.streams() {
		sum.Folders = append(sum.Folders, Place{in + pack.Streams, "where streamed films appear"})
	}
	sum.Folders = append(sum.Folders, Place{s.Folder + "/settings", "for each app's settings"})
	links, err := s.entries()
	if err != nil {
		return Summary{}, err
	}
	for _, p := range s.Apps {
		for _, a := range s.typedIn {
			if a.ask == pack.UsenetProvider && s.takesUsenetToo(p) {
				sum.Accounts = append(sum.Accounts, p.Name+" gets "+s.called(a))
			}
		}
	}
	logins, err := s.firstLogins()
	if err != nil {
		return Summary{}, err
	}
	for _, step := range append(logins, links...) {
		if step.Entry.KeyOf != "" {
			sum.Links = append(sum.Links, step.Entry.App+" to "+step.Entry.What)
		}
		if step.Entry.Asked {
			sum.Accounts = append(sum.Accounts, step.Entry.App+" gets "+step.Entry.What)
		}
	}
	shares, err := s.sharings(s.Apps)
	if err != nil {
		return Summary{}, err
	}
	for _, step := range shares {
		sum.Links = append(sum.Links, step.Entry.App+" to "+step.Entry.What)
	}
	return sum, nil
}

// warmsUp reports whether Croft can tell what comes next, and an app keeps what
// was read as it comes. A light stack leaves it to the person.
func (s Stack) warmsUp() bool {
	return s.wanted.pace() != pack.Light &&
		slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return p.Next != nil }) &&
		slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return slices.ContainsFunc(p.Keeps, pack.Keep.Usual) })
}

// keeps says what goes in the library.
func (s Stack) keeps() string {
	does := func(jobs ...pack.Job) bool {
		return slices.ContainsFunc(jobs, func(job pack.Job) bool { return len(s.doing(job)) > 0 })
	}
	music, books := does(pack.MusicManager, pack.MusicServer), does(pack.BookManager, pack.BookServer)
	var kinds []string
	if does(pack.MediaServer, pack.FilmManager, pack.SeriesManager) || !music && !books {
		kinds = append(kinds, "films", "TV")
	}
	if music {
		kinds = append(kinds, "music")
	}
	if books {
		kinds = append(kinds, "books")
	}
	last := len(kinds) - 1
	if last == 0 {
		return kinds[0]
	}
	return strings.Join(kinds[:last], ", ") + " and " + kinds[last]
}
