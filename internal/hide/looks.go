package hide

import (
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// These find secrets by how they look.
var (
	bearer = regexp.MustCompile(`(?i)(bearer\s+|basic\s+)[a-z0-9+/=._~-]{6,}`)
	// news is how somebody signs in to a news server.
	news = regexp.MustCompile(`(?i)\b(authinfo\s+(?:user|pass)\s+)\S+`)
	// asUser is a name and a password for a command. Two numbers are a user and a group.
	asUser = regexp.MustCompile(`((?:^|\s)(?:-u|--user)[ =]?)[^\s:/]*[^\s:/\d][^\s:/]*:\S+`)
	signed = regexp.MustCompile(`\beyJ[\w-]+\.[\w-]+(?:\.[\w-]*)?`)
	// prefixed keys say themselves what they are.
	prefixed = regexp.MustCompile(`\b(?:claim|gh[opsru]|glpat|sk|pk|xox[a-z])[-_][\w-]{8,}`)
	base64   = regexp.MustCompile(`[A-Za-z0-9+/]{43}=`)
	random   = regexp.MustCompile(`\b(?:[0-9a-fA-F]{20,}|[0-9a-fA-F]{8}(?:-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}|[A-Za-z0-9_-]{32,})\b`)
	letters  = regexp.MustCompile(`\b[A-Za-z0-9]{16,}\b`)
	// token can have signs in it that also join words. Longer ones are random.
	token = regexp.MustCompile(`\b[A-Za-z0-9_-]{20,31}\b`)
	blob  = regexp.MustCompile(`[A-Za-z0-9+/]{40,}={0,2}`)
	// A login on a line of its own, and an address with a password as part of its path.
	pair   = regexp.MustCompile(`\b([\w-]+:)[A-Za-z0-9]{20,}\b`)
	inPath = regexp.MustCompile(`(/s/)[^/\s?"']+`)
	email  = regexp.MustCompile(`[A-Za-z0-9._%+-]+(?:@|%40)[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	// login is a name and a password before a machine, without a scheme.
	login = regexp.MustCompile(`[\w.%+-]+:[^\s@"'/]+@`)

	web  = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)([^\s"'<>\\` + "`" + `]+)`)
	card = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b`)
	ipv4 = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}`)
	ipv6 = regexp.MustCompile(`[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}(?:(?:\.\d{1,3}){3})?`)
	host = regexp.MustCompile(`(?:[A-Za-z0-9_-]+\.)+[A-Za-z]{2,}(?::\d{2,5}\b)?`)
)

// looks hides what looks like a secret, and what leads to the person: where they
// live on the internet, and the services they pay for.
func (h *Hider) looks(line string) string {
	line = web.ReplaceAllStringFunc(line, h.address)
	line = bearer.ReplaceAllString(line, "${1}"+Mark)
	line = news.ReplaceAllString(line, "${1}"+Mark)
	line = asUser.ReplaceAllString(line, "${1}"+Mark)
	line = signed.ReplaceAllString(line, Mark)
	line = prefixed.ReplaceAllString(line, Mark)
	line = base64.ReplaceAllString(line, Mark)
	line = pair.ReplaceAllString(line, "${1}"+Mark)
	line = inPath.ReplaceAllString(line, "${1}"+Mark)
	line = login.ReplaceAllString(line, Mark+"@")
	line = email.ReplaceAllString(line, Mark)
	line = random.ReplaceAllString(line, Mark)
	for _, find := range []*regexp.Regexp{blob, letters} {
		line = find.ReplaceAllStringFunc(line, func(text string) string {
			if mixed(text) {
				return Mark
			}
			return text
		})
	}
	line = token.ReplaceAllStringFunc(line, func(text string) string {
		if scrambled(text) {
			return Mark
		}
		return text
	})
	line = h.services(line)
	line = card.ReplaceAllString(line, Mark)
	line = ipv4.ReplaceAllStringFunc(line, hideIP)
	line = ipv6.ReplaceAllStringFunc(line, hideIP)
	return replaceWords(host, line, func(name string) string {
		name, port, _ := strings.Cut(name, ":")
		if port != "" {
			port = ":" + port
		}
		if outside(name, port != "") {
			name = Address
		}
		return name + port
	})
}

// address hides the login in an address. If it leads to the internet, only the
// service that it belongs to stays.
func (h *Hider) address(text string) string {
	at := strings.Index(text, "://") + len("://")
	scheme, rest := text[:at], text[at:]
	tail := rest[len(strings.TrimRight(rest, ".,;:!)]}")):]
	rest = rest[:len(rest)-len(tail)]
	// A password can have any sign in it, so the last @ counts.
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		scheme, rest = scheme+Mark+"@", rest[at+1:]
	}
	place := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		place = rest[:end]
	}
	if strings.HasPrefix(place, Mark[:1]) && !strings.Contains(place, ":") {
		return scheme + rest + tail // It is hidden already.
	}
	name := place
	if end := strings.LastIndex(place, ":"); end >= 0 && !strings.HasSuffix(place, "]") {
		name = place[:end]
	}
	name = strings.Trim(name, "[]")
	ip, err := netip.ParseAddr(name)
	if err == nil && !public(ip) || err != nil && !outside(name, true) {
		return scheme + rest + tail
	}
	if label := h.services(name); label != name && strings.HasPrefix(label, "[") && strings.HasSuffix(label, "]") {
		return scheme + label + tail
	}
	return scheme + Address + tail
}

// kinds of signs in a text that may be random.
const (
	otherSign = iota
	digit
	upper
	lower
)

func kindOf(r rune) int {
	switch {
	case unicode.IsDigit(r):
		return digit
	case unicode.IsUpper(r):
		return upper
	case unicode.IsLower(r):
		return lower
	}
	return otherSign
}

// turns counts how often the kind changes in a text, and says which kinds it has.
func turns(text string) (n int, seen map[int]bool) {
	seen = map[int]bool{}
	last := otherSign
	for _, r := range text {
		k := kindOf(r)
		seen[k] = true
		if k != otherSign && last != otherSign && k != last {
			n++
		}
		if k != otherSign {
			last = k
		}
	}
	return n, seen
}

// mixed reports whether a text looks random. Letters of both sizes and numbers
// change places in it much more often than in words.
func mixed(text string) bool {
	const long = 20
	n, seen := turns(text)
	if !seen[digit] || !seen[upper] && !seen[lower] {
		return false
	}
	plain := !seen[otherSign] && len(text) >= long
	return plain || n*3 >= len(text)
}

// scrambled is mixed for a text whose signs can also join words. Each word in a
// name can start with a big letter, so only what changes inside of one counts.
func scrambled(text string) bool {
	all := 0
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == '-' || r == '_' }) {
		n, _ := turns(part)
		all += n
	}
	_, seen := turns(text)
	return seen[digit] && (seen[upper] || seen[lower]) && all*3 >= len(text)
}

// hideIP hides an address that leads to somebody from the internet.
func hideIP(text string) string {
	// The end of a word can stand before it, as in "source:".
	for from := 0; from >= 0 && from < len(text); {
		if ip, err := netip.ParseAddr(text[from:]); err == nil {
			if public(ip) && strings.ContainsAny(text, "0123456789") {
				return text[:from] + Address
			}
			return text
		}
		next := strings.Index(text[from:], ":")
		if next < 0 {
			break
		}
		from += next + 1
	}
	return text
}

var (
	// shared is what a provider or a private network puts between homes and the internet.
	shared = netip.MustParsePrefix("100.64.0.0/10")
	// special starts with the numbers that no machine has, such as a mask.
	special = netip.MustParsePrefix("240.0.0.0/4")
	nothing = netip.MustParsePrefix("0.0.0.0/8")
)

func public(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !shared.Contains(ip) && !special.Contains(ip) && !nothing.Contains(ip)
}

var (
	// atHome are the ends of names that only a network at home knows.
	atHome = []string{"local", "lan", "home", "internal", "localdomain", "localhost", "arpa", "docker", "intranet", "private", "corp"}
	// wellKnown are places that everybody gets images from.
	wellKnown = []string{"ghcr.io", "docker.io", "lscr.io", "quay.io", "github.com"}
	// domains are the usual ends of names on the internet.
	domains = strings.Fields("com net org io co uk de nl eu fr es ch se fi dk pl cz ru us ca au nz jp cn biz xyz club online cloud dev tv cc ws su pw cx li lt lv gg fm vip")
	// words are such ends too, and also ordinary words in code, as in "log.info".
	words = strings.Fields("info it at in to is no be me am la one link live app site store top space pro")
	// files are the ends of names of files, which can have the number of a line behind them.
	files = strings.Fields("cs go py js ts jsx tsx rb rs java kt cpp hpp php sh pl lua sql json xml yaml yml toml ini conf cfg log txt html css db mkv mp4 avi srt nzb torrent")
)

// Outside reports whether the name of a machine leads to the internet.
func Outside(name string) bool { return !strings.ContainsAny(name, " /:") && outside(name, true) }

// outside reports whether a name leads to the internet. sure means that it is
// the name of a machine, and not some other text with dots.
func outside(name string, sure bool) bool {
	parts := strings.Split(name, ".")
	last := parts[len(parts)-1]
	small := strings.ToLower(last)
	switch {
	case len(parts) < 2 || slices.Contains(atHome, small):
		return false
	case slices.ContainsFunc(wellKnown, func(known string) bool {
		return strings.EqualFold(name, known) || strings.HasSuffix(strings.ToLower(name), "."+known)
	}):
		return false
	case sure:
		return !slices.Contains(files, small)
	}
	return slices.Contains(domains, last) || slices.Contains(words, last) && len(parts) > 2
}
