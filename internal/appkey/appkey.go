// Package appkey reads an app's API key from the app's own settings.
package appkey

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"

	"go.yaml.in/yaml/v4"
	_ "modernc.org/sqlite" // It needs no C compiler, so Croft stays one static file.

	"github.com/jackellisw/croft/internal/helper"
	"github.com/jackellisw/croft/internal/pack"
)

// State says how reading a key went.
type State string

// The states Read can report.
const (
	Found State = "found"
	// Missing means there is no such file, or no key in it.
	Missing State = "missing"
	// Denied means Croft isn't allowed to read the file.
	Denied State = "denied"
	// Failed means the file couldn't be read or understood.
	Failed State = "failed"
)

const (
	command   = "read-key"
	separator = "\x00"
	maxFile   = 4 << 20
	maxKey    = 1 << 10
)

// A place is one file and where in it to look. Root is a folder on this
// machine, and File can't lead out of it.
type place struct {
	Root, File string
	Source     pack.KeySource
}

// Read returns the key that source describes, from file in the folder root. It
// uses a second process, because the folder could be on a mount that hangs.
func Read(ctx context.Context, root, file string, source pack.KeySource, timeout time.Duration) (string, State) {
	arg, err := json.Marshal(place{root, file, source})
	if err != nil {
		return "", Failed
	}
	out, err := helper.Ask(ctx, command, string(arg), timeout)
	if err != nil {
		return "", Failed
	}
	state, key, _ := strings.Cut(out, separator)
	return key, State(state)
}

// Commands are the hidden commands this package needs.
var Commands = map[string]helper.Command{command: func(arg string) string {
	var p place
	if err := json.Unmarshal([]byte(arg), &p); err != nil {
		return string(Failed)
	}
	key, err := p.read()
	switch {
	case errors.Is(err, fs.ErrPermission):
		return string(Denied)
	case errors.Is(err, fs.ErrNotExist):
		return string(Missing)
	case err != nil, len(key) > maxKey, strings.ContainsFunc(key, func(r rune) bool { return r < ' ' }):
		return string(Failed)
	case key == "":
		return string(Missing)
	}
	return string(Found) + separator + key
}, seekCommand: seek}

func (p place) read() (string, error) {
	// An app could leave a link here that leads to another file on this machine.
	// Root refuses to follow a link out of the folder.
	f, err := openInRoot(p.Root, p.File)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	if p.Source.Format == "sqlite" {
		text, err := p.fromSQLite(f)
		if err != nil || text == "" || p.Source.Inside == "" {
			return text, err
		}
		return fromJSON([]byte(text), p.Source.Inside)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFile))
	if err != nil {
		return "", err
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	switch p.Source.Format {
	case "xml":
		return fromXML(data, p.Source.At)
	case "json":
		return fromJSON(data, p.Source.At)
	case "yaml":
		return fromYAML(data, p.Source.At)
	case "env":
		return fromEnv(data, p.Source.At), nil
	case "ini":
		return fromINI(data, p.Source.At), nil
	case "text":
		return strings.TrimSpace(string(data)), nil
	default:
		return "", fmt.Errorf("unknown format %q", p.Source.Format)
	}
}

func openInRoot(root, file string) (*os.File, error) {
	f, err := os.OpenInRoot(root, file)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a file")
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// fromXML returns the text of the element at a path such as "Config/ApiKey", or
// of the attribute at one such as "Config/@ApiKey".
func fromXML(data []byte, at string) (string, error) {
	var path []string
	var text strings.Builder
	at, attribute, inTag := strings.Cut(at, "/@")
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		here := strings.Join(path, "/") == at
		switch t := token.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			if !inTag || strings.Join(path, "/") != at {
				continue
			}
			for _, a := range t.Attr {
				if a.Name.Local == attribute {
					return strings.TrimSpace(a.Value), nil
				}
			}
			return "", nil
		case xml.CharData:
			if here {
				text.Write(t)
			}
		case xml.EndElement:
			if here {
				return strings.TrimSpace(text.String()), nil
			}
			path = path[:len(path)-1]
		}
	}
}

