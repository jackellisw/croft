package setup

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// guard returns how Croft makes sure that p asks for a login. It is nil if Croft
// can't set one there, or can't tell. See docs/decisions/0047-one-login.md.
func (s Stack) guard(p pack.Pack) *pack.Account {
	all := s.accountsOf(p)
	i := slices.IndexFunc(all, func(a pack.Account) bool { return a.Refuses != nil })
	if i < 0 {
		return nil
	}
	return &all[i]
}

// mayOpen reports whether other devices at home should be able to open p.
func (s Stack) mayOpen(p pack.Pack) bool {
	return slices.Contains(s.open, p.ID) || s.wanted.OpenWithLogin && s.guard(p) != nil
}

// isOpen reports whether the Compose file lets them.
func (s Stack) isOpen(p pack.Pack) bool { return s.mayOpen(p) && !s.closed[p.ID] }

// readOpen notes which apps the ports in a Compose file let other devices open.
func (s *Stack) readOpen(published []string) {
	s.closed, s.opened = map[string]bool{}, map[string]bool{}
	for _, p := range s.Apps {
		ports := s.published(p)
		s.opened[p.ID] = len(ports) > 0 && slices.Contains(published, ports[0])
		s.closed[p.ID] = s.mayOpen(p) && !s.opened[p.ID]
	}
}

// published are p's ports as they are in the Compose file once p is open.
func (s Stack) published(p pack.Pack) []string {
	var list []string
	ports := s.ports()
	for _, name := range slices.Sorted(maps.Keys(p.Run.Ports)) {
		at := ports[p.ID+"/"+name]
		list = append(list, fmt.Sprintf("%d:%d", at.outside, at.inside))
	}
	return list
}

// wait notes which apps have to stay on this machine until they have a login. An
// app that is open in a running stack stays open. Everything else that gets a
// login waits for it, and so does an app that is still closed from last time.
func (s *Stack) wait(old *Stack, runs bool) {
	s.closed, s.opened, s.made = map[string]bool{}, map[string]bool{}, nil
	if runs {
		s.opened, s.made = old.opened, old.logins
	}
	for _, p := range s.Apps {
		if !s.mayOpen(p) || s.guard(p) == nil || s.opened[p.ID] {
			continue
		}
		typed := s.answered(pack.Login) && s.takesAccount(p, pack.Login)
		s.closed[p.ID] = s.wanted.OpenWithLogin || typed || s.byOwner(p) || old != nil && old.closed[p.ID]
	}
}

// afterSignIn reports whether p gets its login only once the person has signed in
// at the maker of another app.
func (s Stack) afterSignIn(p pack.Pack) bool {
	return slices.ContainsFunc(s.accountsOf(p), func(a pack.Account) bool {
		owner := s.ownerFor(p, a)
		return owner != nil && slices.Contains(s.unsigned, owner.ID)
	})
}

// opening is what opens the apps that wait. Those that have to wait for a sign-in
// have one of their own, so that they don't keep the others closed. A plan that is
// only about some apps leaves the others as they are.
func (s Stack) opening(afterSignIn bool) (engine.Opening, error) {
	o := engine.Opening{Path: s.File(), UID: s.UID, GID: s.GID}
	if s.stops {
		return o, nil
	}
	for _, p := range s.Apps {
		how := s.guard(p)
		if !s.closed[p.ID] || how == nil || s.afterSignIn(p) != afterSignIn || len(s.only) > 0 && !slices.Contains(s.only, p.ID) {
			continue
		}
		list := p.Calls[how.List]
		has := engine.Entry{App: p.Name, List: list.Address(), Each: how.Each, None: list.None, Blank: list.Blank, Login: &engine.Login{}}
		if in := how.Session; in != nil {
			has.Login.Closed, has.Login.FirstPage = in.Closed, in.FirstPage
		}
		var err error
		if has.Same, err = s.tests(p, how.Same, nil); err != nil {
			return o, err
		}
		o.Gates = append(o.Gates, engine.Gate{
			App: p.Name, Container: s.container(p), Ports: s.published(p), Has: has, Try: p.Calls[how.Refuses.Call].Address(), To: how.Refuses.To,
		})
	}
	return o, nil
}

// aboutOpening says which apps don't take the login that the person types now.
func (s Stack) aboutOpening() []string {
	if !s.opens {
		return nil
	}
	var keep []string
	for _, p := range s.Apps {
		if s.closed[p.ID] && slices.Contains(s.made, p.ID) {
			keep = append(keep, p.Name)
		}
	}
	switch len(keep) {
	case 0:
		return nil
	case 1:
		return []string{keep[0] + " keeps the login that it has."}
	}
	return []string{engine.Names(keep) + " keep the logins that they have."}
}

// opensUp lists the steps that open them.
func (s Stack) opensUp(o engine.Opening) []engine.Step {
	if len(o.Gates) == 0 {
		return nil
	}
	return []engine.Step{{Do: engine.OpenUp, Opening: &o}, {Do: engine.ComposeAll, Compose: s.compose()}}
}

// Opens returns the stack with every app open to the home network that asks for
// a login which Croft can set.
func (s Stack) Opens(packs []pack.Pack) (Stack, error) {
	w := s.wanted
	w.OpenWithLogin = true
	return New(w, packs)
}

// OpenAll plans only that, for a stack that runs.
func (s Stack) OpenAll(packs []pack.Pack) (Stack, error) {
	s.wanted.Accounts = nil // The ones that are there stay.
	next, err := s.Opens(packs)
	if err != nil {
		return Stack{}, err
	}
	next.opens = true
	next.title = "Open your apps on your home network."
	next.done = "Your other devices at home can open these apps now."
	return next, nil
}

// CanOpen says why Croft can't open p to the home network. It is empty if p is
// open, or if Croft can open it with a login.
func (s Stack) CanOpen(p pack.Pack) (why string) {
	if s.isOpen(p) || s.guard(p) != nil {
		return ""
	}
	return "Croft can't set a login in " + p.Name + ", so it stays on the server."
}

// Closed lists the apps that Croft can open to the home network with a login.
func (s Stack) Closed() []pack.Pack {
	return slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool { return s.isOpen(p) || s.guard(p) == nil })
}

// OpenParts names the line that a person reads for each step of OpenAll's plan.
func OpenParts(steps []engine.Step) []string {
	var apps []string
	for _, step := range steps {
		if step.Entry != nil && step.Entry.Login != nil {
			apps = append(apps, step.Entry.App)
		}
	}
	parts := make([]string, len(steps))
	opens := ""
	for i, step := range steps {
		switch {
		case step.Do == engine.WriteFile:
			parts[i] = "Write down that these apps can open"
		case step.Entry != nil && step.Entry.Login != nil:
			parts[i] = "Set your login in " + engine.Names(apps)
		case step.Do == engine.OpenUp:
			opens = strings.TrimSuffix(step.Say(), ".")
			parts[i] = opens
		case step.Do == engine.ComposeAll:
			parts[i] = opens
		}
	}
	return parts
}
