package engine

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// lookup finds a value in decoded JSON. at is a path such as
// fields[name=host].value, which takes the item in fields whose name is host.
func lookup(value any, at string) (any, bool) {
	if at == "." {
		return value, true
	}
	for _, step := range strings.Split(at, ".") {
		name, filter, filtered := strings.Cut(strings.TrimSuffix(step, "]"), "[")
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = object[name]; !ok {
			return nil, false
		}
		if filtered {
			if value, ok = pick(value, filter); !ok {
				return nil, false
			}
		}
	}
	return value, true
}

// pick finds the first item in a list that matches a filter such as "name=host".
func pick(value any, filter string) (any, bool) {
	field, want, _ := strings.Cut(filter, "=")
	items, _ := value.([]any)
	for _, item := range items {
		if object, ok := item.(map[string]any); ok && fmt.Sprint(object[field]) == want {
			return item, true
		}
	}
	return nil, false
}

// list finds a list. A path that ends in ".*" means every object inside the one
// there, in the order of their names, for settings that have no list.
func list(value any, at string) ([]any, bool) {
	if parent, all := strings.CutSuffix(at, ".*"); all {
		found, _ := lookup(value, parent)
		object, ok := found.(map[string]any)
		var items []any
		for _, name := range slices.Sorted(maps.Keys(object)) {
			if one, isObject := object[name].(map[string]any); isObject {
				items = append(items, one)
			}
		}
		return items, ok
	}
	found, ok := lookup(value, at)
	if !ok {
		return nil, false
	}
	items, ok := found.([]any)
	return items, ok
}

// texts returns the text at a path, which can hold one value or a list of them.
// It goes through each list on the way.
func texts(value any, at string) ([]string, bool) {
	step, rest, deeper := strings.Cut(at, ".")
	if at == "." {
		step, deeper = at, false
	}
	found, ok := lookup(value, step)
	if !ok || found == nil {
		return nil, false
	}
	items, many := found.([]any)
	if !many {
		items = []any{found}
	}
	var all []string
	for _, item := range items {
		if !deeper {
			all = append(all, fmt.Sprint(item))
			continue
		}
		more, ok := texts(item, rest)
		if !ok {
			return nil, false
		}
		all = append(all, more...)
	}
	return all, true
}

// every returns all the texts at a path of names. It goes through each list on the way.
func every(value any, at string) []string {
	if items, ok := value.([]any); ok {
		var all []string
		for _, item := range items {
			all = append(all, every(item, at)...)
		}
		return all
	}
	if at == "" {
		if value == nil || value == "" {
			return nil
		}
		return []string{fmt.Sprint(value)}
	}
	name, rest, _ := strings.Cut(at, ".")
	object, _ := value.(map[string]any)
	return every(object[name], rest)
}

// first returns the first text that every finds, or "".
func first(value any, at string) string {
	if found := every(value, at); len(found) > 0 {
		return found[0]
	}
	return ""
}

// textAt is first for a path that a pack can leave out.
func textAt(value any, at string) string {
	if at == "" {
		return ""
	}
	return first(value, at)
}

// placeholder never has a quote in it, so that a file can have {"on": true}.
var placeholder = regexp.MustCompile(`\{([^{}"]+)\}`)

// fill puts values from item into a sentence.
func fill(sentence string, item any) string {
	return placeholder.ReplaceAllStringFunc(sentence, func(match string) string {
		value, ok := lookup(item, match[1:len(match)-1])
		if !ok {
			return "unknown"
		}
		if items, ok := value.([]any); ok {
			value = strings.Join(every(items, ""), ", ")
		}
		return clean(value)
	})
}

// maxText is the most that a report quotes in one place.
const maxText = 300

const hidden = "[hidden]"

// secret finds a login inside an address that an app quotes in a message.
var (
	secret   = regexp.MustCompile(`(?i)([a-z_-]*(?:api_?key|token|passw(?:or)?d|secret|username))=[^&\s\]"'<>]+`)
	userinfo = regexp.MustCompile(`://[^/\s@]+@`)
)

// clean makes text from an app safe to print. Titles and messages can hold
// anything, including codes that rewrite the terminal.
func clean(value any) string {
	text := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, fmt.Sprint(value))
	return userinfo.ReplaceAllString(secret.ReplaceAllString(text, "$1="+hidden), "://"+hidden+"@")
}

// shorten cuts a text that is too long. It must come after the keys are
// hidden, because half a key would no longer look like one.
func shorten(text string) string {
	if runes := []rune(text); len(runes) > maxText {
		return string(runes[:maxText]) + "…"
	}
	return text
}
