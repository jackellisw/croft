package setup

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Project is the name of the stack in Docker Compose.
const Project = "croft"

// prefix starts the name of each container. The usual names are often taken, by
// a stack that somebody made by hand. The apps still find each other by their
// short names, because those count only inside the stack's own network.
const prefix = Project + "-"

// File is where the Compose file goes.
func (s Stack) File() string { return s.Folder + "/compose.yaml" }

// Containers names the containers of the new stack.
func (s Stack) Containers() []string {
	var names []string
	for _, p := range s.Apps {
		names = append(names, s.container(p))
	}
	return names
}

// container names the container of an app. A stack from before the names had a
// prefix keeps the ones that it has.
func (s Stack) container(p pack.Pack) string {
	if has := s.names[p.ID]; has != "" {
		return has
	}
	return prefix + p.ID
}

// A Detail is a file that the user has to write before the apps can start.
type Detail struct{ File, Say string }

// Details lists what only the user knows.
func (s Stack) Details() []Detail {
	var list []Detail
	for _, p := range s.Apps {
		if p.Run.Details != "" && !s.takes(p) {
			file := s.detailsFile(p)
			list = append(list, Detail{file, fmt.Sprintf("%s Put them in %s, one NAME=value on each line. Put a value that has a $ or # in it in single quotes.", p.Run.Details, file)})
		}
	}
	return list
}

// finish says what the user still has to do in each of the apps.
func (s Stack) finish(apps []pack.Pack) ([]string, error) {
	var list []string
	for _, p := range apps {
		say := p.Run.Finish
		// A scraper is one more place to search, so without one nothing is left to do.
		if len(p.Run.Accounts) > 0 && !slices.ContainsFunc(p.Run.Accounts, func(a pack.Account) bool { return a.Ask != pack.ScraperSite && !s.answered(a.Ask) }) {
			say = p.Run.Left
		}
		if say == "" {
			continue
		}
		values := s.values(p, nil)
		values["page"] = fmt.Sprintf("http://localhost:%d", s.ports()[p.ID+"/"+p.API.Port].outside)
		text, err := engine.Fill(say, values)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		list = append(list, fmt.Sprint(text))
	}
	left, err := s.left(apps)
	return slices.Concat(list, s.cantStream(apps), left), err
}

// cantStream says which download client an app needs that can't open films from
// a mount. The person connects such an app, and could pick the wrong one.
func (s Stack) cantStream(apps []pack.Pack) []string {
	clients := s.doing(pack.DownloadClient)
	streams := streaming(clients)
	saves := slices.DeleteFunc(clients, func(c pack.Pack) bool { return len(streaming([]pack.Pack{c})) > 0 })
	var list []string
	for _, p := range apps {
		loads := slices.ContainsFunc(p.Needs, func(n pack.Need) bool { return n.Job == pack.DownloadClient })
		opens := slices.ContainsFunc(p.Needs, func(n pack.Need) bool { return n.Folder == pack.Streams })
		switch {
		case !loads || opens || len(streams) == 0:
		case len(saves) == 0:
			list = append(list, fmt.Sprintf("%s can't open what %s streams. It gets nothing new before you add an app that saves.", p.Name, names(streams)))
		default:
			list = append(list, fmt.Sprintf("In %s, add only %s as a download client. It can't open what %s streams.", p.Name, names(saves), names(streams)))
		}
	}
	return list
}

// ownLibrary returns the app that keeps the library in its mount, if there is one.
func (s Stack) ownLibrary() *pack.Pack {
	for i, p := range s.Apps {
		if p.Run != nil && p.Run.Library != nil {
			return &s.Apps[i]
		}
	}
	return nil
}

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

