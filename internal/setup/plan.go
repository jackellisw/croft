package setup

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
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

// Container names the container of an app.
func (s Stack) Container(p pack.Pack) string { return s.container(p) }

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
	for _, a := range s.typedIn {
		if a.ask == pack.Login {
			s = s.filling(a.ask, a.values) // An app can have another name for the person.
		}
	}
	apps = slices.DeleteFunc(slices.Clone(apps), s.cameOver) // Their settings are there already.
	for _, p := range apps {
		say := p.Run.Finish
		all := s.accountsOf(p)
		for _, a := range all {
			if a.Finish == "" || s.answered(a.Ask) || s.helps(p) {
				continue
			}
			text, err := s.finishOf(p, a.Finish)
			if err != nil {
				return nil, err
			}
			list = append(list, text)
		}
		all = slices.DeleteFunc(all, func(a pack.Account) bool { return a.Finish != "" })
		// A scraper is one more place to search, so without one nothing is left to do.
		if len(all) > 0 && !slices.ContainsFunc(all, func(a pack.Account) bool {
			return a.Ask != pack.ScraperSite && !s.answered(a.Ask) && (a.Session == nil && !a.Opens || !s.openTo(p))
		}) {
			say = p.Run.Left
		}
		if p.TakesCode() && s.openTo(p) {
			say = p.Run.Left
		}
		if s.hasOwner(p) {
			say = "" // The steps after the sign-in do all of it.
		}
		if s.helps(p) {
			say = "" // Croft did all of it.
		}
		text, err := s.finishOf(p, say)
		if err != nil {
			return nil, err
		}
		if text != "" {
			list = append(list, text)
		}
		if text, err = s.cantConnect(p); err != nil {
			return nil, err
		}
		if text != "" {
			list = append(list, text)
		}
	}
	return append(list, s.cantStream(apps)...), nil
}

// cantConnect says which apps Croft would connect p to, if it could get into them.
// It says nothing while p itself waits for a login, because that sentence has it.
func (s Stack) cantConnect(p pack.Pack) (string, error) {
	mine := slices.ContainsFunc(s.accountsOf(p), func(a pack.Account) bool { return a.Ask == pack.Login && !s.answered(a.Ask) })
	if mine || !s.openTo(p) || s.helps(p) || p.KeepsQuality() || p.API == nil {
		return "", nil
	}
	closed := slices.DeleteFunc(s.peers(p), func(peer pack.Pack) bool {
		l, _ := link(p, peer)
		return l == nil || s.openTo(peer) && s.givesKey(peer)
	})
	if len(closed) == 0 {
		return "", nil
	}
	them := "it"
	if len(closed) > 1 {
		them = "them"
	}
	return s.finishOf(p, fmt.Sprintf("Add %s in %s, at {page}, once you have made your login for %s.", names(closed), p.Name, them))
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
		case !loads || opens || len(streams) == 0 || s.fills(p, saves):
		case len(saves) == 0:
			list = append(list, fmt.Sprintf("%s can't open what %s streams. It gets nothing new before you add an app that saves.", p.Name, names(streams)))
		default:
			list = append(list, fmt.Sprintf("In %s, add only %s as a download client. It can't open what %s streams.", p.Name, names(saves), names(streams)))
		}
	}
	return list
}

