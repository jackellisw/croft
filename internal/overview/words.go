package overview

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// mostWords is how long a title on the page can be.
const mostWords = 8

func words(s string) int { return len(strings.Fields(s)) }

// sentence splits text after its first sentence.
func sentence(text string) (first, rest string) {
	if first, rest, ok := strings.Cut(text, ". "); ok {
		return first + ".", rest
	}
	return text, ""
}

// brief is the shortest thing that a result says, without a full stop.
func brief(res engine.Result) string {
	if res.Short != "" {
		return strings.TrimSuffix(res.Short, ".")
	}
	if healthOf(res) == Warning {
		return res.App + " has a warning"
	}
	text, _ := sentence(res.Say)
	text = strings.TrimSuffix(text, ".")
	if words(text) <= mostWords {
		return text
	}
	// What comes behind these is an explanation, and that is in the details.
	for _, mark := range []string{": ", ", ", " because "} {
		if head, _, ok := strings.Cut(text, mark); ok && words(head) > 1 && words(head) <= mostWords {
			return head
		}
	}
	return text
}

// title is the brief text of a result, with the name that tells its app from
// another one of the same kind.
func title(res engine.Result) string {
	text := brief(res)
	if rest, ok := strings.CutPrefix(text, bare(res.App)+" "); ok && !strings.HasPrefix(rest, "(") {
		return res.App + " " + rest
	}
	return text
}

// bare is an app's name without the container that tells two of them apart.
func bare(name string) string {
	name, _, _ = strings.Cut(name, " (")
	return name
}

// verbs are how a sentence goes on after the app's name, and how it starts
// without that name.
var verbs = [][2]string{{"is ", ""}, {"isn't ", "not "}, {"can reach ", "reaches "}}

// without leaves the app's name out of a text, because the page shows it above.
func (p painter) without(a engine.App, text string) string {
	names := []string{a.Name, bare(a.Name)}
	if first, _, ok := strings.Cut(bare(a.Name), " "); ok {
		names = append(names, first) // Such as an app with its version in the name.
	}
	for _, name := range names {
		if rest, ok := strings.CutPrefix(text, name+"'s "); ok {
			text = capital(rest)
			break
		}
		if rest, ok := strings.CutPrefix(text, name+" "); ok {
			text = rest
			for _, verb := range verbs {
				if rest, ok := strings.CutPrefix(text, verb[0]); ok {
					text = verb[1] + rest
					break
				}
			}
			text = capital(text)
			break
		}
	}
	// Another app's name can start with this one's.
	for _, other := range p.r.Apps {
		if other.Container != a.Container && slices.ContainsFunc(names, func(name string) bool { return strings.HasPrefix(other.Name, name) }) && strings.Contains(text, other.Name) {
			return text
		}
	}
	for _, name := range names {
		text = replaceName(text, name)
	}
	return text
}

// replaceName puts "it" or "its" where a text has a name in the middle.
func replaceName(text, name string) string {
	from := 0
	for {
		at := strings.Index(text[from:], " "+name)
		if at < 0 {
			return text
		}
		at += from
		rest := text[at+1+len(name):]
		word := " it"
		if after, ok := strings.CutPrefix(rest, "'s"); ok {
			word, rest = " its", after
		}
		if next, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(next) || unicode.IsDigit(next) {
			from = at + 1
			continue
		}
		text = text[:at] + word + rest
		from = at + len(word)
	}
}

// saw is what is behind a line about an app: the whole sentence if the line is
// shorter, what Croft saw, and what the app or Croft adds.
func saw(res engine.Result) []string {
	lines := []string{}
	if !res.NeedsKey && healthOf(res) != Warning && strings.TrimSuffix(res.Say, ".") != brief(res) {
		lines = add(lines, res.Say)
	}
	lines = add(lines, res.Evidence...)
	lines = add(lines, res.Notes...)
	if res.Remark != "" {
		lines = add(lines, res.Remark)
	}
	return lines
}

// seen is what is behind a problem.
func seen(res engine.Result) []string {
	switch {
	case healthOf(res) == Warning:
		return res.Notes
	case res.NeedsKey: // The title says it all.
		return res.Evidence
	}
	return add([]string{res.Say}, res.Evidence...)
}

// add appends the lines that aren't there yet.
func add(lines []string, more ...string) []string {
	for _, line := range more {
		if !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return lines
}

func topicName(t pack.Topic) string { return capital(string(t)) }

func numbered(id string, i int) string {
	if i == 0 {
		return id
	}
	return fmt.Sprintf("%s#%d", id, i+1)
}

// capital makes the first letter big.
func capital(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	if size == 0 {
		return s
	}
	return string(unicode.ToUpper(first)) + s[size:]
}
