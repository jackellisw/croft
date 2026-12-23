package setup

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// keeper returns the app in the stack that gives the others their quality
// profiles. It is nil if there is none.
func (s Stack) keeper() *pack.Pack {
	i := slices.IndexFunc(s.Apps, pack.Pack.KeepsQuality)
	if i < 0 {
		return nil
	}
	return &s.Apps[i]
}

// quality is the choice for this stack. It is empty if no app can bring it about.
func (s Stack) quality() pack.QualityChoice {
	if p := s.keeper(); p != nil {
		choice, _ := p.Quality.Choice(s.wanted.Quality) // check knows that it is there.
		return choice
	}
	return pack.QualityChoice{}
}

// checkQuality says what is wrong with the quality in croft.yaml.
func (s Stack) checkQuality(packs []pack.Pack) error {
	if s.wanted.Quality == "" {
		return nil
	}
	p := s.keeper()
	if p == nil {
		var able []string
		for _, other := range packs {
			if other.KeepsQuality() {
				able = append(able, other.ID)
			}
		}
		return fmt.Errorf("quality needs one of these apps: %s", strings.Join(able, ", "))
	}
	if _, ok := p.Quality.Choice(s.wanted.Quality); !ok {
		var ids []string
		for _, c := range p.Quality.Choices {
			ids = append(ids, c.ID)
		}
		return fmt.Errorf("quality must be one of %s", strings.Join(ids, ", "))
	}
	return nil
}