// fills reports whether Croft gives p one of these download clients.
func (s Stack) fills(p pack.Pack, clients []pack.Pack) bool {
	return slices.ContainsFunc(clients, func(c pack.Pack) bool {
		l, _ := link(p, c)
		return l != nil || slices.ContainsFunc(p.First, func(f pack.First) bool { return slices.Contains(c.Offers, f.With) })
	})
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
		if s.cameOver(p) { // It has the old shares.
			for _, name := range slices.Sorted(maps.Keys(p.Run.Folders)) {
				add(s.settings(p, name))
			}
			continue
		}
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
	values["quality.profile"] = s.quality().Profile
	values["library.on_disk"] = s.ownLibrary() == nil
	for _, setting := range p.Speed {
		values["speed."+setting.ID] = setting.Values[s.wanted.pace()]
	}
	values["language"], values["language.name"] = s.wanted.language(p)
	values["self.host"], values["self.port"] = s.address(p)
	values["home"], values[engine.OwnerCode] = s.homeOf(p), engine.Typed(engine.OwnerCode)
	if peer != nil {
		values["reads"], values["writes"] = s.copies(peer.ID)
		values["peer.id"], values["peer.name"] = peer.ID, peer.Name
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
		first, err := s.firstsOf(p, false)
		if err != nil {
			return nil, err
		}
		for _, step := range first {
			if s.later(*step.Entry) == "" { // Otherwise late has it.
				steps = append(steps, step)
			}
		}
	}
	early, err := s.withs(false, pack.Early)
	if err != nil {
		return nil, err
	}
	links, err := s.connections()
	if err != nil {
		return nil, err
	}
	more, err := s.withs(false, "")
	if err != nil {
		return nil, err
	}
	// The apps are connected by now, so they pass an account on to each other.
	accounts, err := s.typedAccounts()
	if err != nil {
		return nil, err
	}
	last, err := s.withs(false, pack.Last)
	return slices.Concat(steps, early, links, more, accounts, last), err
}

// connections lists what tells the apps about each other.
func (s Stack) connections() ([]engine.Step, error) {
	var steps []engine.Step
	for _, p := range s.Apps {
		if p.KeepsQuality() {
			continue // sharings has those.
		}
		for _, peer := range s.peers(p) {
			l, offer := link(p, peer)
			if l == nil {
				continue
			}
			if s.helps(p) || !s.openTo(p) || !s.openTo(peer) || !s.givesKey(peer) {
				continue // A trial needs its connections in an order of their own.
			}
			connect, same := p.Connect[offer], s.findsBy(*l, peer)
			if connect.Kind != nil && (s.takesUsenetToo(peer) || l.Each == "") {
				same = append(same, *connect.Kind) // Another entry can have the same address, or the only one can be off.
			}
			step, err := s.connection(p, peer, *l, connect, same)
			if err != nil {
				return nil, err
			}
			if slices.Contains(s.paused, peer.ID) && l.Hold != nil {
				tag, err := s.entry(p, l.Hold.Call, "", l.Hold.What, l.Hold.List, l.Hold.Each, l.Hold.Same, nil)
				if err != nil {
					return nil, err
				}
				step.Do, step.Entry.Hold = engine.Hold, &engine.Label{Entry: tag, At: l.Hold.At, ID: l.Hold.ID}
			}
			steps = append(steps, step)
		}
	}
	return steps, nil
}

// connection adds peer to p.
func (s Stack) connection(p, peer pack.Pack, l pack.Link, connect pack.Connect, same []pack.Test) (engine.Step, error) {
	e, err := s.entry(p, connect.Call, connect.Undo, peer.Name, l.Call, cmp.Or(l.Each, "."), same, &peer)
	if err != nil {
		return engine.Step{}, err
	}
	if look := connect.Look; look != nil {
		body, err := s.body(p, look.Call, &peer)
		if err != nil {
			return engine.Step{}, err
		}
		only, err := s.tests(p, look.Only, &peer)
		if err != nil {
			return engine.Step{}, err
		}
		or, err := s.tests(p, look.Or, &peer)
		if err != nil {
			return engine.Step{}, err
		}
		e.Look = &engine.Look{Post: p.Calls[look.Call].Address(), Body: body, Each: look.Each, Only: only, Or: or, OrFirst: look.OrFirst}
	}
	e.Named = &pack.Test{At: l.Name, Is: peer.Name}
	if l.Each == "" && connect.Kind != nil {
		e.One, e.Named = true, connect.Kind
	}
	if e.Chosen = connect.Chosen; len(e.Chosen) > 0 && l.Each == "" {
		e.One, e.Named = false, nil // These tests say more.
	}
	e.Extra = p.Job == pack.Helper || p.Job == pack.LibraryCleaner
	for _, name := range connect.Before {
		r, err := s.request(p, name, &peer)
		if err != nil {
			return engine.Step{}, err
		}
		e.Before = append(e.Before, r)
	}
	if e.Drop, err = s.drop(p, connect.Undo, &peer); err != nil {
		return engine.Step{}, err
	}
	if l.Save != nil {
		save := p.Calls[l.Save.Call]
		e.Put, e.PutQuery, e.Without = save.Put, save.Query, l.Save.Without
	}
	return engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e}, nil
}

