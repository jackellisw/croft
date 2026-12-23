package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// The pages of an app built with SvelteKit have calls of their own. A page's data
// is at its address and this. Its values refer to each other by number, as
// https://github.com/sveltejs/devalue writes them.
const pageData = "/__data.json"

// deepest is how far values can go inside each other.
const deepest = 100

// PagePath is where the data of a page is.
func PagePath(path string) string { return strings.TrimSuffix(path, "/") + pageData }

// PageForm turns a JSON object into a form as a page sends it. A box that isn't
// ticked is left out, and a list goes in as JSON.
func PageForm(body []byte) ([]byte, error) {
	form := url.Values{}
	if len(body) == 0 {
		return nil, nil
	}
	fields, err := decode(body)
	if err != nil {
		return nil, err
	}
	object, ok := fields.(map[string]any)
	if !ok {
		return nil, errors.New("a form needs names")
	}
	for name, value := range object {
		switch v := value.(type) {
		case nil:
			form.Set(name, "")
		case bool:
			if v {
				form.Set(name, "on")
			}
		case []any, map[string]any:
			text, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			form.Set(name, string(text))
		default:
			form.Set(name, fmt.Sprint(v))
		}
	}
	return []byte(form.Encode()), nil
}

// decode reads JSON, and keeps a large number as it is.
func decode(data []byte) (value any, err error) {
	numbers := json.NewDecoder(strings.NewReader(string(data)))
	numbers.UseNumber()
	err = numbers.Decode(&value)
	return value, err
}

// PageAnswer reads what an app says to a call of a page. The app answers most of
// them with the HTTP status 200, and says how it went inside.
func PageAnswer(answer []byte) (status int, said any, err error) {
	doc, err := decode(answer)
	if err != nil {
		return 0, nil, errNotUnderstood
	}
	about, _ := doc.(map[string]any)
	switch about["type"] {
	case "data":
		nodes, _ := about["nodes"].([]any)
		said, err = pageNodes(nodes)
		return http.StatusOK, said, err
	case "redirect": // This is how a form says that it worked.
		return http.StatusOK, nil, nil
	case "success", "failure":
		if status = http.StatusOK; about["type"] == "failure" {
			status = http.StatusBadRequest
		}
		if number, ok := about["status"].(json.Number); ok {
			if n, err := number.Int64(); err == nil && n >= 100 && n <= 599 && (n >= 400) == (about["type"] == "failure") {
				status = int(n)
			}
		}
		text, _ := about["data"].(string)
		if text == "" {
			return status, nil, nil
		}
		values, err := decode([]byte(text))
		if err != nil {
			return status, nil, errNotUnderstood
		}
		said, err = unflatten(values)
		return status, said, err
	default:
		return 0, nil, errNotUnderstood
	}
}

// pageNodes puts the data of a page and of what is around it together.
func pageNodes(nodes []any) (any, error) {
	all := map[string]any{}
	for _, node := range nodes {
		n, _ := node.(map[string]any)
		if n["type"] != "data" {
			continue
		}
		value, err := unflatten(n["data"])
		if err != nil {
			return nil, err
		}
		object, _ := value.(map[string]any)
		for name, v := range object {
			all[name] = v
		}
	}
	if len(all) == 0 {
		return nil, errNotUnderstood
	}
	return all, nil
}

// unflatten puts values that refer to each other by number together. The first
// one holds the others. Croft has no use for the rare kinds, such as a date, and
// leaves them empty.
func unflatten(flat any) (any, error) {
	values, _ := flat.([]any)
	if len(values) == 0 {
		return nil, errNotUnderstood
	}
	made, open := map[int64]any{}, map[int64]bool{}
	var build func(ref any) (any, error)
	build = func(ref any) (any, error) {
		number, _ := ref.(json.Number)
		at, err := number.Int64()
		if err == nil && at < 0 {
			return nil, nil // Such as a value that isn't set.
		}
		if err != nil || at >= int64(len(values)) || open[at] || len(open) > deepest {
			return nil, errNotUnderstood // A value inside itself would never end.
		}
		if value, ok := made[at]; ok {
			return value, nil
		}
		open[at] = true
		defer delete(open, at)
		switch v := values[at].(type) {
		case map[string]any:
			object := make(map[string]any, len(v))
			for name, inner := range v {
				if object[name], err = build(inner); err != nil {
					return nil, err
				}
			}
			made[at] = object
		case []any:
			list := make([]any, 0, len(v))
			if len(v) > 0 {
				if _, special := v[0].(string); special {
					break
				}
			}
			for _, inner := range v {
				value, err := build(inner)
				if err != nil {
					return nil, err
				}
				list = append(list, value)
			}
			made[at] = list
		default:
			made[at] = v
		}
		return made[at], nil
	}
	return build(json.Number("0"))
}
