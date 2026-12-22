package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/term"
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
		keys, err := loadKeys(*file)
		if err != nil && (*file == "" || !errors.Is(err, fs.ErrNotExist)) {
			return err
		}
		if keys == nil {
			keys = map[string]string{}
		}
		_, _ = fmt.Fprintf(out, "API key for %s: ", name)
		key, err := readSecret(in)
		_, _ = fmt.Fprintln(out)
		if err != nil {
			return err
		}
		if key == "" {
			return errors.New("no key was given, so nothing changed")
		}
		keys[name] = key
		if *file == "" {
			if *file, err = usualKeysFile(); err != nil {
				return err
			}
		}
		return writeKeys(*file, keys)
	}(); err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft didn't save the key:", err)
		return 2
	}
	_, _ = fmt.Fprintf(out, "Saved in %s. Only you can open that file.\n", *file)
	return 0
}

// These are the names that Docker allows.
var containerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// readSecret reads one line. In a terminal, it doesn't show what is typed.
func readSecret(in *os.File) (string, error) {
	if fd := int(in.Fd()); term.IsTerminal(fd) {
		secret, err := term.ReadPassword(fd)
		return strings.TrimSpace(string(secret)), err
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return strings.TrimSpace(line), err
}

func usualKeysFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "croft", "keys.json"), err
}

// writeKeys replaces the whole file at once, so a crash can't leave half of it.
func writeKeys(file string, keys map[string]string) error {
	data, err := json.MarshalIndent(keys, "", "  ")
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
