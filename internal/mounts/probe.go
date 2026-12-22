package mounts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackellisw/croft/internal/helper"
)

// State is what Probe found at a path.
type State string

// The states Probe can report.
const (
	// Live means the folder opened.
	Live State = "live"
	// Dead means the program behind the mount has gone.
	Dead State = "dead"
	// Stuck means nothing came back in time.
	Stuck State = "stuck"
	// Missing means the path isn't there.
	Missing State = "missing"
	// Denied means Croft isn't allowed to look.
	Denied State = "denied"
	// Failed means something else went wrong.
	Failed State = "failed"
)

// The names of the hidden commands.
const (
	folderCommand = "probe-folder"
	linkCommand   = "probe-link"
	ownerCommand  = "probe-owner"
	spaceCommand  = "probe-space"
	partCommand   = "probe-part"
)

// Probe opens the folder at path and lists at most one name.
func Probe(ctx context.Context, path string, timeout time.Duration) State {
	state, _ := ask(ctx, folderCommand, path, timeout)
	return state
}

// A Link is a symbolic link and where it points.
type Link struct{ Path, Target string }

// FirstLink returns the first link on the way to path, which can be a folder
// above it or path itself. It returns no Link if there is none. It doesn't go
// past the link. The Link means something only if the State is Live.
func FirstLink(ctx context.Context, path string, timeout time.Duration) (Link, State) {
	state, answer := ask(ctx, linkCommand, path, timeout)
	link, target, _ := strings.Cut(answer, separator)
	return Link{link, target}, state
}

// An Owner says who may use a folder.
type Owner struct {
	UID, GID int
	Mode     fs.FileMode
	// Extra is true when the folder has more rules than these, such as an ACL.
	Extra bool
	// Device tells the filesystem that holds the folder from others.
	Device string
}

// OwnerOf looks up who may use the folder at path. The Owner means something
// only if the State is Live.
func OwnerOf(ctx context.Context, path string, timeout time.Duration) (Owner, State) {
	state, answer := ask(ctx, ownerCommand, path, timeout)
	var o Owner
	if state != Live {
		return o, state
	}
	if _, err := fmt.Sscanf(answer, "%d %d %o %t %s", &o.UID, &o.GID, &o.Mode, &o.Extra, &o.Device); err != nil {
		return Owner{}, Failed
	}
	return o, Live
}

// A Space says how much room is left on a filesystem.
type Space struct {
	// Free is what an ordinary user can still write, and Total is the whole size, in bytes.
	Free, Total uint64
	// NoMoreFiles is true when no new file fits, however small. Most
	// filesystems limit how many files they hold.
	NoMoreFiles bool
}

// SpaceOf looks up the room on the filesystem that holds path. It doesn't open
// any file. The Space means something only if the State is Live.
func SpaceOf(ctx context.Context, path string, timeout time.Duration) (Space, State) {
	state, answer := ask(ctx, spaceCommand, path, timeout)
	var s Space
	if state != Live {
		return s, state
	}
	if _, err := fmt.Sscanf(answer, "%d %d %t", &s.Free, &s.Total, &s.NoMoreFiles); err != nil {
		return Space{}, Failed
	}
	return s, Live
}

// A Part is how it went to read a part of a file.
type Part struct {
	// First is how long opening the file and reading the part took.
	First time.Duration
	// Size is how big the whole file is.
	Size int64
}

// ReadPart opens an ordinary file and reads length bytes at offset. This can
// fetch data from a paid provider, so somebody has to ask for it. It returns
// none of the bytes. The Part means something only if the State is Live.
func ReadPart(ctx context.Context, path string, offset, length int64, timeout time.Duration) (Part, State) {
	state, answer := ask(ctx, partCommand, fmt.Sprintf("%d:%d:%s", offset, length, path), timeout)
	var p Part
	if state != Live {
		return p, state
	}
	if _, err := fmt.Sscanf(answer, "%d %d", &p.First, &p.Size); err != nil {
		return Part{}, Failed
	}
	return p, Live
}

// separator can't be part of a path.
const separator = "\x00"