// fromJSON returns the text at a path such as "main.apiKey".
func fromJSON(data []byte, at string) (string, error) {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return "", err
	}
	for _, name := range strings.Split(at, ".") {
		object, _ := value.(map[string]any)
		value = object[name]
	}
	text, _ := value.(string)
	return text, nil
}

// fromYAML returns the text at a path such as "auth.apikey", exactly as it is
// in the file. A key such as 1234e5 must not turn into a number. The words of a
// list come with a space between them.
func fromYAML(data []byte, at string) (string, error) {
	var doc map[string]yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return "", err
	}
	name, rest, deeper := strings.Cut(at, ".")
	node := doc[name]
	for deeper {
		name, rest, deeper = strings.Cut(rest, ".")
		var next yaml.Node
		for i := 0; node.Kind == yaml.MappingNode && i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == name {
				next = *node.Content[i+1]
			}
		}
		node = next
	}
	if node.Kind == yaml.SequenceNode {
		var words []string
		for _, one := range node.Content {
			words = append(words, one.Value)
		}
		return strings.Join(words, " "), nil
	}
	if node.Kind != yaml.ScalarNode || node.Tag == "!!null" {
		return "", nil
	}
	return node.Value, nil
}

// fromINI returns the value at a path such as "misc/api_key", which is a
// section and a name. The name can hold a "/" but the section can't.
func fromINI(data []byte, at string) string {
	section, name, _ := strings.Cut(at, "/")
	here := false
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, maxFile)
	for lines.Scan() {
		line := strings.TrimSpace(lines.Text())
		if strings.HasPrefix(line, "[") {
			here = line == "["+section+"]"
			continue
		}
		if left, right, ok := strings.Cut(line, "="); here && ok && strings.TrimSpace(left) == name {
			return strings.Trim(strings.TrimSpace(right), `"`)
		}
	}
	return ""
}

// fromEnv returns the value of a name in a file of NAME=value lines. A name can be
// there twice, and then the last value that isn't empty counts.
func fromEnv(data []byte, name string) string {
	found := ""
	lines := bufio.NewScanner(bytes.NewReader(data))
	lines.Buffer(nil, maxFile)
	for lines.Scan() {
		left, value, ok := strings.Cut(lines.Text(), "=")
		if !ok || left != name {
			continue
		}
		value = strings.TrimSpace(value)
		if n := len(value); n > 1 && value[0] == value[n-1] && (value[0] == '"' || value[0] == '\'') {
			value = strings.TrimSpace(value[1 : n-1])
		}
		if value != "" {
			found = value
		}
	}
	return found
}

// fromSQLite reads one value from a database that its app may have open. It
// must not disturb the app, or leave a file beside the database.
//
// "immutable" makes SQLite take no locks and create no files. The cost is that
// it misses what the app wrote last, if the app keeps that in a second file (a
// "write-ahead log"). There it can stay for as long as the app runs.
//
// While the app runs there is also a third file, which says what is in the
// second. "readonly_shm" reads both and writes to neither. Its lock never keeps
// an app with such a log from writing.
func (p place) fromSQLite(f *os.File) (string, error) {
	const quiet, withLog = "immutable=1", "readonly_shm=1"
	if p.beside("-wal") && p.beside("-shm") {
		if value, err := query(f, withLog, p.Source); err == nil {
			return value, nil
		}
	}
	return query(f, quiet, p.Source)
}

// beside reports whether the database has a file next to it whose name ends in suffix.
func (p place) beside(suffix string) bool {
	f, err := openInRoot(p.Root, p.File+suffix)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

func query(f *os.File, how string, source pack.KeySource) (string, error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:/proc/self/fd/%d?mode=ro&%s", f.Fd(), how))
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	text := "SELECT " + quote(source.At) + " FROM " + quote(source.Table) + " WHERE 1=1"
	var values []any
	for column, value := range source.Where {
		text += " AND " + quote(column) + " = ?"
		values = append(values, value)
	}
	var key sql.NullString
	err = db.QueryRow(text, values...).Scan(&key) //nolint:noctx // This process is killed if it takes too long.
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key.String, err
}

// quote makes a name from a pack safe inside a query.
func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
