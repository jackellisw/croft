package appkey

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jackellisw/croft/internal/helper"
)

const seekCommand = "seek-apps"

// maxEntries is the most that Croft reads of a folder with an app's name. It
// looks there for folders of a second and third one of the app.
const maxEntries = 100

// A Want is an app to look for. Its folder has one of Names, and all of Files in it.
type Want struct {
	ID    string
	Names []string
	Files []string
}

// A Place is a folder with an app's settings, inside the folder that Seek looked in.
type Place struct{ ID, Folder string }

// A search is a folder on this machine, and what to look for in it. As holds
// the names that the folder itself has.
type search struct {
	Root  string
	As    []string
	Wants []Want
}

type sought struct {
	Found []Place
	Whole bool
}

// Seek looks for the settings of apps in a few usual places in the folder
// root. It opens no file. whole is false if there was a place that it couldn't
// look into, so something can be there.
func Seek(ctx context.Context, root string, as []string, wants []Want, timeout time.Duration) (found []Place, whole bool) {
	arg, err := json.Marshal(search{root, as, wants})
	if err != nil {
		return nil, false
	}
	out, err := helper.Ask(ctx, seekCommand, string(arg), timeout)
	var got sought
	if err != nil || json.Unmarshal([]byte(out), &got) != nil {
		return nil, false
	}
	return got.Found, got.Whole
}

func seek(arg string) string {
	var s search
	if json.Unmarshal([]byte(arg), &s) != nil {
		return ""
	}
	answer, _ := json.Marshal(s.run()) // Plain texts never fail.
	return string(answer)
}

func (s search) run() sought {
	if info, err := os.Stat(s.Root); err == nil && !info.IsDir() {
		return sought{Whole: true} // Containers also share single files, and there is nothing in those.
	}
	root, err := os.OpenRoot(s.Root)
	if err != nil {
		return sought{}
	}
	defer func() { _ = root.Close() }()
	got := sought{Whole: true}
	// there reports whether err says that something isn't there. Anything else means that Croft can't tell.
	there := func(err error) bool {
		if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) {
			got.Whole = false
		}
		return err == nil
	}
	var seen []fs.FileInfo
	try := func(w Want, folder string) {
		for _, file := range w.Files {
			info, err := root.Stat(path.Join(folder, file))
			if !there(err) || !info.Mode().IsRegular() {
				return
			}
		}
		info, err := root.Stat(folder)
		if !there(err) || slices.ContainsFunc(seen, func(other fs.FileInfo) bool { return os.SameFile(info, other) }) {
			return // Two names can stand for one folder.
		}
		seen = append(seen, info)
		got.Found = append(got.Found, Place{w.ID, folder})
	}
	for _, w := range s.Wants {
		for _, name := range w.Names {
			if slices.Contains(s.As, name) {
				try(w, ".")
				try(w, "config")
			}
			try(w, name)
			try(w, path.Join("config", name))
			folder, err := root.Open(name)
			if !there(err) {
				continue
			}
			inside, err := folder.ReadDir(maxEntries)
			_ = folder.Close()
			if !errors.Is(err, io.EOF) {
				there(err)
			}
			slices.SortFunc(inside, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
			for _, e := range inside {
				if e.IsDir() {
					try(w, path.Join(name, e.Name()))
				}
			}
		}
	}
	return got
}
