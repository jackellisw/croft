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
}}

func (p place) read() (string, error) {
	// An app could leave a link here that leads to another file on this machine.
	// Root refuses to follow a link out of the folder.
	f, err := openInRoot(p.Root, p.File)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	if p.Source.Format == "sqlite" {
		return fromSQLite(f, p.Source)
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
	case "ini":
		return fromINI(data, p.Source.At), nil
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

// fromXML returns the text of the element at a path such as "Config/ApiKey".
func fromXML(data []byte, at string) (string, error) {
	var path []string
	var text strings.Builder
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

// fromSQLite reads one value from a database that its app may have open.
//
// "immutable" makes SQLite take no locks and create no files beside the
// database, so reading can't disturb the app. The cost is that a value the app
// wrote a moment ago can be missing.
func fromSQLite(f *os.File, source pack.KeySource) (string, error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:/proc/self/fd/%d?mode=ro&immutable=1", f.Fd()))
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	query := "SELECT " + quote(source.At) + " FROM " + quote(source.Table) + " WHERE 1=1"
	var values []any
	for column, value := range source.Where {
		query += " AND " + quote(column) + " = ?"
		values = append(values, value)
	}
	var key sql.NullString
	err = db.QueryRow(query, values...).Scan(&key) //nolint:noctx // This process is killed if it takes too long.
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return key.String, err
}

// quote makes a name from a pack safe inside a query.
func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }
