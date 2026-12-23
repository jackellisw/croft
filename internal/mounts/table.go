// Package mounts looks at mounts without getting stuck on one that has died.
package mounts

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
)

// An Entry is one mounted filesystem.
type Entry struct {
	// Path is where it is mounted.
	Path string
	// Type is the filesystem, such as "ext4" or "fuse.sshfs".
	Type string
	// Device tells one mounted filesystem from another. It is the same in every
	// container that sees it.
	Device string
	// Pool is the ZFS pool that holds it. Everything in a pool shares its room.
	Pool string
}

// FUSE reports whether a program provides the filesystem.
func (e Entry) FUSE() bool {
	return e.Type == "fuse" || strings.HasPrefix(e.Type, "fuse.")
}

// Far reports whether the files are somewhere else, so that a look at them can
// take long or cost something.
func (e Entry) Far() bool {
	return e.FUSE() || slices.Contains([]string{"nfs", "nfs4", "cifs", "smb3", "smbfs", "9p", "afs", "ceph", "glusterfs", "davfs"}, e.Type)
}

// Host returns this machine's mount table.
func Host() ([]Entry, error) { return of("self") }

// Of returns the mount table that the process pid sees.
func Of(pid int) ([]Entry, error) { return of(strconv.Itoa(pid)) }

// SameUsers reports whether user numbers mean the same to the process pid as
// they do on this machine. Docker can shift them, for example when it runs
// without root.
func SameUsers(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/uid_map") //nolint:gosec // It is a number.
	return err == nil && slices.Equal(strings.Fields(string(data)), []string{"0", "0", "4294967295"})
}

func of(process string) ([]Entry, error) {
	f, err := os.Open("/proc/" + process + "/mountinfo") //nolint:gosec // The process is "self" or a number.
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
		e := Entry{Path: unescape.Replace(left[4]), Type: right[0], Device: left[2]}
		if e.Type == "zfs" && len(right) > 1 {
			e.Pool, _, _ = strings.Cut(unescape.Replace(right[1]), "/")
		}
		entries = append(entries, e)
	}
	return entries, lines.Err()
}
