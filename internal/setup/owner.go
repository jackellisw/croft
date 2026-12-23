package setup

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// hasOwner reports whether p belongs to the person's account at its maker, or will
// once they have signed in there. See decision 48.
func (s Stack) hasOwner(p pack.Pack) bool { return slices.Contains(s.owners, p.ID) }

// addOwners notes the apps for which the person signs in, and those for which they
// still have to. An app from before Croft could do this stays as it is, and so does
// one that starts with a code.
func (s *Stack) addOwners(old *Stack, now Now) {
	s.owners, s.unsigned = nil, nil
	for _, p := range s.Apps {
		there := old != nil && old.has(p.ID)
		if !p.HasOwner() || s.takes(p) || there && !old.hasOwner(p) {
			continue
		}
		s.owners = append(s.owners, p.ID)
		if len(s.only) == 0 && (!there || !old.runs(now) || now.Unfinished) {
			s.unsigned = append(s.unsigned, p.ID)
		}
	}
}

// addJoins notes the apps that take the owner of another app as their own, if they
// are new or that owner is.
func (s *Stack) addJoins(old *Stack) {
	s.joins = nil
	for _, p := range s.Apps {
		for _, how := range s.accountsOf(p) {
			owner := s.ownerFor(p, how)
			had := old != nil && slices.Contains(old.logins, p.ID)
			if owner != nil && len(s.only) == 0 && (!had || slices.Contains(s.unsigned, owner.ID)) {
				s.joins = append(s.joins, p.ID)
			}
		}
	}
}

// byOwner reports whether p's first login goes by the owner of another app.
func (s Stack) byOwner(p pack.Pack) bool {
	return slices.ContainsFunc(s.accountsOf(p), func(a pack.Account) bool { return s.ownerFor(p, a) != nil })
}

// ownerFor returns the app whose owner p's login goes by. It is nil for a login that
// the person types.
func (s Stack) ownerFor(p pack.Pack, how pack.Account) *pack.Pack {
	if how.Through == "" {
		return nil
	}
	if peer := s.offering(p, how.Through); peer != nil && s.hasOwner(*peer) {
		return peer
	}
	return nil
}

// At says where other devices at home find this machine.
func (s *Stack) At(home []string) { s.home = home }

// homeOf is where other devices at home find p, such as "http://192.168.1.20:8096".
// It is empty if they can't, or if Croft can't tell.
func (s Stack) homeOf(p pack.Pack) string {
	if !s.mayOpen(p) || p.API == nil {
		return ""
	}
	var list []string
	for _, address := range s.home {
		list = append(list, fmt.Sprintf("http://%s:%d", address, s.ports()[p.ID+"/"+p.API.Port].outside))
	}
	return strings.Join(list, ",")
}

// takesSetting reports whether Croft changes a setting of p that f is about. It does
// that only in an app whose owner signs in, and tells the app only an address that
// it knows.
func (s Stack) takesSetting(p pack.Pack, f pack.First) bool {
	call := p.Calls[f.Call]
	return call.Put == "" || s.hasOwner(p) && (!f.UsesHome(call) || s.homeOf(p) != "")
}

// SignedIn makes Work plan only what waited for the sign-in, and the rest of that setup.
func (s *Stack) SignedIn() { s.signs = true }

// claim is the step that waits for the person to sign in, and gives p its owner.
func (s Stack) claim(p pack.Pack) (engine.Step, error) {
	o := p.Run.Owner
	query, err := s.query(p, p.Calls[o.Call], nil)
	if err != nil {
		return engine.Step{}, err
	}
	c := engine.Claim{App: p.Name, Post: p.Calls[o.Call].Post, Query: query, List: p.Calls[o.List].Address(), Same: o.Same, Mine: p.Calls[o.Mine].Address(), Late: p.Run.Takes.Late}
	for _, m := range []pack.MakerCall{o.Ask, o.Look, o.Trade} {
		c.Asks = append(c.Asks, m.Method()+" "+m.Address())
	}
	return engine.Step{Do: engine.ClaimApp, Container: s.container(p), Claim: &c}, nil
}

// afterOwner puts what needs a sign-in after the step that waits for it, at the end.
// The rest of the setup doesn't wait for that. Once the person has signed in, it
// comes first, because a code from the app's maker is soon too old. opens lets other
// devices open the apps that got their login from it.
func (s Stack) afterOwner(logins, links, late, opens []engine.Step, now Now) (first, then, last []engine.Step, err error) {
	if len(s.unsigned) == 0 {
		return logins, links, late, nil
	}
	var claims []engine.Step
	needs := map[string]bool{}
	for _, p := range s.Apps {
		if slices.Contains(s.unsigned, p.ID) {
			step, err := s.claim(p)
			if err != nil {
				return nil, nil, nil, err
			}
			claims, needs[s.container(p)] = append(claims, step), true
		}
	}
	waits := func(step engine.Step) bool {
		e := step.Entry
		yes := needs[step.Container] || e != nil && (needs[e.KeyOf] || slices.ContainsFunc(e.Needs, func(name string) bool { return needs[name] }))
		if yes && e != nil && e.Login != nil {
			needs[step.Container] = true
		}
		return yes
	}
	first, signIns := split(logins, waits)
	then, own := split(links, waits)
	rest, slow := splitGroups(late, waits)
	own, home := split(slices.Concat(signIns, own), func(step engine.Step) bool { return s.tellsHome(step) })
	// An app's own settings come before what other apps want from it.
	others, theirs := split(own, func(step engine.Step) bool { return needs[step.Container] && !s.byOwnerIn(step.Container) })
	tell, use := split(others, func(step engine.Step) bool { return s.byOwnerIn(step.Container) })
	own = slices.Concat(claims, theirs, tell, use, opens, home)
	if now.Unfinished && s.signs {
		return first, then, slices.Concat(own, rest, slow), nil
	}
	return first, then, slices.Concat(rest, own, slow), nil
}

