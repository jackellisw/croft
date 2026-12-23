package setup

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"path"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Take checks what the user typed or handed over. By an app's ID it is a file,
// such as the one from their VPN provider. The stack then asks for no details
// about that app. By a name such as "login.password" it is part of an account.
// The stack keeps no file and no secret, because a plan must not hold them.
// known are the services whose address the user doesn't have to type.
func (s *Stack) Take(typed map[string]string, known pack.Known) error {
	accounts := map[string]string{}
	maps.Copy(accounts, typed)
	maps.DeleteFunc(accounts, func(name, _ string) bool { return !strings.Contains(name, ".") }) // An app's ID has no dot.
	errs := []error{s.accounts(accounts, known)}
	for id, text := range typed {
		if _, ok := accounts[id]; ok {
			continue
		}
		i := slices.IndexFunc(s.Apps, func(p pack.Pack) bool { return p.ID == id && p.Run.Takes != nil })
		if i < 0 {
			errs = append(errs, fmt.Errorf("croft has no use for a file for %q", id))
			continue
		}
		check := func(t pack.Takes) error {
			if t.Format == pack.Code {
				return checkCode(t, text)
			}
			return checkWireGuard(text)
		}
		if err := check(*s.Apps[i].Run.Takes); err != nil {
			errs = append(errs, fmt.Errorf("croft can't use your %s. %w", s.Apps[i].Run.Takes.File, err))
			continue
		}
		s.typed = append(s.typed, id)
	}
	slices.Sort(s.typed)
	s.join(nil)
	return errors.Join(errs...)
}

// checkWireGuard makes sure that a file says what a WireGuard client needs. An
// error never repeats what is in the file. The format is in
// https://man7.org/linux/man-pages/man8/wg.8.html, under "CONFIGURATION FILE FORMAT".
func checkWireGuard(text string) error {
	found, section := map[string]string{}, ""
	peers := 0
	for line := range strings.Lines(text) {
		line, _, _ = strings.Cut(line, "#")
		line = strings.ToLower(strings.TrimSpace(line))
		if strings.HasPrefix(line, "[") {
			if section = strings.Trim(line, "[]"); section == "peer" {
				peers++
			}
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		found[section+"."+strings.TrimSpace(name)] = strings.TrimSpace(value)
	}
	var missing []string
	for _, name := range []string{"Interface.PrivateKey", "Interface.Address", "Peer.PublicKey", "Peer.Endpoint"} {
		if found[strings.ToLower(name)] == "" {
			missing = append(missing, name[strings.Index(name, ".")+1:])
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("a WireGuard file has a line for %s, and this one doesn't", strings.Join(missing, ", "))
	}
	if peers > 1 {
		return errors.New("it names more than one server. Download one for a single server")
	}
	if _, err := netip.ParseAddrPort(found["peer.endpoint"]); err != nil {
		return errors.New("its Endpoint must be an IP address and a port, such as 203.0.113.7:51820. Your VPN's website may offer a file with an IP address")
	}
	return nil
}

// Handed returns what the user typed, with each file by the container that it is for.
func (s Stack) Handed(typed map[string]string) map[string]string {
	handed := map[string]string{}
	for name, text := range typed {
		if i := slices.IndexFunc(s.Apps, func(p pack.Pack) bool { return p.ID == name }); i >= 0 {
			name = s.container(s.Apps[i])
		}
		handed[name] = text
	}
	return handed
}

func (s Stack) takes(p pack.Pack) bool { return slices.Contains(s.typed, p.ID) }

// typedFiles writes what the user typed for an app, and the variables that go with it.
func (s Stack) typedFiles(p pack.Pack, now Now, do func(engine.Step)) error {
	if !s.takes(p) {
		return nil
	}
	if p.TakesCode() {
		return s.typedFile(p, now, do)
	}
	details, text := s.detailsFile(p), ""
	for _, name := range slices.Sorted(maps.Keys(p.Run.Takes.Env)) {
		text += name + "=" + p.Run.Takes.Env[name] + "\n"
	}
	if there, err := now.Read(details); err != nil {
		return err
	} else if there != nil && string(there) != text {
		return fmt.Errorf("there is a file at %s already, with other details for %s. Croft doesn't write over it. Move it away first", details, p.Name)
	}
	if _, err := now.Read(s.onMachine(p, p.Run.Takes.Path)); err != nil {
		return err
	}
	do(engine.Step{Do: engine.WriteFile, Container: s.container(p), File: &engine.File{Path: details, Text: text, UID: s.UID, GID: s.GID, Settings: true}})
	return s.typedFile(p, now, do)
}

func (s Stack) typedFile(p pack.Pack, now Now, do func(engine.Step)) error {
	file := s.onMachine(p, p.Run.Takes.Path)
	there, err := now.Read(file)
	if err != nil {
		return err
	}
	do(engine.Step{Do: engine.WriteFile, Container: s.container(p), File: &engine.File{
		Path: file, Typed: p.Run.Takes.File, Over: there != nil, UID: s.UID, GID: s.GID, Settings: true,
	}})
	return nil
}

// typedFolder is the folder for what the user typed for p, or nothing.
func (s Stack) typedFolder(p pack.Pack) []string {
	if !s.takes(p) {
		return nil
	}
	return []string{path.Dir(s.onMachine(p, p.Run.Takes.Path))}
}
