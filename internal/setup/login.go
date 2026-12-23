package setup

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// offering returns the app in the stack that offers an API to p.
func (s Stack) offering(p pack.Pack, api string) *pack.Pack {
	i := slices.IndexFunc(s.Apps, func(peer pack.Pack) bool {
		return slices.Contains(peer.Offers, api) && s.uses(p, peer) && s.takesFrom(p, peer)
	})
	if i < 0 {
		return nil
	}
	return &s.Apps[i]
}

// accountsOf lists the accounts that p can take in this stack. A login that goes
// through another app needs that one, with a first login that Croft can make.
func (s Stack) accountsOf(p pack.Pack) []pack.Account {
	return slices.DeleteFunc(slices.Clone(p.Run.Accounts), func(a pack.Account) bool {
		if a.Through == "" {
			return false
		}
		peer := s.offering(p, a.Through)
		if a.Session == nil { // p only needs to know the login that the other one gets.
			return peer == nil || slices.Contains(s.paused, peer.ID) || !s.takesAccount(*peer, a.Ask)
		}
		return peer == nil || !peer.Claims() && !s.hasOwner(*peer)
	})
}

// claims reports whether Croft can make p's first login in this stack.
func (s Stack) claims(p pack.Pack) bool {
	return slices.ContainsFunc(s.accountsOf(p), func(a pack.Account) bool { return a.Session != nil || a.Opens })
}

// openTo reports whether Croft can get into p. It can't get into an app whose first
// login the person makes. The Compose file remembers which ones Croft makes, or
// an app would lose what depends on it in the next plan.
func (s Stack) openTo(p pack.Pack) bool {
	return !p.LoginFirst() && !p.TakesCode() || slices.Contains(s.logins, p.ID) || s.hasOwner(p)
}

// givesKey reports whether other apps can have p's key. One that makes itself a
// new key with its login needs that login first. Croft can't see in a plan whether
// an app from before has one, and then the checks tell if its key changes later.
func (s Stack) givesKey(p pack.Pack) bool {
	return !newKey(p) || s.images[p.ID] != "" || s.answered(pack.Login) && s.takesAccount(p, pack.Login)
}

func newKey(p pack.Pack) bool {
	return slices.ContainsFunc(p.Run.Accounts, func(a pack.Account) bool { return a.NewKey })
}

// addLogins notes the apps that get their first login from what the person typed.
func (s *Stack) addLogins(old *Stack) {
	s.logins = nil
	for _, p := range s.Apps {
		had := old != nil && slices.Contains(old.logins, p.ID)
		if had || s.byOwner(p) || s.answered(pack.Login) && s.claims(p) && s.takesAccount(p, pack.Login) || p.TakesCode() && s.takes(p) {
			s.logins = append(s.logins, p.ID)
		}
	}
}

// needs names the containers in which Croft has to make a login before p gets
// something. peer is the other app that it is about, if there is one.
func (s Stack) needs(p pack.Pack, peer *pack.Pack) []string {
	var list []string
	if p.LoginFirst() {
		list = append(list, s.container(p))
	}
	if s.hasOwner(p) {
		list = append(list, s.container(p))
	}
	if peer != nil && (peer.MakesKey() || newKey(*peer) || s.hasOwner(*peer)) {
		list = append(list, s.container(*peer))
	}
	return list
}

// firstLogins lists the steps that make the first login of each new app. They
// come right after the apps start, because anyone who can open such an app can
// make that login. One that goes through another app comes after that one, and
// the logins that only close an app to strangers come last.
func (s Stack) firstLogins() ([]engine.Step, error) {
	var steps, through, rest []engine.Step
	for _, a := range s.typedIn {
		one := s.filling(a.ask, a.values)
		for _, p := range s.takers(a.ask) {
			for _, how := range s.accountsOf(p) {
				if how.Ask != a.ask || how.Session == nil && how.Refuses == nil || s.ownerFor(p, how) != nil || s.keepsLogin(p, how) {
					continue
				}
				e, err := one.loginEntry(p, how, a.what)
				if err != nil {
					return nil, err
				}
				step := engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e}
				switch {
				case how.Through != "":
					through = append(through, step)
				case how.Session != nil:
					steps = append(steps, step)
				default:
					rest = append(rest, step)
				}
			}
		}
	}
	for _, p := range s.Apps {
		if p.TakesCode() && s.takes(p) {
			steps = append(steps, engine.Step{Do: engine.Send, Container: s.container(p), Round: &engine.Round{
				App: p.Name, Text: "Check that " + p.Name + " took the code.", Late: p.Run.Takes.Late,
			}})
		}
	}
	for _, p := range s.Apps {
		for _, how := range s.accountsOf(p) {
			owner := s.ownerFor(p, how)
			if owner == nil || !slices.Contains(s.joins, p.ID) {
				continue
			}
			e, err := s.loginEntry(p, how, owner.Name)
			if err != nil {
				return nil, err
			}
			through = append(through, engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e})
		}
	}
	return slices.Concat(steps, through, rest), nil
}

