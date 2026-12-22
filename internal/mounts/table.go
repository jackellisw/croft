// Package mounts looks at mounts without getting stuck on one that has died.
package mounts

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

// An Entry is one mounted filesystem.
type Entry struct {
	// Path is where it is mounted.
	Path string
	// Type is the filesystem, such as "ext4" or "fuse.sshfs".
	Type string
}

// FUSE reports whether a program provides the filesystem.
func (e Entry) FUSE() bool {
	return e.Type == "fuse" || strings.HasPrefix(e.Type, "fuse.")
}

// Host returns this machine's mount table.
func Host() ([]Entry, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return Parse(f)
}

// unescape undoes the escapes the kernel uses in mount paths.
var unescape = strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)

// Parse reads a table in the format of /proc/<pid>/mountinfo.
func Parse(r io.Reader) ([]Entry, error) {
	var entries []Entry
	lines := bufio.NewScanner(r)
	for lines.Scan() {
		// 36 35 98:0 /root /mount/point rw,noatime shared:1 - ext3 /dev/sda rw
		before, after, ok := strings.Cut(lines.Text(), " - ")
		left, right := strings.Fields(before), strings.Fields(after)
		if !ok || len(left) < 6 || len(right) < 1 {
			return nil, fmt.Errorf("can't read mount table line %q", lines.Text())
		}
		entries = append(entries, Entry{Path: unescape.Replace(left[4]), Type: right[0]})
	}
	return entries, lines.Err()
}