// left says what a person does in the apps once the mount has the library.
func (s Stack) left(apps []pack.Pack) ([]string, error) {
	var list []string
	for _, p := range apps {
		for _, f := range p.First {
			e, err := s.entry(p, f.Call, "", f.What, f.List, f.Each, f.Same, nil)
			if err != nil {
				return nil, err
			}
			if folder := s.later(e); folder != "" {
				list = append(list, fmt.Sprintf("Wait until croft check says that %s has loaded its library. Then make this folder on this machine: %s%s. In %s, add %s as %s.", s.ownLibrary().Name, s.Folder, folder, p.Name, folder, f.What))
			}
		}
	}
	return list, nil
}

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
				if n.Part != "" {
					add(s.Folder + shared + "/" + n.Folder + "/" + n.Part)
				}
			}
		}
		for _, folder := range slices.Concat(p.Run.Makes, p.Provides) {
			add(s.Folder + shared + "/" + folder)
		}
		for _, name := range slices.Sorted(maps.Keys(p.Run.Folders)) {
			add(s.settings(p, name))
		}
		for _, folder := range s.typedFolder(p) {
			add(folder)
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
	maps.Copy(values, s.own)
	maps.Copy(values, s.answers)
	for _, folder := range []string{pack.Library, pack.Downloads, pack.Streams} {
		values[folder] = shared + "/" + folder
	}
	values["films"], values["tv"] = shared+"/"+pack.Library+"/films", shared+"/"+pack.Library+"/tv"
	if own := s.ownLibrary(); own != nil {
		in := func(folder string) string {
			return strings.Replace(folder, "{"+pack.Streams+"}", shared+"/"+pack.Streams, 1)
		}
		values["films"], values["tv"] = in(own.Run.Library.Films), in(own.Run.Library.TV)
	}
	for _, setting := range p.Speed {
		values["speed."+setting.ID] = setting.Values[s.wanted.pace()]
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
// needs itself, then the apps that it uses. An app that gets no new downloads
// has the step Hold, and not Add.
func (s Stack) entries() ([]engine.Step, error) {
	var steps []engine.Step
	for _, p := range s.Apps {
		for _, f := range p.First {
			e, err := s.entry(p, f.Call, "", f.What, f.List, f.Each, f.Same, nil)
			if err != nil {
				return nil, err
			}
			if s.later(e) != "" {
				continue // finish tells the person about it.
			}
			steps = append(steps, engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e})
		}
	}
	for _, p := range s.Apps {
		for _, peer := range s.peers(p) {
			i := slices.IndexFunc(p.Links, func(l pack.Link) bool { return l.Job == peer.Job })
			offer := slices.IndexFunc(peer.Offers, func(api string) bool { return p.Connect[api].Call != "" })
			if i < 0 || offer < 0 {
				continue
			}
			connect := p.Connect[peer.Offers[offer]]
			l, host, port := p.Links[i], "", 0
			host, port = s.address(peer)
			same := []pack.Test{{At: l.Host, Is: host}, {At: l.Port, Is: port}}
			if l.URL != "" {
				same = []pack.Test{{At: l.URL, Is: fmt.Sprintf("http://%s:%d", host, port)}}
			}
			if s.takesUsenetToo(peer) && connect.Kind != nil {
				same = append(same, *connect.Kind) // Both entries have the same address.
			}
			e, err := s.entry(p, connect.Call, connect.Undo, peer.Name, l.Call, l.Each, same, &peer)
			if err != nil {
				return nil, err
			}
			e.Named = &pack.Test{At: l.Name, Is: peer.Name}
			if l.Save != nil {
				save := p.Calls[l.Save.Call]
				e.Put, e.PutQuery, e.Without = save.Put, save.Query, l.Save.Without
			}
			step := engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e}
			if slices.Contains(s.paused, peer.ID) {
				tag, err := s.entry(p, l.Hold.Call, "", l.Hold.What, l.Hold.List, l.Hold.Each, l.Hold.Same, nil)
				if err != nil {
					return nil, err
				}
				step.Do, e.Hold = engine.Hold, &engine.Label{Entry: tag, At: l.Hold.At, ID: l.Hold.ID}
			}
			steps = append(steps, step)
		}
	}
	// The apps are connected by now, so they pass an account on to each other.
	accounts, err := s.typedAccounts()
	return append(steps, accounts...), err
}

// peers lists the apps that p can use, as p sees them.
func (s Stack) peers(p pack.Pack) []pack.Pack {
	var list []pack.Pack
	clients := s.clients(p)
	for _, peer := range s.Apps {
		if peer.Job != pack.DownloadClient || slices.ContainsFunc(clients, func(c pack.Pack) bool { return c.ID == peer.ID }) {
			list = append(list, s.faces(peer)...)
		}
	}
	return list
}

// entry fills in one of p's calls. list, each and same find what it adds.
func (s Stack) entry(p pack.Pack, call, undo, what, list, each string, same []pack.Test, peer *pack.Pack) (engine.Entry, error) {
	body, err := s.body(p, call, peer)
	if err != nil {
		return engine.Entry{}, err
	}
	c := p.Calls[call]
	e := engine.Entry{App: p.Name, What: what, Post: c.Post, Query: c.Query, Body: body, Delete: p.Calls[undo].Delete, List: p.Calls[list].Address(), None: p.Calls[list].None, Each: each}
	if e.Same, err = s.tests(p, same, peer); err != nil {
		return engine.Entry{}, err
	}
	if peer != nil {
		e.KeyOf = s.container(*peer)
	}
	return e, nil
}

// tests fills in what an entry has to pass.
func (s Stack) tests(p pack.Pack, tests []pack.Test, peer *pack.Pack) ([]pack.Test, error) {
	var filled []pack.Test
	for _, t := range tests {
		var err error
		if t.Is, err = engine.Fill(t.Is, s.values(p, peer)); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		filled = append(filled, t)
	}
	return filled, nil
}

func (s Stack) body(p pack.Pack, call string, peer *pack.Pack) (json.RawMessage, error) {
	body, err := engine.Fill(p.Calls[call].Body, s.values(p, peer))
	if err != nil {
		return nil, fmt.Errorf("%s, %s: %w", p.Name, call, err)
	}
	return json.Marshal(body)
}