// keepsLogin reports whether p stays as it is about its login. An app that is open
// has one, or its owner wants none.
func (s Stack) keepsLogin(p pack.Pack, how pack.Account) bool {
	return s.opened[p.ID] && (how.Session == nil || s.opens) || s.opens && slices.Contains(s.made, p.ID)
}

func (s Stack) loginEntry(p pack.Pack, how pack.Account, what string) (engine.Entry, error) {
	var peer *pack.Pack
	if how.Through != "" {
		peer = s.offering(p, how.Through)
	}
	e, err := s.entry(p, how.Call, "", what, how.List, how.Each, how.Same, peer)
	if err != nil {
		return e, err
	}
	call := p.Calls[how.Call]
	e.Page, e.Patch = call.Page, call.Patch
	if s.ownerFor(p, how) == nil {
		e.KeyOf, e.Asked = "", true
	}
	if peer != nil {
		e.Needs = []string{s.container(*peer)}
	}
	e.Sheet = call.Sheet
	l := engine.Login{Through: how.Through != "", Header: p.API.Header, Value: p.API.Value, Taken: how.Taken}
	if l.Now, err = s.tests(p, how.Now, peer); err != nil {
		return e, err
	}
	if in := how.Session; in != nil {
		l.As, l.AsHeader, l.Closed, l.FirstPage, l.Taken, l.Token, l.Cookie = in.Value, in.Header, in.Closed, in.FirstPage, in.Taken, in.Token, in.Cookie
		l.Known = in.Known
	}
	if l.Cookie != "" {
		l.Header, l.Value = "Cookie", l.Cookie+"={key}"
	}
	if e.Headers, e.Basic, err = s.extras(p, call, peer); err != nil {
		return e, err
	}
	request := func(call string) engine.Request {
		var r engine.Request
		if err == nil {
			r, err = s.request(p, call, peer)
		}
		return r
	}
	for _, call := range how.Before {
		l.Before = append(l.Before, request(call))
	}
	for _, call := range how.Then {
		l.Then = append(l.Then, request(call))
	}
	if in := how.Session; in != nil {
		l.Enter = request(in.Call)
		if in.End != "" {
			l.Leave = new(request(in.End))
		}
	}
	if k := how.Key; k != nil {
		l.Key = &engine.NewKey{Make: request(k.Call), Each: k.Each, Same: k.Same, At: k.At}
		if k.List != "" {
			l.Key.List = p.Calls[k.List].Address()
		}
	}
	if err != nil {
		return e, err
	}
	l.Else, err = s.finishOf(p, cmp.Or(how.Finish, p.Run.Finish))
	e.Login = &l
	return e, err
}

// request fills in one of p's calls.
func (s Stack) request(p pack.Pack, name string, peer *pack.Pack) (engine.Request, error) {
	call := p.Calls[name]
	r := engine.Request{Method: http.MethodPost, Path: call.Address(), Form: call.Form, Page: call.Page, Sheet: call.Sheet}
	switch {
	case call.Get != "" && call.Page:
		r.Method, r.Path = http.MethodGet, engine.PagePath(call.Get)
	case call.Get != "":
		r.Method = http.MethodGet
	case call.Patch != "":
		r.Method = http.MethodPatch
	case call.Delete != "":
		r.Method = http.MethodDelete
	}
	var err error
	if r.Headers, r.Basic, err = s.extras(p, call, peer); err != nil {
		return r, err
	}
	if call.Items != nil {
		var items any
		if items, err = engine.Fill(call.Items, s.values(p, peer)); err != nil {
			return r, fmt.Errorf("%s, %s: %w", p.Name, name, err)
		}
		r.Body, err = json.Marshal(items)
		return r, err
	}
	if call.Body == nil {
		return r, nil
	}
	r.Body, err = s.body(p, name, peer)
	return r, err
}

// extras fills in the headers of a call and who signs in for it.
func (s Stack) extras(p pack.Pack, call pack.Call, peer *pack.Pack) (map[string]string, *pack.Basic, error) {
	fill := func(text string) (string, error) {
		value, err := engine.Fill(text, s.values(p, peer))
		if err != nil {
			return "", fmt.Errorf("%s: %w", p.Name, err)
		}
		return fmt.Sprint(value), nil
	}
	headers := maps.Clone(call.Headers)
	for name, text := range headers {
		var err error
		if headers[name], err = fill(text); err != nil {
			return nil, nil, err
		}
	}
	if call.Basic == nil {
		return headers, nil, nil
	}
	name, err := fill(call.Basic.Name)
	if err != nil {
		return nil, nil, err
	}
	password, err := fill(call.Basic.Password)
	return headers, &pack.Basic{Name: name, Password: password}, err
}

