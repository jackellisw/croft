package setup

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// listable are the accounts of which a person can have several. Each has an address.
var listable = []pack.Ask{pack.UsenetProvider, pack.UsenetIndexer, pack.ScraperSite}

// checkListed cleans the addresses in croft.yaml.
func checkListed(listed map[pack.Ask][]string) (map[pack.Ask][]string, error) {
	var errs []error
	clean := map[pack.Ask][]string{}
	for _, ask := range slices.Sorted(maps.Keys(listed)) {
		if !slices.Contains(listable, ask) {
			errs = append(errs, fmt.Errorf("accounts can only have %s and %s, besides %s", pack.UsenetProvider, pack.UsenetIndexer, pack.ScraperSite))
			continue
		}
		clean[ask] = []string{}
		for i, at := range listed[ask] {
			read := readServer
			if ask != pack.UsenetProvider {
				read = func(at string) (string, error) { at, _, err := readIndexer(at); return at, err }
			}
			at, err := read(at)
			switch {
			case err != nil: // It could be a password in the wrong place, so this names only the line.
				errs = append(errs, fmt.Errorf("accounts: number %d of %s is wrong. For this one, %w", i+1, ask, err))
			case slices.Contains(clean[ask], at):
				errs = append(errs, fmt.Errorf("accounts: %s is there twice", at))
			default:
				clean[ask] = append(clean[ask], at)
			}
		}
	}
	return clean, errors.Join(errs...)
}

// join puts what the person typed together with what croft.yaml lists and what
// the stack had before. croft.yaml decides, if it says anything about a kind of
// account. Otherwise what is there stays.
func (s *Stack) join(old *Stack) {
	s.before, s.listed, s.unsure = nil, map[pack.Ask][]string{}, false
	if old != nil {
		s.before = old.wanted.Accounts
		s.unsure = s.before[pack.UsenetProvider] == nil && len(old.takers(pack.UsenetProvider)) > 0
	}
	for _, ask := range listable {
		list, said := s.wanted.Accounts[ask]
		if !said {
			list, said = s.before[ask]
		}
		list = slices.Clone(list)
		for _, a := range s.typedIn {
			if a.ask == ask && !slices.Contains(list, a.at) {
				list, said = append(list, a.at), true
			}
		}
		if said {
			s.listed[ask] = append([]string{}, list...)
		}
	}
}

// isMain reports whether the apps ask a provider first. That is the first one
// that Croft knows of. If the stack is from before Croft wrote them down, there
// may be one already, and then it is only the one that the person calls so.
func (s Stack) isMain(a account) bool {
	return s.listed[a.ask][0] == a.at && a.role != backup && (a.role == mainRole || !s.unsure)
}

// called names an account in a sentence.
func (s Stack) called(a account) string {
	if a.ask == pack.UsenetProvider && !s.isMain(a) {
		return strings.Replace(a.what, "your ", "your backup ", 1)
	}
	return a.what
}

// clash says why the accounts can't go together like this.
func (s Stack) clash(old *Stack) error {
	var errs []error
	list := s.listed[pack.UsenetProvider]
	takers := s.takers(pack.UsenetProvider)
	for _, a := range s.typedIn {
		if a.ask != pack.UsenetProvider {
			continue
		}
		if a.role == mainRole && !s.isMain(a) {
			errs = append(errs, fmt.Errorf("%s is your main usenet provider already. Choose backup for %s, or take the other one out of croft.yaml first", list[0], a.at))
		}
		if a.role == backup && list[0] == a.at && !s.unsure {
			errs = append(errs, fmt.Errorf("%s can't be a backup, because no other usenet provider is the main one", a.at))
		}
		if a.allowed < len(takers) {
			errs = append(errs, fmt.Errorf("%s need at least one connection each, and %s allows only %d", names(takers), a.at, a.allowed))
		}
		if old == nil || !slices.Contains(s.before[a.ask], a.at) {
			continue
		}
		// An app that is there keeps all the connections that Croft gave it.
		added := without(takers, old)
		stay := slices.DeleteFunc(old.takers(a.ask), func(p pack.Pack) bool { return !s.has(p.ID) })
		if len(added) > 0 && len(stay) > 0 {
			errs = append(errs, fmt.Errorf("%s has its connections to %s already, and Croft doesn't change them. Add this provider to %s on its own page, with the connections that are left", names(stay), a.at, names(added)))
		}
	}
	keep := func(list, others []string) []string {
		return slices.DeleteFunc(slices.Clone(list), func(at string) bool { return !slices.Contains(others, at) })
	}
	was := s.before[pack.UsenetProvider]
	if !slices.Equal(keep(was, list), keep(list, was)) {
		errs = append(errs, errors.New("croft can't make another usenet provider the main one. Change the priority in the apps, and put croft.yaml back in the old order"))
	}
	return errors.Join(errs...)
}

// dropped lists the accounts that the stack had and that croft.yaml doesn't list any more.
func (s Stack) dropped() []account {
	var list []account
	for _, ask := range listable {
		for _, at := range s.before[ask] {
			if slices.Contains(s.listed[ask], at) {
				continue
			}
			// These are all the values that a call to remove it can use.
			values := map[string]any{"address": at}
			if ask == pack.UsenetProvider {
				values = map[string]any{"host": at, "id": serverID(at)}
			} else if _, host, err := readIndexer(at); err == nil {
				values["host"] = host
			}
			list = append(list, account{ask: ask, what: at, at: at, values: values})
		}
	}
	return list
}

// drops lists the steps that take those out of the apps that stay.
func (s Stack) drops(old *Stack) ([]engine.Step, error) {
	var steps []engine.Step
	for _, a := range s.dropped() {
		one := s.filling(a.ask, a.values)
		for _, p := range old.takers(a.ask) {
			for _, how := range p.Run.Accounts {
				if how.Ask != a.ask || how.Undo == "" || !s.has(p.ID) {
					continue
				}
				e := engine.Entry{App: p.Name, What: a.what, List: p.Calls[how.List].Address(), None: p.Calls[how.List].None, Each: how.Each}
				var err error
				if e.Same, err = one.tests(p, how.Same, nil); err == nil {
					err = one.removal(p, how, &e)
				}
				if err != nil {
					return nil, err
				}
				steps = append(steps, engine.Step{Do: engine.Remove, Container: s.container(p), Entry: &e})
			}
		}
	}
	return steps, nil
}

// aboutAccounts says what a person should know about the accounts before they approve.
func (s Stack) aboutAccounts(runs bool) []string {
	var notes, there, gone []string
	takers := s.takers(pack.UsenetProvider)
	for _, a := range s.typedIn {
		if a.ask == pack.UsenetProvider && len(takers) > 1 {
			notes = append(notes, fmt.Sprintf("%s share the %d connections of %s.", names(takers), a.allowed, s.called(a)))
		}
	}
	for _, ask := range listable {
		for _, at := range s.listed[ask] {
			if !slices.Contains(s.before[ask], at) && !slices.ContainsFunc(s.typedIn, func(a account) bool { return a.ask == ask && a.at == at }) {
				there = append(there, at)
			}
		}
	}
	for _, a := range s.dropped() {
		gone = append(gone, a.at)
	}
	if len(there) > 0 {
		notes = append(notes, fmt.Sprintf("Croft has no login for %s. If your apps don't have it yet, add it there.", strings.Join(there, " and ")))
	}
	if len(gone) > 0 && !runs {
		notes = append(notes, fmt.Sprintf("The apps aren't there, so %s stays in their settings.", strings.Join(gone, " and ")))
	}
	return notes
}
