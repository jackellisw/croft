// Package hide takes secrets out of what apps write, before an AI agent or
// anybody else outside this server reads it. Whatever Croft hands over goes
// through here, so there is one way to do it.
//
// It knows some secrets, and finds the others by how they look. If it isn't
// sure, it hides too much.
package hide

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	// Mark stands where a secret was.
	Mark = "[hidden]"
	// Address stands where an address on the internet was.
	Address = "[address]"
)

// A Service is one that the person has an account with, such as an indexer.
type Service struct {
	// Label takes the place of its names.
	Label string
	Names []string
}

// A Hider also knows the secrets and services of one stack. A nil one only
// hides what looks like a secret.
type Hider struct {
	keys   []string
	names  *regexp.Regexp
	labels map[string]string // by the name, squashed
}

const (
	// shortest is the length of a key that can't be an ordinary word.
	shortest = 8
	// loose is the length of a name that Croft also finds in another spelling.
	loose = 4
)

// New makes a Hider. If two services have the same name, the first one counts.
func New(keys []string, services []Service) *Hider {
	h := &Hider{labels: map[string]string{}}
	for _, key := range keys {
		if len(key) >= shortest {
			h.keys = add(add(h.keys, key), url.QueryEscape(key))
		}
	}
	longestFirst := func(a, b string) int { return cmp.Compare(len(b), len(a)) }
	slices.SortStableFunc(h.keys, longestFirst)
	var names []string
	for _, s := range services {
		for _, name := range s.Names {
			small := squash(name)
			if len([]rune(small)) < 2 || h.labels[small] != "" || slices.Contains(ownWords, small) {
				continue
			}
			h.labels[small] = s.Label
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return h
	}
	slices.SortStableFunc(names, longestFirst)
	for i, name := range names {
		names[i] = pattern(name)
	}
	h.names = regexp.MustCompile(strings.Join(names, "|"))
	return h
}

// ownWords are in the marks themselves.
var ownWords = []string{"hidden", "address", "service"}

func add(list []string, text string) []string {
	if slices.Contains(list, text) {
		return list
	}
	return append(list, text)
}

// squash leaves only the letters and numbers of a name.
func squash(name string) string {
	return strings.Map(func(r rune) rune {
		if !wordy(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

func wordy(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// pattern finds a name, also with other signs between its letters. A short one
// has to be exactly the same, because it could be a part of ordinary text.
func pattern(name string) string {
	small := squash(name)
	if len([]rune(small)) < loose {
		return regexp.QuoteMeta(name)
	}
	var letters []string
	for _, r := range small {
		letters = append(letters, regexp.QuoteMeta(string(r)))
	}
	return "(?i:" + strings.Join(letters, "[ ._-]?") + ")"
}

// services replaces the names of services.
func (h *Hider) services(line string) string {
	if h == nil || h.names == nil {
		return line
	}
	return replaceWords(h.names, line, func(name string) string { return cmp.Or(h.labels[squash(name)], name) })
}

// replaceWords replaces what find finds, unless it is only a part of a word.
func replaceWords(find *regexp.Regexp, line string, with func(string) string) string {
	var out strings.Builder
	from := 0
	for _, at := range find.FindAllStringIndex(line, -1) {
		before, after := []rune(line[:at[0]]), []rune(line[at[1]:])
		if len(before) > 0 && wordy(before[len(before)-1]) || len(after) > 0 && wordy(after[0]) {
			continue
		}
		_, _ = out.WriteString(line[from:at[0]] + with(line[at[0]:at[1]]))
		from = at[1]
	}
	return out.String() + line[from:]
}

// Text hides what is secret in one text.
func (h *Hider) Text(text string) string {
	return strings.Join(h.Lines(strings.Split(text, "\n")), "\n")
}

var (
	colour = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")
	// stamp is the time that Docker puts before a line.
	stamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?Z `)
)

// printable leaves out what a person can't see, such as colours, and signs that
// could cut a secret in two.
func printable(line string) string {
	return strings.Map(func(r rune) rune {
		if r == '\t' {
			return ' '
		}
		if unicode.IsPrint(r) && !unicode.Is(unicode.Variation_Selector, r) {
			return r
		}
		return -1
	}, colour.ReplaceAllString(line, ""))
}

// Lines hides what is secret in lines that belong together, because a secret can
// go on in the next one. It returns as many lines as it gets.
func (h *Hider) Lines(lines []string) []string {
	stamps, bodies := make([]string, len(lines)), make([]string, len(lines))
	for i, line := range lines {
		line = printable(line)
		stamps[i] = stamp.FindString(line)
		bodies[i] = line[len(stamps[i]):]
	}
	if h != nil {
		hideKnown(bodies, h.keys)
	}
	var r reader
	for i, body := range bodies {
		if endsBlock.MatchString(body) && r.until == nil {
			hideBlock(bodies[:i])
		}
		bodies[i] = h.looks(r.next(body))
	}
	for i := range bodies {
		bodies[i] = stamps[i] + bodies[i]
	}
	return bodies
}

// hideBlock hides the end of a private key whose first lines aren't there.
func hideBlock(lines []string) {
	for i := len(lines) - 1; i >= 0 && !strings.Contains(strings.TrimSpace(lines[i]), " "); i-- {
		lines[i] = Mark
	}
}

// hideKnown hides keys in lines, also a key that goes on in the next line.
func hideKnown(lines, keys []string) {
	var all strings.Builder
	starts := make([]int, len(lines))
	for i, line := range lines {
		starts[i] = all.Len()
		_, _ = all.WriteString(strings.TrimSpace(line))
	}
	text := all.String()
	secret := make([]bool, len(text))
	found := false
	for _, key := range keys {
		for from := 0; ; {
			at := strings.Index(text[from:], key)
			if at < 0 {
				break
			}
			for i := range key {
				secret[from+at+i] = true
			}
			from, found = from+at+len(key), true
		}
	}
	if !found {
		return
	}
	for i, line := range lines {
		body := strings.TrimSpace(line)
		var out strings.Builder
		for j := range len(body) {
			switch at := starts[i] + j; {
			case !secret[at]:
				_ = out.WriteByte(body[j])
			case j == 0 || !secret[at-1]:
				_, _ = out.WriteString(Mark)
			}
		}
		lines[i] = strings.Replace(line, body, out.String(), 1)
	}
}
