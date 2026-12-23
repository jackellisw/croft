package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/packs"
)

// saveKey asks for an app's API key and keeps it in Croft's own keys file.
func saveKey(args []string, in *os.File, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("key", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	file := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 1 || !containerName.MatchString(flags.Arg(0)) {
		flags.Usage()
		return 2
	}
	name := flags.Arg(0)
	if err := func() error {
		if err := inStack(name); err != nil {
			return err
		}
		keys, err := savedKeys(*file)
		if err != nil {
			return err
		}
		key, err := ask(in, out, "API key for "+name+": ")
		if err != nil {
			return err
		}
		if key == "" {
			return errors.New("no key was given, so nothing changed")
		}
		keys[name] = key
		*file, err = writeKeys(*file, keys)
		return err
	}(); err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft didn't save the key:", err)
		return 2
	}
	_, _ = fmt.Fprintf(out, "Saved in %s. Only you can open that file.\n", *file)
	return 0
}

// savedKeys returns the keys in a file that doesn't have to be there yet.
func savedKeys(file string) (map[string]string, error) {
	keys, err := loadKeys(file)
	if err != nil && (file == "" || !errors.Is(err, fs.ErrNotExist)) {
		return nil, err
	}
	if keys == nil {
		keys = map[string]string{}
	}
	return keys, nil
}

// inStack makes sure that a container is in the stack that Croft looks after.
// If Docker doesn't run, Croft keeps the key for later.
func inStack(container string) error {
	known, err := packs.All()
	if err != nil {
		return err
	}
	client, err := here(known)
	if err != nil {
		return err
	}
	containers, err := client.Containers(context.Background())
	if _, no := errors.AsType[api.Refusal](err); no {
		return err
	}
	if err == nil && !slices.ContainsFunc(containers, func(c docker.Container) bool { return c.Name == container }) {
		return fmt.Errorf("there is no container called %s in the stack that Croft looks after. To see which one that is, run: croft use", container)
	}
	return nil
}

// These are the names that Docker allows.
var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// ask reads one line. In a terminal, it doesn't show what is typed.
func ask(in *os.File, out io.Writer, question string) (string, error) {
	defer func() { _, _ = fmt.Fprintln(out) }()
	if fd := int(in.Fd()); term.IsTerminal(fd) {
		return typeSecret(fd, out, question)
	}
	_, _ = fmt.Fprint(out, question)
	line, err := bufio.NewReader(in).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return strings.TrimSpace(line), err
}

var errStopped = errors.New("you stopped it")

// typeSecret reads a line without showing it. It hides what is typed before it
// asks, because a person can answer at once. Ctrl+C ends the question. Either way,
// the terminal is as it was afterwards.
func typeSecret(fd int, out io.Writer, question string) (_ string, err error) {
	before, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stopped)
	defer func() { err = errors.Join(err, term.Restore(fd, before)) }()
	mode, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return "", err
	}
	mode.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, mode); err != nil {
		return "", err
	}
	_, _ = fmt.Fprint(out, question)
	type line struct {
		text string
		err  error
	}
	typed := make(chan line, 1)
	go func() {
		secret, err := term.ReadPassword(fd)
		typed <- line{strings.TrimSpace(string(secret)), err}
	}()
	select {
	case l := <-typed:
		return l.text, l.err
	case <-stopped:
		return "", errStopped
	}
}

func usualKeysFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "croft", "keys.json"), err
}

// writeKeys replaces the whole file at once, so a crash can't leave half of it.
// With no file named, it uses the usual one. It returns the file it wrote.
func writeKeys(file string, keys map[string]string) (string, error) {
	if file == "" {
		usual, err := usualKeysFile()
		if err != nil {
			return "", err
		}
		file = usual
	}
	return file, writeSettings(file, keys)
}

// writeSettings replaces the whole file at once. Only its owner can open it.
func writeSettings(file string, what any) error {
	data, err := json.MarshalIndent(what, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	draft, err := os.CreateTemp(filepath.Dir(file), ".keys-*") // Only its owner can open it.
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(draft.Name()) }()
	_, err = draft.Write(append(data, '\n'))
	if err := errors.Join(err, draft.Close()); err != nil {
		return err
	}
	return os.Rename(draft.Name(), file)
}

// keepKey saves a key that a person typed on the page, if the app takes it.
func keepKey(ctx context.Context, cfg engine.Config, file, name, key string) error {
	if err := engine.TryKey(ctx, cfg, name, key); err != nil {
		return err
	}
	return addKey(file, name, key)
}

// adding stops two keys from being saved over each other.
var adding sync.Mutex

// addKey keeps one more key in Croft's own file.
func addKey(file, name, key string) error {
	adding.Lock()
	defer adding.Unlock()
	keys, err := savedKeys(file)
	if err != nil {
		return err
	}
	keys[name] = key
	_, err = writeKeys(file, keys)
	return err
}
