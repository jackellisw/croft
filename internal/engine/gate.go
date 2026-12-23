package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// OpenUp lets other devices at home open the apps that ask for a login. Until
// then, the Compose file keeps them on this machine. See docs/decisions/0047-one-login.md.
const OpenUp Action = "open up"

// An Opening is the Compose file to change, and the apps that it is about.
type Opening struct {
	Path  string `json:"path"`
	UID   int    `json:"uid"`
	GID   int    `json:"gid"`
	Gates []Gate `json:"gates"`
}

// A Gate is an app that other devices can open once it is sure to have a login.
type Gate struct {
	App       string `json:"app"`
	Container string `json:"container"`
	// Ports are its ports in the Compose file, such as "7878:7878".
	Ports []string `json:"ports"`
	// Has finds the login in the app. Without a List, the app doesn't say, and
	// Croft has to have made the login in the same plan.
	Has Entry `json:"has"`
	// Try is a call that Croft makes without a key. An app with a login refuses
	// it, or sends the caller to the page at To.
	Try string `json:"try"`
	To  string `json:"to,omitempty"`
}

// Refuses reports whether an answer to Try gives a stranger nothing.
func (g Gate) Refuses(res *http.Response) bool {
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return true
	case g.To == "" || res.StatusCode < 300 || res.StatusCode > 399:
		return false
	}
	to, err := url.Parse(res.Header.Get("Location"))
	return err == nil && strings.HasSuffix(to.Path, g.To)
}

// Ports are those of all the apps.
func (o Opening) Ports() []string {
	var list []string
	for _, g := range o.Gates {
		list = append(list, g.Ports...)
	}
	return list
}

func (o Opening) say() string {
	var apps []string
	for _, g := range o.Gates {
		apps = append(apps, g.App)
	}
	if len(apps) == 1 {
		return "Let your other devices at home open " + apps[0] + ", if it asks for a login."
	}
	return "Let your other devices at home open " + Names(apps) + ". Croft leaves out any that doesn't ask for a login."
}

// Names writes names as they are in a sentence.
func Names(names []string) string {
	last := len(names) - 1
	if last < 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

func (o Opening) command() string {
	var lines []string
	for _, g := range o.Gates {
		lines = append(lines, "GET "+g.Try+" to container "+g.Container+", without a key. If it refuses, in "+o.Path+":")
		for _, port := range g.Ports {
			lines = append(lines, "  - "+strings.TrimSpace(shut(port)), "  + "+strings.TrimSpace(opened(port)))
		}
	}
	return strings.Join(lines, "\n   ")
}

// OnlyHere starts a port in a Compose file that only this machine can open.
const OnlyHere = "127.0.0.1:"

func shut(port string) string   { return fmt.Sprintf("- %q\n", OnlyHere+port) }
func opened(port string) string { return fmt.Sprintf("- %q\n", port) }

// sealing starts the last line of a file that Croft wrote. It holds a checksum of the rest.
const sealing = "# Croft checks with this that it wrote the file: "

// Seal adds that line to a text.
func Seal(text []byte) []byte {
	sum := sha256.Sum256(text)
	return append(text, sealing+hex.EncodeToString(sum[:])+"\n"...)
}

// Sealed reports whether Croft wrote the file, and nobody has changed it since.
func Sealed(file []byte) bool {
	at := strings.LastIndex(string(file), sealing)
	return at >= 0 && string(Seal(slices.Clone(file[:at]))) == string(file)
}

// Unsealed is a file that Croft wrote, without that line.
func Unsealed(file string) string { return file[:strings.LastIndex(file, sealing)] }

// Opened returns the Compose file with these ports open to other devices, and Shut
// with these ports only on this machine. A file that somebody changed stays as it is.
func Opened(file string, ports []string) string { return turn(file, ports, shut, opened) }

// Shut is the opposite of Opened.
func Shut(file string, ports []string) string { return turn(file, ports, opened, shut) }

func turn(file string, ports []string, from, to func(string) string) string {
	if len(ports) == 0 || !Sealed([]byte(file)) {
		return file
	}
	text := Unsealed(file)
	for _, port := range ports {
		text = strings.Replace(text, from(port), to(port), 1)
	}
	return string(Seal([]byte(text)))
}

// Has reports whether a file still holds this text. OpenUp may have opened some
// of File's ports, and that is no change by somebody else.
func (f File) Has(now, text string) bool {
	return now == text || len(f.Ports) > 0 && Shut(now, f.Ports) == Shut(text, f.Ports)
}
