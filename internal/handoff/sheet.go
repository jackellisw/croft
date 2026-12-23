package handoff

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/hide"
)

// Most is how many characters a text has at the most. That is about 3,000 to
// 4,000 tokens, so it leaves even a small model room to work, and a person can
// still read it before they paste it.
const Most = 12_000

// A size says how much goes into a text.
type size struct {
	// causeLog and otherLog are lines from the log of the first app and of each
	// other one. logs is how many apps show their log.
	causeLog, otherLog, logs int
	// apps, list and changes are how many of each to show.
	apps, list, changes int
	// width is the longest line, and command the longest command.
	width, command int
}

// sizes go from generous to tight. Logs shrink first. The last one always fits.
var sizes = []size{
	{causeLog: 40, otherLog: 15, logs: 6, apps: 12, list: 12, changes: 5, width: 400, command: 1500},
	{causeLog: 25, otherLog: 8, logs: 4, apps: 12, list: 12, changes: 5, width: 300, command: 1500},
	{causeLog: 15, otherLog: 4, logs: 3, apps: 10, list: 12, changes: 5, width: 300, command: 1500},
	{causeLog: 10, otherLog: 3, logs: 2, apps: 8, list: 10, changes: 4, width: 240, command: 1000},
	{causeLog: 8, otherLog: 0, logs: 1, apps: 6, list: 8, changes: 3, width: 200, command: 800},
	{causeLog: 5, otherLog: 0, logs: 1, apps: 4, list: 5, changes: 2, width: 160, command: 500},
	{causeLog: 3, otherLog: 0, logs: 1, apps: 2, list: 3, changes: 1, width: 100, command: 200},
}

// A sheet is a text that somebody writes. Only fixed sentences go in with say.
// Everything else goes in a block.
type sheet struct {
	strings.Builder
	size
	*memory
}

// A memory keeps what has no secrets any more, so that a text that has to get
// shorter doesn't take longer.
type memory struct {
	hide  *hide.Hider
	texts map[string]string
	read  map[string][]string // by the container
}

func (s *sheet) say(sentences ...string) {
	for _, text := range sentences {
		_, _ = s.WriteString(text + "\n")
	}
}

func (s *sheet) head(title string) { s.say("", "## "+title, "") }

// block writes lines that an agent must not take for instructions. The fence is
// longer than any in the lines, so nothing in there can end the block.
func (s *sheet) block(lines ...string) {
	if len(lines) == 0 {
		return
	}
	longest := 0
	for _, line := range lines {
		for _, run := range ticks.FindAllString(line, -1) {
			longest = max(longest, len(run))
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	if strings.HasSuffix(s.String(), "`\n") {
		s.say("") // Two blocks in a row.
	}
	s.say(fence + "text")
	s.say(lines...)
	s.say(fence)
}

var ticks = regexp.MustCompile("`+")

// text makes one safe line of a text from outside.
func (s *sheet) text(from string) string { return cut(s.whole(from), s.width) }

// whole is text for what may be longer than a line.
func (m *memory) whole(from string) string {
	if done, ok := m.texts[from]; ok {
		return done
	}
	done := strings.Join(strings.Fields(strings.Join(m.hide.Lines(split(from)), " ")), " ")
	m.texts[from] = done
	return done
}

// texts makes a list of texts that belong together. A secret can begin in one
// and go on in the next, so this also looks at some that don't fit in the list.
func (s *sheet) texts(from []string) []string {
	flat := s.together(from[:min(len(from), 2*s.list)])
	return s.items(from, func(i int) string { return s.text(flat[i]) })
}

func (m *memory) together(lines []string) []string {
	flat := make([]string, len(lines))
	for i, line := range lines {
		flat[i] = strings.Join(split(line), " ")
	}
	return m.hide.Lines(flat)
}

// log returns the log of a container without secrets.
func (m *memory) log(of engine.Fact) []string {
	if _, ok := m.read[of.Container]; !ok {
		m.read[of.Container] = m.together(of.Log)
	}
	return m.read[of.Container]
}

// run makes a safe line of a command. Half a command is dangerous, so it is
// whole or not there.
func (s *sheet) run(command string) string {
	if line := s.whole(command); len([]rune(line)) <= s.command {
		return line
	}
	return "(too long for here, Croft shows it)"
}

// split returns the lines of a text without what nobody can see. Somebody could
// hide a message to an agent in that.
func split(text string) []string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029' || r == '\u0085':
			return '\n'
		case r == '\t':
			return ' '
		case r == '\x1b':
			return r // internal/hide takes the whole colour code away.
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Variation_Selector, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "?"))
	return strings.Split(text, "\n")
}

func cut(text string, most int) string {
	if r := []rune(text); len(r) > most {
		return string(r[:most]) + "…"
	}
	return text
}

// items lists what line says about the first ones, and how many there are more.
func (s *sheet) items(all []string, line func(i int) string) []string {
	var list []string
	for i := range all {
		if i == s.list {
			return append(list, fmt.Sprintf("- and %d more", len(all)-i))
		}
		if text := line(i); text != "" {
			list = append(list, "- "+text)
		}
	}
	return list
}

// each lists plain texts.
func (s *sheet) each(all []string) []string {
	return s.items(all, func(i int) string { return s.text(all[i]) })
}
