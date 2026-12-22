package setup

import (
	"fmt"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// takesUsenetToo reports whether p does the usenet side of this stack next to
// its own work. It does if the stack has a provider at all.
func (s Stack) takesUsenetToo(p pack.Pack) bool {
	return p.Run.Also != nil && len(s.listed[pack.UsenetProvider]) > 0
}

// faces lists what p looks like to the other apps. One that takes usenet too
// looks like two download clients.
func (s Stack) faces(p pack.Pack) []pack.Pack {
	if !s.takesUsenetToo(p) {
		return []pack.Pack{p}
	}
	second := p
	second.Name, second.Offers = p.Run.Also.Name, p.Run.Also.Offers
	return []pack.Pack{p, second}
}

// providersFor is what goes at the end of p's settings for the usenet providers
// that the person typed. The first one is the main one.
func (s Stack) providersFor(p pack.Pack) (string, error) {
	takers := s.takers(pack.UsenetProvider)
	at := slices.IndexFunc(takers, func(t pack.Pack) bool { return t.ID == p.ID })
	var first Stack
	backups, found := []string{}, false
	for _, a := range s.typedIn {
		if a.ask != pack.UsenetProvider {
			continue
		}
		one := s.with(inQuotes(a), at, len(takers))
		if !found {
			first, found = one, true
			continue
		}
		text, err := engine.Fill(p.Run.Also.Backup, one.values(p, nil))
		if err != nil {
			return "", fmt.Errorf("%s: %w", p.Name, err)
		}
		backups = append(backups, fmt.Sprint(text))
	}
	if !found {
		return "", nil
	}
	values := first.values(p, nil)
	values["backups"] = "[" + strings.Join(backups, ", ") + "]"
	text, err := engine.Fill(p.Run.Also.Text, values)
	if err != nil {
		return "", fmt.Errorf("%s: %w", p.Name, err)
	}
	return fmt.Sprint(text), nil
}

// inQuotes makes what the person typed fit between the quotes in a settings file.
// The secrets are still placeholders. They get the same when Croft fills them in.
func inQuotes(a account) account {
	values := map[string]any{}
	for field, value := range a.values {
		if text, ok := value.(string); ok && field != "password" {
			value = engine.Quoted(text)
		}
		values[field] = value
	}
	a.values = values
	return a
}

// settled says why the usenet providers can't change any more. An app that has
// them in its first settings gets no others from Croft.
func (s Stack) settled(old *Stack) error {
	if old == nil || slices.Equal(s.before[pack.UsenetProvider], s.listed[pack.UsenetProvider]) {
		return nil
	}
	for _, p := range s.Apps {
		if p.Run.Also != nil && old.has(p.ID) {
			return fmt.Errorf("%s has its settings already, and Croft doesn't change them. Change its usenet providers on its own page, and leave them out here", p.Name)
		}
	}
	return nil
}