// finishOf fills in what is left to do in an app.
func (s Stack) finishOf(p pack.Pack, say string) (string, error) {
	if say == "" {
		return "", nil
	}
	values := s.values(p, nil)
	values["page"] = fmt.Sprintf("http://localhost:%d", s.ports()[p.ID+"/"+p.API.Port].outside)
	text, err := engine.Fill(say, values)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p.Name, err)
	}
	return fmt.Sprint(text), nil
}

// firstsOf lists what p needs once it runs. with is true for what comes after
// another app, and false for the rest.
func (s Stack) firstsOf(p pack.Pack, with bool) ([]engine.Step, error) {
	var steps []engine.Step
	for _, f := range p.First {
		if (f.With != "") != with || !s.openTo(p) || !s.takesSetting(p, f) {
			continue
		}
		if f.Folder != "" && !s.needsFolder(p, f.Folder) || !with && f.Folder == "" && s.cameOver(p) {
			continue // An app that came over has the rest from before.
		}
		var peer *pack.Pack
		if with {
			if peer = s.offering(p, f.With); peer == nil || !s.openTo(*peer) || s.cameOver(p) && s.cameOver(*peer) {
				continue
			}
		}
		if f.InMount && s.ownLibrary() == nil && (peer == nil || !s.tries(*peer)) {
			continue
		}
		what, err := engine.Fill(f.What, s.values(p, peer))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p.Name, err)
		}
		e, err := s.entry(p, f.Call, f.Undo, fmt.Sprint(what), f.List, f.Each, f.Same, peer)
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(e.Body, []byte("{peer.key}")) && !e.KnowsKey() {
			e.KeyOf = "" // It is about p alone.
		}
		if f.Then != "" {
			e.Then = p.Calls[f.Then].Post
		}
		e.Patch, e.Text, e.Says = p.Calls[f.Call].Patch, p.Calls[f.List].Text, f.Says
		if e.Of, err = s.tests(p, f.Of, peer); err != nil {
			return nil, err
		}
		if e.Drop, err = s.drop(p, f.Undo, peer); err != nil {
			return nil, err
		}
		e.Anew = f.When == pack.Last && s.typedInto(*peer)
		if e.Note = f.Note; f.Chosen != nil {
			e.One, e.Named = true, f.Chosen
		}
		if f.On != nil {
			call := p.Calls[f.On.Call]
			e.Put, e.PutQuery, e.On = call.Put, call.Query, f.On.At
		}
		steps = append(steps, engine.Step{Do: engine.Add, Container: s.container(p), Entry: &e})
	}
	return steps, nil
}

// needsFolder reports whether an app in the stack makes a folder that p doesn't
// have from before.
func (s Stack) needsFolder(p pack.Pack, folder string) bool {
	return slices.ContainsFunc(s.Apps, func(other pack.Pack) bool {
		return slices.Contains(other.Run.Makes, folder) && (!s.cameOver(p) || !s.cameOver(other))
	})
}

// waits reports whether something that p needs has to wait for a mount.
func (s Stack) waits(p pack.Pack) (bool, error) {
	steps, err := s.firstsOf(p, false)
	return slices.ContainsFunc(steps, func(step engine.Step) bool { return s.later(*step.Entry) != "" }), err
}

// typedInto reports whether p gets an account that a person typed now, other than
// its own login.
func (s Stack) typedInto(p pack.Pack) bool {
	return slices.ContainsFunc(s.typedIn, func(a account) bool { return a.ask != pack.Login && s.takesAccount(p, a.ask) })
}

// withs lists what comes after another app: what has to wait because that app
// waits, or those of the rest that have their place at when.
func (s Stack) withs(late bool, when pack.When) ([]engine.Step, error) {
	var list []engine.Step
	for _, p := range s.Apps {
		for _, f := range p.First {
			peer := s.offering(p, f.With)
			if f.With == "" || peer == nil || !late && f.When != when {
				continue
			}
			waits, err := s.waits(*peer)
			if err != nil {
				return nil, err
			}
			if waits != late {
				continue
			}
			one := p
			one.First = []pack.First{f}
			steps, err := s.firstsOf(one, true)
			if err != nil {
				return nil, err
			}
			list = append(list, steps...)
		}
	}
	return list, nil
}
