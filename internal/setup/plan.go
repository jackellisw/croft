package setup

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// project is the name of the new stack in Docker.
const project = "croft"

// File is where the Compose file goes.
func (s Stack) File() string { return s.Folder + "/compose.yaml" }

// Compose says how the docker program finds the new stack.
func (s Stack) compose() *docker.Compose {
	return &docker.Compose{Project: project, Dir: s.Folder, Files: []string{s.File()}}
}

// Containers names the containers of the new stack.
func (s Stack) Containers() []string {
	var names []string
	for _, p := range s.Apps {
		names = append(names, p.ID)
	}
	return names
}

// A Detail is a file that the user has to write before the apps can start.
type Detail struct{ File, Say string }

// Details lists what only the user knows.
func (s Stack) Details() []Detail {
	var list []Detail
	for _, p := range s.Apps {
		if p.Run.Details != "" {
			file := s.detailsFile(p)
			list = append(list, Detail{file, fmt.Sprintf("%s Put them in %s, one NAME=value on each line.", p.Run.Details, file)})
		}
	}
	return list
}

// Finish says what the user still has to do in each app once the stack runs.
func (s Stack) Finish() ([]string, error) {
	var list []string
	for _, p := range s.Apps {
		if p.Run.Finish == "" {
			continue
		}
		values := s.values(p, nil)
		values["page"] = fmt.Sprintf("http://localhost:%d", s.ports()[p.ID+"/"+p.API.Port].outside)
		text, err := engine.Fill(p.Run.Finish, values)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		list = append(list, fmt.Sprint(text))
	}
	return list, nil
}

// Steps lists everything it takes to build the stack.
func (s Stack) Steps() ([]engine.Step, error) {
	text, err := s.Compose()
	if err != nil {
		return nil, err
	}
	steps := []engine.Step{{Do: engine.MakeFolders, Folders: &engine.Folders{In: s.Folder, Paths: s.folders(), UID: s.UID, GID: s.GID}}}
	for _, p := range s.Apps {
		steps = append(steps, engine.Step{Do: engine.Pull, Image: image(p)})
	}
	for _, p := range s.Apps {
		for _, f := range p.Run.Files {
			filled, err := engine.Fill(f.Text, s.values(p, nil))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p.Name, err)
			}
			steps = append(steps, engine.Step{Do: engine.WriteFile, Container: p.ID, File: &engine.File{
				Path: s.onMachine(p, f.Path), Text: fmt.Sprint(filled), UID: s.UID, GID: s.GID, Settings: true,
			}})
		}
	}
	steps = append(steps,
		engine.Step{Do: engine.WriteFile, File: &engine.File{Path: s.File(), Text: string(text), UID: s.UID, GID: s.GID}},
		engine.Step{Do: engine.ComposeAll, Compose: s.compose()})
	entries, err := s.entries()
	return append(steps, entries...), err
}

// Back is how to take the stack away again.
func (s Stack) Back() engine.Step { return engine.Step{Do: engine.ComposeDown, Compose: s.compose()} }

// folders lists every folder of the stack. Docker would make the ones that are
// missing itself, but they would belong to root.
func (s Stack) folders() []string {
	var list []string
	add := func(folder string) {
		if !slices.Contains(list, folder) {
			list = append(list, folder)
		}
	}
	for _, p := range s.Apps {
		for _, n := range p.Needs {
			if n.Folder != "" && (n.Folder != pack.Streams || s.streams()) {
				add(s.Folder + shared + "/" + n.Folder)
			}
		}
		for _, folder := range slices.Concat(p.Run.Makes, p.Provides) {
			add(s.Folder + shared + "/" + folder)
		}
		for _, name := range slices.Sorted(maps.Keys(p.Run.Folders)) {
			add(s.settings(p, name))
		}
		for _, f := range p.Run.Files {
			folder := s.onMachine(p, f.Path)
			add(folder[:strings.LastIndex(folder, "/")])
		}
	}
	return list
}

// onMachine finds a file from one of the app's own folders on this machine.
func (s Stack) onMachine(p pack.Pack, inside string) string {
	for name, folder := range p.Run.Folders {
		if rest, ok := strings.CutPrefix(inside, folder+"/"); ok {
			return s.settings(p, name) + "/" + rest
		}
	}
	return "" // The pack loader makes sure that this can't happen.
}

// values are what a pack can fill in about the stack. peer is the other app, if there is one.
func (s Stack) values(p pack.Pack, peer *pack.Pack) map[string]any {
	values := map[string]any{}
	for _, folder := range []string{pack.Library, pack.Downloads, pack.Streams} {
		values[folder] = shared + "/" + folder
	}
	values["self.host"], values["self.port"] = s.address(p)
	if peer != nil {
		values["peer.name"] = peer.Name
		values["peer.host"], values["peer.port"] = s.address(*peer)
	}
	return values
}

// address is where the other apps find p.
func (s Stack) address(p pack.Pack) (host string, port int) {
	host = p.ID
	if vpn := s.vpnFor(p); vpn != nil {
		host = vpn.ID
	}
	if p.API != nil {
		port = s.ports()[p.ID+"/"+p.API.Port].inside
	}
	return host, port
}

// entries lists what to add to the apps once they run: first what each app
// needs itself, then the apps that it uses.
func (s Stack) entries() ([]engine.Step, error) {
	var steps []engine.Step
	add := func(p pack.Pack, call, what, list, each string, same []pack.Test, peer *pack.Pack) error {
		values := s.values(p, peer)
		c := p.Calls[call]
		body, err := engine.Fill(c.Body, values)
		if err != nil {
			return fmt.Errorf("%s, %s: %w", p.Name, call, err)
		}
		text, err := json.Marshal(body)
		if err != nil {
			return err
		}
		e := engine.Entry{App: p.Name, What: what, Post: c.Post, Query: c.Query, Body: text, List: p.Calls[list].Get, Each: each}
		for _, t := range same {
			if t.Is, err = engine.Fill(t.Is, values); err != nil {
				return fmt.Errorf("%s, %s: %w", p.Name, call, err)
			}
			e.Same = append(e.Same, t)
		}
		if peer != nil {
			e.KeyOf = peer.ID
		}
		steps = append(steps, engine.Step{Do: engine.Add, Container: p.ID, Entry: &e})
		return nil
	}
	for _, p := range s.Apps {
		for _, f := range p.First {
			if err := add(p, f.Call, f.What, f.List, f.Each, f.Same, nil); err != nil {
				return nil, err
			}
		}
	}
	for _, p := range s.Apps {
		for _, peer := range s.Apps {
			i := slices.IndexFunc(p.Links, func(l pack.Link) bool { return l.Job == peer.Job })
			offer := slices.IndexFunc(peer.Offers, func(api string) bool { return p.Connect[api].Call != "" })
			if i < 0 || offer < 0 {
				continue
			}
			l, host, port := p.Links[i], "", 0
			host, port = s.address(peer)
			same := []pack.Test{{At: l.Host, Is: host}, {At: l.Port, Is: port}}
			if l.URL != "" {
				same = []pack.Test{{At: l.URL, Is: fmt.Sprintf("http://%s:%d", host, port)}}
			}
			if err := add(p, p.Connect[peer.Offers[offer]].Call, peer.Name, l.Call, l.Each, same, &peer); err != nil {
				return nil, err
			}
		}
	}
	return steps, nil
}