// QualityFor lists the IDs of the apps that can get their quality profiles from
// another one.
func QualityFor(packs []pack.Pack) []string {
	ids := []string{}
	at := slices.IndexFunc(packs, pack.Pack.KeepsQuality)
	for _, p := range packs {
		if at >= 0 && p.Starts() && takesProfiles(packs[at], p) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// WithQuality returns the apps that a stack with this quality needs. A person who
// picks one on the page doesn't have to know which app brings it about. If no app
// in the list can use it, there is nothing to pick.
func WithQuality(apps []string, quality string, packs []pack.Pack) ([]string, string) {
	at := slices.IndexFunc(packs, pack.Pack.KeepsQuality)
	if quality == "" || at < 0 || slices.Contains(apps, packs[at].ID) {
		return apps, quality
	}
	if !slices.ContainsFunc(QualityFor(packs), func(id string) bool { return slices.Contains(apps, id) }) {
		return apps, ""
	}
	return append(slices.Clone(apps), packs[at].ID), quality
}

// Choosing returns the stack with another quality, for With. Without one, it
// keeps what it has.
func (s Stack) Choosing(quality string) Stack {
	if quality != "" {
		s.wanted.Quality = quality
	}
	return s
}

func takesProfiles(keeper, p pack.Pack) bool {
	l, _ := link(keeper, p)
	return l != nil && p.Profiles != nil
}

// sharings lists the steps that give the film and series managers their quality
// profiles. Croft can sign in only with what the person has just typed, so an app
// that comes later is up to the person.
func (s Stack) sharings(added []pack.Pack) ([]engine.Step, error) {
	p := s.keeper()
	if p == nil || len(s.only) > 0 || s.stops || s.goesOn || !s.answered(pack.Login) || !s.openTo(*p) {
		return nil, nil
	}
	isNew := func(id string) bool { return slices.ContainsFunc(added, func(a pack.Pack) bool { return a.ID == id }) }
	var steps []engine.Step
	for _, a := range s.typedIn {
		if a.ask != pack.Login {
			continue
		}
		one := s.filling(a.ask, a.values)
		for _, peer := range s.peers(*p) {
			if !takesProfiles(*p, peer) || !s.openTo(peer) || !isNew(p.ID) && !isNew(peer.ID) {
				continue
			}
			step, err := one.share(*p, peer, a.what)
			if err != nil {
				return nil, err
			}
			steps = append(steps, step)
		}
	}
	return steps, nil
}

// share lets p give peer its quality profiles.
func (s Stack) share(p, peer pack.Pack, login string) (engine.Step, error) {
	q := p.Quality
	l, offer := link(p, peer)
	at := slices.IndexFunc(p.Run.Accounts, func(a pack.Account) bool { return a.Session != nil })
	in, err := s.loginEntry(p, p.Run.Accounts[at], login)
	if err != nil {
		return engine.Step{}, err
	}
	in.Login.Key, in.Login.Before, in.Login.Then = nil, nil, nil // Croft only signs in and out.
	e := engine.Entry{
		App: p.Name, What: peer.Name, KeyOf: s.container(peer), Needs: s.needs(p, &peer),
		List: p.Calls[l.Call].Address(), Each: l.Each, Same: s.findsBy(*l, peer),
	}
	has, choice := peer.Profiles, s.quality()
	how := engine.Sharing{
		Login: *in.Login, Busy: *q.Busy, Failed: *q.Failed, Done: *q.Done, Name: has.Name, Chosen: choice.Profile,
		From: among(p, q.From), State: among(p, q.State), Has: among(peer, pack.Place{Call: has.Call, Each: has.Each}),
	}
	for _, c := range q.Choices {
		how.Profiles = append(how.Profiles, c.Profile)
	}
	if w := has.Waits; w != nil {
		how.Waits, how.Zero = new(among(peer, w.Place)), w.Zero
	}
	request := func(name string) engine.Request {
		var r engine.Request
		if err == nil {
			r, err = s.request(p, name, &peer)
		}
		return r
	}
	how.Add = request(p.Connect[offer].Call)
	if b := q.Before; b != nil {
		how.Before = &engine.Before{Read: request(b.Call), Must: *b.Must, Save: request(b.Save)}
	}
	for _, part := range q.Parts {
		how.Parts = append(how.Parts, engine.SharingPart{What: part.What, At: part.At, New: *part.New, Save: request(part.Save), Sync: request(part.Sync)})
	}
	return engine.Step{Do: engine.ShareQuality, Container: s.container(p), Entry: &e, Sharing: &how}, err
}

func among(p pack.Pack, at pack.Place) engine.Among {
	return engine.Among{Path: p.Calls[at.Call].Address(), Each: at.Each, Only: at.Only}
}

// aboutQuality says what the person should know about the quality before they
// approve the plan.
func (s Stack) aboutQuality(old *Stack, shares []engine.Step) []string {
	if len(shares) > 0 {
		c := s.quality()
		return []string{fmt.Sprintf("New downloads aim for %s. %s.", c.Name, strings.TrimSuffix(c.Size, "."))}
	}
	if old != nil && old.keeper() != nil && s.keeper() != nil && old.quality().ID != s.quality().ID {
		return []string{"The new quality is only for what Croft adds from now on. What is there keeps its profile."}
	}
	return nil
}

// leftToShare says what is left about the quality profiles of apps that come and
// go. Croft can't sign in to the app that has them without the person.
func (s Stack) leftToShare(old *Stack, added []pack.Pack, shares []engine.Step) []string {
	p := s.keeper()
	if p == nil || old == nil || !old.has(p.ID) {
		return nil // A new one says itself what is left.
	}
	var list []string
	for _, peer := range added {
		done := slices.ContainsFunc(shares, func(step engine.Step) bool { return step.Entry.KeyOf == s.container(peer) })
		if takesProfiles(*p, peer) && !old.has(peer.ID) && !done {
			list = append(list, fmt.Sprintf("Connect %s in %s, or it keeps its own quality profiles.", peer.Name, p.Name))
		}
	}
	for _, peer := range without(old.Apps, &s) {
		if takesProfiles(*p, peer) {
			list = append(list, fmt.Sprintf("Remove %s in %s too.", peer.Name, p.Name))
		}
	}
	return list
}
