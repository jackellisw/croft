package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Some apps have no API, only pages with forms. Such a form holds all the settings
// of its page, and a hidden word that keeps other sites from sending it. So Croft
// does what a browser does. It reads the page, changes only the fields that it is
// there for, and sends the rest back as it was.

// SheetForm fills in the form on a page that has all of these fields, and returns
// it as a web form. In fields, true ticks a box and false clears it. A field
// that is null stays out, and the app then leaves that setting alone.
func SheetForm(page, fields []byte) ([]byte, error) {
	var want map[string]any
	if err := json.Unmarshal(fields, &want); err != nil {
		return nil, err
	}
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return nil, errors.New("croft can't read that page")
	}
	for node := range doc.Descendants() {
		if node.DataAtom != atom.Form {
			continue
		}
		form, names := readForm(node)
		if slices.ContainsFunc(keysOf(want), func(name string) bool { return !slices.Contains(names, name) }) {
			continue
		}
		for name, value := range want {
			switch value {
			case nil, false:
				form.Del(name)
			case true:
				form.Set(name, "on")
			default:
				form.Set(name, fmt.Sprint(value))
			}
		}
		return []byte(form.Encode()), nil
	}
	return nil, errors.New("the page has no form with the fields that Croft wants to change")
}

func keysOf(m map[string]any) []string {
	var keys []string
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

// readForm returns what a browser would send, and the names of all the fields. A
// browser leaves out a box without a tick, and every button that nobody pressed.
func readForm(form *html.Node) (url.Values, []string) {
	values, names := url.Values{}, []string{}
	for node := range form.Descendants() {
		name, _ := attr(node, "name")
		if _, off := attr(node, "disabled"); name == "" || off {
			continue
		}
		value, given := attr(node, "value")
		switch node.DataAtom {
		case atom.Input:
			kind, _ := attr(node, "type")
			switch strings.ToLower(kind) {
			case "submit", "button", "image", "reset", "file":
				continue
			case "checkbox", "radio":
				names = append(names, name)
				if _, on := attr(node, "checked"); !on {
					continue
				}
				if !given {
					value = "on"
				}
			}
			names = append(names, name)
			values.Add(name, value)
		case atom.Textarea:
			names = append(names, name)
			values.Add(name, textOf(node))
		case atom.Select:
			names = append(names, name)
			for _, value := range chosen(node) {
				values.Add(name, value)
			}
		}
	}
	return values, names
}

// chosen lists the options of a menu that are picked. Without any, a browser
// shows and sends the first one.
func chosen(menu *html.Node) []string {
	var all, picked []string
	for node := range menu.Descendants() {
		if node.DataAtom != atom.Option {
			continue
		}
		value, ok := attr(node, "value")
		if !ok {
			value = strings.TrimSpace(textOf(node))
		}
		all = append(all, value)
		if _, yes := attr(node, "selected"); yes {
			picked = append(picked, value)
		}
	}
	if _, many := attr(menu, "multiple"); many {
		return picked
	}
	if len(picked) > 0 {
		return picked[len(picked)-1:]
	}
	return all[:min(1, len(all))]
}

func attr(node *html.Node, name string) (string, bool) {
	for _, a := range node.Attr {
		if a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func textOf(node *html.Node) string {
	text := ""
	for inner := range node.Descendants() {
		if inner.Type == html.TextNode {
			text += inner.Data
		}
	}
	return text
}
