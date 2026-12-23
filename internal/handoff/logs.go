package handoff

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	// stamp is the time that Docker puts in front of a line, to the second.
	stamp = regexp.MustCompile(`^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d)(?:\.\d+)?(Z|[+-]\d\d:\d\d) ?`)
	digit = regexp.MustCompile(`\d+`)
	// trouble is in the lines that are most likely to say what is wrong.
	trouble = regexp.MustCompile(`(?i)error|\berr\b|warn|fail|fatal|panic|exception|critical|refused|denied|time[d-]?[ -]?out|unable|cannot|can't|could ?n[o']t|unauthori[sz]ed|forbidden|not found|no such|no space|unhealthy|killed|invalid|unreachable|\b(?:401|403|50[0-4])\b`)
)

// A logged line can stand for several that differ only in their numbers.
type logged struct {
	text  string
	like  int
	place int
}

// useful picks the lines of a log that help most: the last ones that name
// trouble, and then the last ones of any kind. They stay in order.
func useful(lines []string, most int) []string {
	var all []logged
	seen := map[string]int{}
	for i, line := range slices.Backward(lines) {
		line = stamp.ReplaceAllString(line, "$1$2 ")
		words := strings.TrimSpace(stamp.ReplaceAllString(line, ""))
		if words == "" {
			continue
		}
		key := digit.ReplaceAllString(words, "0")
		if at, ok := seen[key]; ok {
			all[at].like++
			continue
		}
		seen[key] = len(all)
		all = append(all, logged{text: line, place: i})
	}
	bad := func(l logged) bool { return trouble.MatchString(l.text) }
	var picked []logged
	for _, l := range all {
		if bad(l) && len(picked) < (2*most+2)/3 {
			picked = append(picked, l)
		}
	}
	for _, l := range all {
		if len(picked) < most && !slices.Contains(picked, l) {
			picked = append(picked, l)
		}
	}
	slices.SortFunc(picked, func(a, b logged) int { return a.place - b.place })
	var shown []string
	for _, l := range picked {
		if l.like > 0 {
			l.text = fmt.Sprintf("(%d times, this is the last) %s", l.like+1, l.text)
		}
		shown = append(shown, l.text)
	}
	return shown
}