func ask(ctx context.Context, command, path string, timeout time.Duration) (State, string) {
	out, err := helper.Ask(ctx, command, path, timeout)
	switch {
	case errors.Is(err, helper.ErrStuck):
		return Stuck, ""
	case err != nil:
		return Failed, ""
	}
	state, answer, _ := strings.Cut(out, separator)
	return State(state), answer
}

// Commands are the hidden commands this package needs.
var Commands = map[string]helper.Command{
	folderCommand: func(path string) string { return string(look(path)) },
	ownerCommand: func(path string) string {
		o, state := owner(path)
		return fmt.Sprintf("%s%s%d %d %o %t %s", state, separator, o.UID, o.GID, o.Mode, o.Extra, o.Device)
	},
	spaceCommand: func(path string) string {
		s, state := space(path)
		return fmt.Sprintf("%s%s%d %d %t", state, separator, s.Free, s.Total, s.NoMoreFiles)
	},
	partCommand: func(arg string) string {
		p, state := readPart(arg)
		return fmt.Sprintf("%s%s%d %d", state, separator, p.First, p.Size)
	},
	linkCommand: func(path string) string {
		link, state := firstLink(path)
		return strings.Join([]string{string(state), link.Path, link.Target}, separator)
	},
}

func firstLink(path string) (Link, State) {
	path = filepath.Clean(path)
	for i := 1; i <= len(path); i++ {
		if i < len(path) && path[i] != '/' {
			continue
		}
		target, err := os.Readlink(path[:i])
		if errors.Is(err, syscall.EINVAL) {
			continue // It exists, but it isn't a link.
		}
		return Link{path[:i], target}, stateOf(err)
	}
	return Link{}, Live
}

func owner(path string) (Owner, State) {
	info, err := os.Stat(path) //nolint:gosec // Only the owner and mode are returned.
	if err != nil {
		return Owner{}, stateOf(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Owner{}, Failed
	}
	// ENODATA is the kernel's word for "it has none".
	_, err = syscall.Getxattr(path, "system.posix_acl_access", nil)
	extra := !errors.Is(err, syscall.ENODATA) && !errors.Is(err, syscall.ENOTSUP)
	return Owner{UID: int(stat.Uid), GID: int(stat.Gid), Mode: info.Mode().Perm(), Extra: extra, Device: strconv.FormatUint(stat.Dev, 10)}, Live
}

func space(path string) (Space, State) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return Space{}, stateOf(err)
	}
	size := uint64(stat.Bsize) //nolint:gosec // The kernel never gives a negative size.
	// Some filesystems, such as Btrfs, have no limit and say 0 for both.
	return Space{Free: stat.Bavail * size, Total: stat.Blocks * size, NoMoreFiles: stat.Files > 0 && stat.Ffree == 0}, Live
}

func readPart(arg string) (Part, State) {
	fields := strings.SplitN(arg, ":", 3)
	if len(fields) != 3 {
		return Part{}, Failed
	}
	offset, badOffset := strconv.ParseInt(fields[0], 10, 64)
	length, badLength := strconv.ParseInt(fields[1], 10, 32)
	if badOffset != nil || badLength != nil || offset < 0 || length <= 0 {
		return Part{}, Failed
	}
	start := time.Now()
	// Without O_NONBLOCK, opening a pipe would wait for somebody to write.
	f, err := os.OpenFile(fields[2], os.O_RDONLY|syscall.O_NONBLOCK, 0) //nolint:gosec // The media server gave this path. Only a time and a size are returned.
	if err != nil {
		return Part{}, stateOf(err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Part{}, Failed
	}
	if _, err := io.ReadFull(io.NewSectionReader(f, offset, length), make([]byte, length)); err != nil {
		return Part{}, Failed
	}
	return Part{First: time.Since(start), Size: info.Size()}, Live
}

func look(path string) State {
	f, err := os.Open(path) //nolint:gosec // The path comes from Docker's mount list. Only a State is returned.
	if err == nil {
		_, err = f.Readdirnames(1)
		_ = f.Close()
	}
	return stateOf(err)
}

func stateOf(err error) State {
	switch {
	case err == nil, errors.Is(err, io.EOF):
		return Live
	case errors.Is(err, syscall.ENOTCONN):
		return Dead
	case errors.Is(err, fs.ErrNotExist):
		return Missing
	case errors.Is(err, fs.ErrPermission):
		return Denied
	default:
		return Failed
	}
}
