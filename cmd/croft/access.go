package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/door"
)

// newDoor connects the door to this machine.
func newDoor(port int, guesses *approval.Guesses) (*door.Door, error) {
	password, err := passwordFile()
	if err != nil {
		return nil, err
	}
	return &door.Door{
		Load: loadAccess, Save: saveAccess, Password: password, Guesses: guesses,
		Name: serverName(), Port: port, Home: door.Home, Now: time.Now,
	}, nil
}

// elsewhere is the line about other devices, for the terminal that runs Croft.
func elsewhere(d *door.Door) string {
	access, err := d.Access()
	switch {
	case err != nil:
		return fmt.Sprintf("Other devices can't open it: %v.\n", err)
	case !access.On:
		return ""
	case access.Address == "":
		return "Other devices can't open it. " + access.Problem + "\n"
	}
	return "On other devices at home: " + access.Address + "\n"
}

func accessFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "croft", "access.json"), err
}

func loadAccess() (door.Setting, error) {
	file, err := accessFile()
	if err != nil {
		return door.Setting{}, err
	}
	text, err := os.ReadFile(file) //nolint:gosec // Croft chose this file.
	if errors.Is(err, os.ErrNotExist) {
		return door.Setting{}, nil // Nobody has turned it on.
	}
	if err != nil {
		return door.Setting{}, err
	}
	var s door.Setting
	if err := json.Unmarshal(text, &s); err != nil {
		return door.Setting{}, fmt.Errorf("croft doesn't understand %s. Delete it, then turn access on again", file)
	}
	return s, nil
}

func saveAccess(s door.Setting) error {
	file, err := accessFile()
	if err != nil {
		return err
	}
	return writeSettings(file, s)
}

// hostName matches the names that Croft can answer to.
var hostName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// setAccess lets other devices at home open the page, or stops that. A server
// often has no screen, so the page alone can't be the only way.
func setAccess(args []string, in *os.File, out, errOut io.Writer) int {
	var names []string
	on := len(args) > 0 && args[0] == "on"
	if on {
		names = args[1:] //nolint:gosec // There is one, or this wouldn't be on.
	} else if !slices.Equal(args, []string{"off"}) {
		_, _ = fmt.Fprint(errOut, usage)
		return 2
	}
	if err := func() error {
		for i, name := range names {
			names[i] = strings.ToLower(name)
			if _, err := netip.ParseAddr(name); err == nil || !hostName.MatchString(names[i]) {
				return fmt.Errorf("%q isn't a name that a device can have", name)
			}
		}
		if on {
			if err := askForAccess(in, out); err != nil {
				return err
			}
		}
		s, err := loadAccess()
		if err != nil && on {
			return err
		}
		if len(names) > 0 {
			s.Names = names
		}
		return saveAccess(s.Switch(on))
	}(); err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft didn't change who can open it: %v.\n", err)
		return 2
	}
	if !on {
		_, _ = fmt.Fprintln(out, "Only this server can open Croft.")
		return 0
	}
	_, _ = fmt.Fprintln(out, "Phones and laptops at home can open Croft while croft serve runs. Everybody has to sign in, also on this server.\n"+
		"The connection isn't encrypted, so somebody on your home network could read the password.")
	return 0
}

func askForAccess(in *os.File, out io.Writer) error {
	if !term.IsTerminal(int(in.Fd())) {
		return errors.New("a person has to type the password. Run the command in a terminal")
	}
	file, err := passwordFile()
	if err != nil {
		return err
	}
	set, err := approval.Exists(file)
	if err != nil {
		return err
	}
	if !set {
		return approval.ErrNoPassword
	}
	password, err := ask(in, out, "Croft password: ")
	if err != nil {
		return err
	}
	return approval.Check(file, password)
}
