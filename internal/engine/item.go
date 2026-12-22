package engine

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/jackellisw/croft/internal/pack"
)

// An item is what one or more apps say about the same film, series, album or book.
type item struct {
	// names holds every title. The first one is for people.
	names []string
	year  int
	// by is who made it, such as the artist. It is empty if the app doesn't say.
	by string
	// ids holds its numbers, by the name of the catalogue.
	ids map[string]string
	// entry is the item as the app returned it.
	entry any
}

func (f item) String() string {
	if f.year == 0 {
		return f.names[0]
	}
	return fmt.Sprintf("%s (%d)", f.names[0], f.year)
}

var withYear = regexp.MustCompile(`^(.*)\((\d{4})\)$`)

// parseTitle reads what a person typed, such as "A Film" or "A Film (1999)".
func parseTitle(title string) (item, error) {
	const longest = 200
	title = strings.TrimSpace(clean(title))
	year := 0
	if parts := withYear.FindStringSubmatch(title); parts != nil {
		title = strings.TrimSpace(parts[1])
		year, _ = strconv.Atoi(parts[2])
	}
	if plain(title) == "" || len(title) > longest {
		return item{}, Refusal(`give one title, such as "A Film" or "A Film (1999)"`)
	}
	return item{names: []string{title}, year: year}, nil
}

// spelling makes a title with accents match one that was typed without them.
var spelling = strings.NewReplacer(
	"'", "", "’", "", "ß", "ss", "æ", "ae", "œ", "oe",
	"á", "a", "à", "a", "â", "a", "ä", "a", "ã", "a", "å", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ñ", "n", "ó", "o", "ò", "o", "ô", "o", "ö", "o", "õ", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u",
)

// plain reduces a title to its words, so that small differences don't matter.
func plain(title string) string {
	title = spelling.Replace(strings.ToLower(title))
	return strings.Join(strings.FieldsFunc(title, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }), " ")
}

func (f item) shares(name string) bool {
	return slices.ContainsFunc(f.names, func(own string) bool { return plain(own) != "" && plain(own) == plain(name) })
}

// called reports whether a person means f by name. Between two items with the
// same title, the name of the maker comes after it.
func (f item) called(name string) bool {
	return f.shares(name) || f.by != "" && slices.ContainsFunc(f.names, func(own string) bool { return plain(own+" "+f.by) == plain(name) })
}

// apart returns f with its maker in the title. Without a maker it stays the same.
func (f item) apart() item {
	if f.by != "" {
		f.names = append([]string{f.names[0] + ", " + f.by}, f.names...)
	}
	return f
}

// sameMaker compares two names that can be written in different ways, such as
// "Mary Shelley" and "Shelley, Mary W.". A name that isn't known fits any other.
func sameMaker(a, b string) bool {
	if a, b = plain(a), plain(b); a == "" || b == "" || a == b {
		return true
	}
	others := strings.Fields(b)
	return slices.ContainsFunc(strings.Fields(a), func(word string) bool { return word != "the" && word != "and" && slices.Contains(others, word) })
}

// is reports whether f and g are the same item. Not every app knows the same
// numbers, and two apps can differ by a year.
func (f item) is(g item) bool {
	shared := false
	for catalogue, id := range f.ids {
		switch other := g.ids[catalogue]; other {
		case id:
			return true
		case "":
		default:
			shared = true
		}
	}
	if shared || !sameMaker(f.by, g.by) {
		return false
	}
	near := f.year == 0 || g.year == 0 || max(f.year, g.year)-min(f.year, g.year) <= 1
	return near && slices.ContainsFunc(g.names, f.shares)
}

// fits reports whether f could be the item that a person asked for.
func (f item) fits(wanted item) bool {
	name := wanted.names[0]
	return (wanted.year == 0 || wanted.year == f.year) && (f.called(name) || slices.ContainsFunc(f.names, func(own string) bool {
		return strings.Contains(" "+plain(own)+" ", " "+plain(name)+" ")
	}))
}

// read finds the numbers and the names of an entry in an app's list.
func read(entry any, how *pack.Follow) item {
	f := item{ids: map[string]string{}, by: textAt(entry, how.By), entry: entry}
	for catalogue, id := range how.IDs {
		for _, text := range every(entry, id.At) {
			// Some apps write 0 for a number that they don't know.
			if number, ok := strings.CutPrefix(text, id.Prefix); ok && number != "0" {
				f.ids[catalogue] = number
				break
			}
		}
	}
	if how.About == nil {
		f = f.named(entry, how)
	}
	return f
}

func (f item) named(entry any, how *pack.Follow) item {
	for _, at := range how.Titles {
		f.names = append(f.names, every(entry, at)...)
	}
	year := first(entry, how.Year)
	f.year, _ = strconv.Atoi(year[:min(4, len(year))])
	// A title that comes from a file's name often ends in the year.
	for i, name := range f.names {
		if parts := withYear.FindStringSubmatch(name); parts != nil && plain(parts[1]) != "" && parts[2] == strconv.Itoa(f.year) {
			f.names[i] = strings.TrimSpace(parts[1])
		}
	}
	return f
}

// hasNumber reports whether f has a number in a catalogue that the app uses.
func (f item) hasNumber(how *pack.Follow) bool {
	for catalogue := range how.IDs {
		if f.ids[catalogue] != "" {
			return true
		}
	}
	return false
}

// merge adds what another app says about the same item.
func (f item) merge(g item) item {
	f.names = slices.Concat(f.names, g.names)
	ids := maps.Clone(g.ids)
	maps.Copy(ids, f.ids)
	f.ids, f.by = ids, cmp.Or(f.by, g.by)
	if f.year == 0 {
		f.year = g.year
	}
	return f
}

// An index finds an item among many, without a look at each one.
type index struct {
	items  []item
	byID   map[string][]int
	byName map[string][]int
}

func newIndex() *index { return &index{byID: map[string][]int{}, byName: map[string][]int{}} }

func (x *index) add(f item) {
	at := len(x.items)
	x.items = append(x.items, f)
	for catalogue, id := range f.ids {
		x.byID[catalogue+" "+id] = append(x.byID[catalogue+" "+id], at)
	}
	for _, name := range f.names {
		x.byName[plain(name)] = append(x.byName[plain(name)], at)
	}
}

// find returns the place of the first item that is the same as f, or -1.
func (x *index) find(f item) int {
	for _, catalogue := range slices.Sorted(maps.Keys(f.ids)) {
		if found := x.byID[catalogue+" "+f.ids[catalogue]]; len(found) > 0 {
			return found[0]
		}
	}
	for _, name := range f.names {
		for _, at := range x.byName[plain(name)] {
			if x.items[at].is(f) {
				return at
			}
		}
	}
	return -1
}
