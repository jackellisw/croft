package hide

import (
	"regexp"
	"strings"
)

// names are what people and apps call a secret, or a part of a login.
const names = `(?:key|token|passw(?:or)?d|pass(?:phrase)?|pwd|auth(?:orization)?|secret|cookie|session|sess|sid|csrf|xsrf|credential|user(?:name)?|login|e-?mail|claim|\botp|\bpin|signature|\bsig|[?&]r)(?:[_-]?(?:id|hash|value|string))?s?`

var (
	named = regexp.MustCompile(`(?i)` + names + `(?:\\*["'])?\s*[:=]\s*`)
	quote = regexp.MustCompile(`^\\*["']`)
	// ends is where a value without quotes ends, because another one begins.
	ends = regexp.MustCompile(`[&,;](?:["']?[\w.-]+["']?\s*[:=]|$)|["'\s]|$`)
	// header is a login in a request. Everything behind it can be a part of that.
	header = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:[a-z]+\s+)?)\S.*`)
	// A cookie is a row of names and values, and all of it is secret.
	cookies = regexp.MustCompile(`(?i)(cookie["']?\s*[:=]\s*)[^\s=]+=.+`)
	// These have the name in another way than before a sign.
	inXML    = regexp.MustCompile(`(?i)(<[\w:.-]*` + names + `(?:\s[^<>]*)?>)[^<]+`)
	encoded  = regexp.MustCompile(`(?i)(` + names + `(?:%22)?%3[ad](?:%22)?).*?(%26|[&\s"']|$)`)
	option   = regexp.MustCompile(`(?i)(\s--?[\w-]*(?:key|token|pass\w*|pwd|secret|user(?:name)?|login|auth)\s+["']?)[^\s"'-][^\s"']*`)
	sentence = regexp.MustCompile(`(?i)\b((?:password|passwd|passphrase|token|api ?key|secret)\s+(?:(?:is|was)\s+)?["']?)[^\s"',]*\d[^\s"',]*`)
	person   = regexp.MustCompile(`(?i)\b((?:user(?:name)?|account|login)\s+)(?:'[^']+'|"[^"]+")`)
	// word can be the rest of a value that didn't fit on its line.
	word = regexp.MustCompile(`^\s*[A-Za-z0-9+/=_.~-]{8,}\s*$`)

	beginsBlock = regexp.MustCompile(`-----BEGIN [A-Z ]+-----`)
	endsBlock   = regexp.MustCompile(`-----END [A-Z ]+-----`)
)

// longest is how many lines a secret can go on for.
const longest = 40

// A reader goes through lines, and remembers whether a secret goes on.
type reader struct {
	// until finds the end of the secret in a line, or returns less than 0.
	until func(string) int
	lines int
	// below means that the value is in the next line, and wrapped that it may go
	// on there.
	below, wrapped bool
}

// next hides the secrets that have a name in a line, or in one before it.
func (r *reader) next(line string) string {
	below, wrapped := r.below, r.wrapped
	r.below, r.wrapped = false, false
	start := ""
	switch {
	case r.until != nil:
		end := r.until(line)
		if r.lines--; end < 0 && r.lines > 0 {
			return Mark
		}
		if r.until = nil; end >= 0 {
			start, line = Mark, line[end:]
		}
	case below && strings.TrimSpace(line) == "":
		r.below = true
		return line
	case below && !named.MatchString(line):
		return r.value(strings.TrimSpace(line), true)
	case wrapped && word.MatchString(line):
		r.wrapped = true
		return Mark
	}
	if at := beginsBlock.FindStringIndex(line); at != nil {
		if end := endsBlock.FindStringIndex(line); end != nil && end[0] > at[1] {
			return start + line[:at[1]] + Mark + line[end[0]:]
		}
		r.goesOn(func(line string) int {
			if at := endsBlock.FindStringIndex(line); at != nil {
				return at[0]
			}
			return -1
		})
		return start + line[:at[1]]
	}
	line = header.ReplaceAllString(line, "${1}"+Mark)
	line = cookies.ReplaceAllString(line, "${1}"+Mark)
	line = inXML.ReplaceAllString(line, "${1}"+Mark)
	line = encoded.ReplaceAllString(line, "${1}"+Mark+"${2}")
	line = r.named(line)
	line = option.ReplaceAllString(line, "${1}"+Mark)
	line = person.ReplaceAllString(line, "${1}"+Mark)
	return start + sentence.ReplaceAllString(line, "${1}"+Mark)
}

func (r *reader) goesOn(until func(string) int) { r.until, r.lines = until, longest }

// named hides each value that has the name of a secret.
func (r *reader) named(line string) string {
	at := named.FindStringIndex(line)
	if at == nil {
		return line
	}
	name, before, rest := line[at[0]:at[1]], line[:at[1]], line[at[1]:]
	switch {
	case rest == "":
		r.below = true
		return before
	case strings.HasPrefix(strings.ToLower(name), "authorization") && !strings.ContainsAny(name, `"'`):
		return line // That was a header, and is hidden already.
	}
	return before + r.value(rest, false) // That goes on with what comes after the value.
}

// value hides the value that a text starts with, and goes on with the rest of
// it. whole means that the text is nothing else, so there is no other end.
//
// A value can have spaces in it if it has quotes, and most other signs if it hasn't.
func (r *reader) value(text string, whole bool) string {
	if open := quote.FindString(text); open != "" {
		until := func(text string) int { return closing(text, open) }
		end := until(text[len(open):])
		if end < 0 {
			r.goesOn(until)
			return open + Mark
		}
		return open + Mark + r.named(text[len(open)+end:])
	}
	if strings.HasPrefix(text, "[") || strings.HasPrefix(text, "{") {
		depth := 0
		until := func(text string) int { return balanced(text, &depth) }
		end := until(text)
		if end < 0 {
			r.goesOn(until)
			return Mark
		}
		if strings.HasPrefix(text, Mark) && strings.ContainsAny(text[end:min(end+1, len(text))], "&<>") {
			end += ends.FindStringIndex(text[end:])[0] // Something hid only the start of it.
		}
		return Mark + r.named(text[end:])
	}
	if whole {
		return Mark
	}
	end := ends.FindStringIndex(text)[0]
	if end == 0 {
		return r.named(text)
	}
	r.wrapped = end == len(text) && end >= shortest
	return Mark + r.named(text[end:])
}

// closing finds the end of a text in quotes, or returns -1.
func closing(text, quote string) int {
	for from := 0; ; {
		i := strings.Index(text[from:], quote)
		if i < 0 {
			return -1
		}
		if i += from; i == 0 || text[i-1] != '\\' {
			return i
		}
		from = i + len(quote)
	}
}

// balanced finds the end of a list or an object, or returns -1. depth is how
// many are open, and stays for the next line.
func balanced(text string, depth *int) int {
	for i, r := range text {
		switch r {
		case '[', '{':
			*depth++
		case ']', '}':
			if *depth--; *depth <= 0 {
				return i + 1
			}
		}
	}
	return -1
}