func (s Stack) byOwnerIn(container string) bool {
	return slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return s.container(p) == container && s.byOwner(p) })
}

func (s Stack) tellsHome(step engine.Step) bool {
	return step.Entry != nil && step.Entry.Set && slices.ContainsFunc(s.Apps, func(p pack.Pack) bool {
		home := s.homeOf(p)
		return s.container(p) == step.Container && home != "" && slices.ContainsFunc(step.Entry.Same, func(t pack.Test) bool { return t.Is == home })
	})
}

// split keeps the order. It returns the steps that don't pass, and those that do.
func split(steps []engine.Step, pass func(engine.Step) bool) (no, yes []engine.Step) {
	for _, step := range steps {
		if pass(step) {
			yes = append(yes, step)
		} else {
			no = append(no, step)
		}
	}
	return no, yes
}

// splitGroups is split for steps that wait for an app. Each of the two parts keeps
// the wait, if anything in it needs that.
func splitGroups(steps []engine.Step, pass func(engine.Step) bool) (no, yes []engine.Step) {
	for len(steps) > 0 {
		end := 1 + slices.IndexFunc(steps[1:], func(step engine.Step) bool { return step.Do == engine.WaitFor })
		if end == 0 {
			end = len(steps)
		}
		wait, group := steps[:1], steps[1:end]
		if steps[0].Do != engine.WaitFor {
			wait, group = nil, steps[:end]
		}
		a, b := split(group, func(step engine.Step) bool { return step.Do != engine.MakeInMount && pass(step) })
		if len(a) > 0 {
			no = append(append(no, wait...), a...)
		}
		if len(b) > 0 {
			yes = append(append(yes, wait...), b...)
		}
		steps = steps[end:]
	}
	return no, yes
}

// OwnerParts names the line that a person reads for each step after a sign-in.
func (s Stack) OwnerParts(steps []engine.Step) []string {
	app := func(container string) pack.Pack {
		i := slices.IndexFunc(s.Apps, func(p pack.Pack) bool { return s.container(p) == container })
		if i < 0 {
			return pack.Pack{}
		}
		return s.Apps[i]
	}
	var owner pack.Pack
	var tellers []pack.Pack
	with := map[string][]string{}
	for _, step := range steps {
		p, e := app(step.Container), step.Entry
		switch {
		case step.Claim != nil:
			owner = p
		case e == nil || e.KeyOf == "":
		case s.byOwner(p):
			if peer := app(e.KeyOf).Name; !slices.Contains(with[p.ID], peer) {
				with[p.ID] = append(with[p.ID], peer)
			}
		case e.KeyOf == s.container(owner) && !slices.ContainsFunc(tellers, func(t pack.Pack) bool { return t.ID == p.ID }):
			tellers = append(tellers, p)
		}
	}
	parts := make([]string, len(steps))
	opens := ""
	for i, step := range steps {
		switch { // Opening an app, and the start after it, are the last part of setting it up.
		case step.Opening != nil:
			opens = step.Opening.Gates[0].Container
			step.Container = opens
		case step.Do == engine.ComposeAll:
			step.Container = opens
		}
		p, e := app(step.Container), step.Entry
		switch {
		case step.Claim != nil:
			parts[i] = "Make the new " + p.Name + " yours"
		case s.tellsHome(step):
			parts[i] = "Tell your TV where " + p.Name + " is"
		case p.ID == owner.ID:
			parts[i] = "Add Films and Shows"
		case s.byOwner(p):
			parts[i] = "Set up " + p.Name + " with " + inWords(with[p.ID])
		case e != nil && e.KeyOf != "" && e.KeyOf == s.container(owner):
			parts[i] = "Connect " + names(tellers) + " to " + owner.Name
		case step.Do == engine.WaitFor:
			parts[i] = "Wait for " + p.Name + " to " + step.Wait.Until
		default:
			parts[i] = "Finish " + p.Name
		}
	}
	return parts
}

// inWords joins names the way that people do.
func inWords(list []string) string {
	if len(list) < 2 {
		return strings.Join(list, "")
	}
	return strings.Join(list[:len(list)-1], ", ") + " and " + list[len(list)-1]
}

// OwnerCode checks a code that the person copied at the app's maker.
func OwnerCode(p pack.Pack, text string) (string, error) {
	text = strings.TrimSpace(text)
	if checkCode(*p.Run.Takes, text) != nil {
		return "", errors.New(p.Run.Owner.Paste.Wrong)
	}
	return text, nil
}

// Wired lists what the apps have to know about each other, and what Croft puts into
// them. An engine.Comparer can see whether it is there.
func (s Stack) Wired() ([]engine.Step, error) {
	s.unsigned, s.joins = nil, nil
	now, err := s.entries()
	if err != nil {
		return nil, err
	}
	late, err := s.late(nil)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(append(now, late...), func(step engine.Step) bool {
		return step.Entry == nil || step.Entry.Login != nil || step.Do != engine.Add
	}), nil
}
