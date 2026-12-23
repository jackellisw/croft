package setup

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// later returns the folder that an entry is about, if it is in a mount. It isn't
// there before the app with the mount is ready, and that can take very long.
func (s Stack) later(e engine.Entry) string {
	for _, t := range e.Same {
		if folder, ok := t.Is.(string); ok && strings.HasPrefix(folder, shared+"/"+pack.Streams+"/") {
			return folder
		}
	}
	return ""
}

// late lists what has to wait until a new app is ready, each time after the step
// that waits for it. It leaves out what is in done.
func (s Stack) late(done []engine.Step) ([]engine.Step, error) {
	var folders []engine.Step
	for _, p := range s.Apps {
		first, err := s.firstsOf(p, false)
		if err != nil {
			return nil, err
		}
		for _, add := range first {
			folder := s.later(*add.Entry)
			if folder == "" || same(done, add) {
				continue
			}
			in := shared + "/" + pack.Streams
			path := strings.TrimPrefix(folder, in+"/")
			if !slices.ContainsFunc(folders, func(step engine.Step) bool { return step.InMount != nil && step.InMount.Path == path }) {
				folders = append(folders, engine.Step{Do: engine.MakeInMount, Container: s.container(p), Image: s.image(p), InMount: &engine.MountFolder{
					App: s.ownLibrary().Name, In: s.Folder + in, Path: path, UID: s.UID, GID: s.GID,
				}})
			}
			folders = append(folders, add)
		}
	}
	more, err := s.withs(true, "")
	if err != nil {
		return nil, err
	}
	for _, step := range more {
		if !same(done, step) {
			folders = append(folders, step)
		}
	}
	steps, err := s.after(s.ownLibrary(), "New films can't come in before that.", folders)
	if err != nil {
		return nil, err
	}
	for i, peer := range s.Apps {
		var on []engine.Step
		var others []string
		for _, p := range s.Apps {
			step, err := s.switchOn(p, peer)
			if err != nil {
				return nil, err
			}
			if step != nil && !same(done, *step) {
				on, others = append(on, *step), append(others, p.Name)
			}
		}
		if on, err = s.begun(peer, others, on); err != nil {
			return nil, err
		}
		on, err := s.after(&s.Apps[i], "", on)
		if err != nil {
			return nil, err
		}
		steps = append(steps, on...)
	}
	return steps, nil
}

// after puts the step that waits for p in front of the ones that need it.
func (s Stack) after(p *pack.Pack, holds string, steps []engine.Step) ([]engine.Step, error) {
	if len(steps) == 0 {
		return nil, nil
	}
	call, until := p.Slow()
	if call == "" {
		return nil, fmt.Errorf("croft can't tell when %s is ready for the other apps", p.Name)
	}
	wait := engine.Step{Do: engine.WaitFor, Container: s.container(*p), Wait: &engine.Wait{App: p.Name, Until: until, Holds: holds, Call: p.Calls[call].Address()}}
	return slices.Insert(steps, 0, wait), nil
}

// begun lets p look for something first, if the others refuse it until it has
// found anything.
func (s Stack) begun(p pack.Pack, others []string, steps []engine.Step) ([]engine.Step, error) {
	if len(steps) == 0 || p.Run.Ready == nil || len(p.Run.Ready.Start) == 0 {
		return steps, nil
	}
	send, err := s.requests(p, p.Run.Ready.Start, nil)
	if err != nil {
		return nil, err
	}
	begin := engine.Step{Do: engine.Send, Container: s.container(p), Round: &engine.Round{
		App: p.Name, Text: fmt.Sprintf("Let %s look for something now, because %s takes no app that finds nothing.", p.Name, engine.Names(others)), Send: send,
	}}
	return slices.Insert(steps, 0, begin), nil
}

// switchOn returns the step that switches peer on in p. It is nil if p doesn't
// have it, or has it switched on from the start.
func (s Stack) switchOn(p, peer pack.Pack) (*engine.Step, error) {
	l, offer := link(p, peer)
	if l == nil || p.Connect[offer].On == nil || !slices.ContainsFunc(s.peers(p), func(other pack.Pack) bool { return other.ID == peer.ID }) {
		return nil, nil
	}
	on := p.Connect[offer].On
	if p.Calls[on.Call].Put == "" {
		return nil, errors.New("croft can't switch on " + peer.Name)
	}
	call := p.Calls[on.Call]
	e := engine.Entry{
		App: p.Name, What: peer.Name, Put: call.Put, PutQuery: call.Query, On: on.At,
		List: p.Calls[l.Call].Address(), None: p.Calls[l.Call].None, Each: l.Each, Same: s.findsBy(*l, peer),
	}
	return &engine.Step{Do: engine.SwitchOn, Container: s.container(p), Entry: &e}, nil
}

// link says how p uses peer: the list that it keeps, and which of peer's APIs it
// can talk to. There is no link if it can't use it.
func link(p, peer pack.Pack) (*pack.Link, string) {
	offer := slices.IndexFunc(peer.Offers, func(api string) bool { return p.Connect[api].Call != "" })
	if offer < 0 {
		return nil, ""
	}
	as := p.Connect[peer.Offers[offer]].Link
	i := slices.IndexFunc(p.Links, func(l pack.Link) bool { return l.Job == peer.Job && (as == "" || l.As == as) })
	if i < 0 {
		return nil, ""
	}
	return &p.Links[i], peer.Offers[offer]
}

// findsBy tells the entry for peer from the others in an app's list.
func (s Stack) findsBy(l pack.Link, peer pack.Pack) []pack.Test {
	host, port := s.address(peer)
	if l.URL != "" {
		return []pack.Test{{At: l.URL, Is: fmt.Sprintf("http://%s:%d", host, port)}}
	}
	return []pack.Test{{At: l.Host, Is: host}, {At: l.Port, Is: port}}
}
