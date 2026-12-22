package change

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// makeFolders makes the folders that aren't there, and gives those to the
// stack's user. It leaves the ones that are there as they are.
func makeFolders(f engine.Folders) error {
	if err := os.MkdirAll(filepath.Dir(f.In), 0o755); err != nil { //nolint:gosec // The apps run as other users.
		return err
	}
	for _, folder := range append([]string{f.In}, f.Paths...) {
		if err := makeFolder(f.In, folder, f.UID, f.GID); err != nil {
			return err
		}
	}
	return nil
}

func makeFolder(in, folder string, uid, gid int) error {
	if folder != in {
		if !strings.HasPrefix(folder, in+"/") {
			return fmt.Errorf("%s isn't inside %s", folder, in)
		}
		if err := makeFolder(in, filepath.Dir(folder), uid, gid); err != nil {
			return err
		}
	}
	err := os.Mkdir(folder, 0o755) //nolint:gosec // The apps run as other users.
	if errors.Is(err, os.ErrExist) {
		info, err := os.Lstat(folder)
		if err == nil && !info.IsDir() {
			err = fmt.Errorf("%s isn't a folder", folder)
		}
		return err
	}
	if err != nil {
		return err
	}
	return os.Lchown(folder, uid, gid)
}

// randomText is a placeholder for a new key, such as "{random 32}".
var randomText = regexp.MustCompile(`\{random (\d+)\}`)

// writeFile writes a new file. It never writes over one.
func writeFile(f engine.File) error {
	mode := os.FileMode(0o644)
	text := f.Text
	if f.Settings {
		mode = 0o600 // It can hold a key.
		text = randomText.ReplaceAllStringFunc(text, func(match string) string {
			n, _ := strconv.Atoi(randomText.FindStringSubmatch(match)[1])
			key := make([]byte, (n+1)/2)
			_, _ = rand.Read(key) // It never fails.
			return hex.EncodeToString(key)[:n]
		})
	}
	file, err := os.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // The plan names the file.
	if errors.Is(err, os.ErrExist) {
		if f.Settings {
			return nil // The app has run before.
		}
		return SameFile(f.Path, f.Text)
	}
	if err != nil {
		return err
	}
	_, err = io.WriteString(file, text)
	return errors.Join(err, file.Chown(f.UID, f.GID), file.Close())
}

// SameFile returns an error if there is a file at path with another text.
func SameFile(path, text string) error {
	there, err := os.ReadFile(path) //nolint:gosec // The plan names the file.
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(there) != text {
		return fmt.Errorf("there is another file at %s already", path)
	}
	return nil
}

// add adds an entry to an app. A new app needs a while before it answers, and
// some test the other app first. So Croft tries until the time is up. It looks
// before each try, so the entry can't end up there twice.
func (c Changer) add(ctx context.Context, step engine.Step) error {
	var last error
	for {
		err := c.addOnce(ctx, step)
		if err == nil {
			return nil
		}
		if last != nil && ctx.Err() != nil {
			return last // It says more than that the time is up.
		}
		last = err
		select {
		case <-ctx.Done():
			return err
		case <-time.After(c.Pause):
		}
	}
}

func (c Changer) addOnce(ctx context.Context, step engine.Step) error {
	e := step.Entry
	ctx, cancel := context.WithTimeout(ctx, settingTime)
	defer cancel()
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	door, err := c.Open(ctx, step.Container)
	if err != nil {
		return err
	}
	key := ""
	if e.KeyOf != "" {
		other, err := c.Open(ctx, e.KeyOf)
		if err != nil {
			return err
		}
		key = other.Key
	}
	body, err := e.Request(key)
	if err != nil {
		return err
	}
	res, err := send(ctx, client, door, http.MethodGet, door.URL+e.List, nil)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered with HTTP status %d", e.App, res.StatusCode)
	}
	var answer any
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&answer); err != nil {
		return fmt.Errorf("croft doesn't understand the answer from %s", e.App)
	}
	if there, err := e.There(answer); err != nil || there {
		return err
	}
	made, err := send(ctx, client, door, http.MethodPost, door.URL+e.Address(), body)
	if err != nil {
		return err
	}
	defer func() { _ = made.Body.Close() }()
	if made.StatusCode < 200 || made.StatusCode > 299 {
		return fmt.Errorf("%s didn't accept it, and answered with HTTP status %d%s", e.App, made.StatusCode, complaint(made.Body, door.Key, door.Value, key))
	}
	return nil
}