// drop is the call that takes an entry for peer out of p, if that is a post.
func (s Stack) drop(p pack.Pack, undo string, peer *pack.Pack) (*engine.Drop, error) {
	call := p.Calls[undo]
	if call.Post == "" {
		return nil, nil
	}
	body, err := s.body(p, undo, peer)
	return &engine.Drop{Method: http.MethodPost, Path: call.Address(), Body: body, Form: call.Form}, err
}

// unheld reports whether a step is about a download client that gets nothing new,
// in an app that can't keep new downloads away from it. Croft adds none like that,
// and leaves one that is there.
func (s Stack) unheld(step engine.Step) bool {
	return step.Do == engine.Add && step.Entry.KeyOf != "" && slices.ContainsFunc(s.Apps, func(p pack.Pack) bool {
		return slices.Contains(s.paused, p.ID) && s.container(p) == step.Entry.KeyOf
	})
}

// aboutUnheld says which apps go on with a client that gets nothing new.
func (s Stack) aboutUnheld(old *Stack, links []engine.Step) []string {
	var notes []string
	for _, step := range links {
		if old != nil && s.unheld(step) && slices.Contains(old.Containers(), step.Container) && !old.unheld(step) {
			notes = append(notes, fmt.Sprintf("Croft can't stop %[1]s from sending new downloads to %[2]s. Take %[2]s out of %[1]s's settings, once nothing from it is left in the queue there.", step.Entry.App, step.Entry.What))
		}
	}
	return notes
}

// peers lists the apps that p can use, as p sees them.
func (s Stack) peers(p pack.Pack) []pack.Pack {
	var list []pack.Pack
	clients := s.clients(p)
	for _, peer := range s.Apps {
		if !s.uses(p, peer) || !s.takesFrom(p, peer) {
			continue
		}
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
	query, err := s.query(p, c, peer)
	if err != nil {
		return engine.Entry{}, err
	}
	e := engine.Entry{App: p.Name, What: what, Needs: s.needs(p, peer), Post: c.Post + c.Put, Set: c.Put != "", Query: query, Body: body, Form: c.Form, Delete: p.Calls[undo].Delete, List: p.Calls[list].Address(), None: p.Calls[list].None, Blank: p.Calls[list].Blank, Each: each}
	if e.Same, err = s.tests(p, same, peer); err != nil {
		return engine.Entry{}, err
	}
	if peer != nil {
		e.KeyOf = s.container(*peer)
	}
	return e, nil
}

// query fills in the query of a call.
func (s Stack) query(p pack.Pack, c pack.Call, peer *pack.Pack) (map[string]string, error) {
	filled := maps.Clone(c.Query)
	for name, value := range filled {
		text, err := engine.Fill(value, s.values(p, peer))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		filled[name] = fmt.Sprint(text)
	}
	return filled, nil
}

// tests fills in what an entry has to pass.
func (s Stack) tests(p pack.Pack, tests []pack.Test, peer *pack.Pack) ([]pack.Test, error) {
	var filled []pack.Test
	for _, t := range tests {
		var err error
		if t.Is, err = engine.Fill(t.Is, s.values(p, peer)); err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		if t.In != nil {
			several, err := engine.Fill(t.In, s.values(p, peer))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", p.Name, err)
			}
			t.In = several.([]any) // It has the form that it had.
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
