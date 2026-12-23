package pack

import (
	"fmt"
	"io/fs"
	"strings"
)

// Moves says how the app moves into a container of its own, out of one that
// holds several apps. An app without it stays where it is.
type Moves struct {
	// Files show which folder has the app's settings. All of them are in it. The
	// first ones that Croft finds count, so together they fit no other app.
	Files []string `yaml:"files"`
	// To is where the app's own image expects that folder.
	To string `yaml:"to"`
	// Version asks the app for its version. A newer one than Croft starts can
	// have settings that the older one doesn't understand.
	Version Value `yaml:"version"`
	// Folders asks the app for the folders that it uses, beside the ones in needs.
	Folders []Used `yaml:"folders"`
	// Joins are the lists of other apps that the app uses.
	Joins []Join `yaml:"joins"`
	// Welcome is for an app that refuses calls to a name it doesn't know.
	Welcome *Welcome `yaml:"welcome"`
}

// A Value is one text in the answer to a call.
type Value struct {
	Call string `yaml:"call"`
	At   string `yaml:"at"`
}

// Used finds folders like a Where. A path that isn't a full one is inside the
// app's settings. Shared means that other apps open what is in the folder.
type Used struct {
	Where  `yaml:",inline"`
	Shared bool `yaml:"shared"`
}

// A Join is a list of entries that each name another app, by Host and Port or by URL.
type Join struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	// Only and Unless pick the entries that are in use, as in a Link. One that isn't
	// can lead to an app that doesn't move.
	Only   []Test `yaml:"only"`
	Unless []Test `yaml:"unless"`
	Name   string `yaml:"name"`
	Host   string `yaml:"host"`
	Port   string `yaml:"port"`
	URL    string `yaml:"url"`
	// Own is where the entry has the address of this app itself.
	Own string `yaml:"own"`
	// Save replaces an entry. Without it, an entry can't lead to an app that moves.
	Save *Save `yaml:"save"`
}

// A Welcome is the list of names that an app answers to. Call lists them at
// Each, and Add saves the whole list, with {names} in its body.
type Welcome struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Add  string `yaml:"add"`
}

func (c *checker) moves() {
	m := c.pack.Moves
	c.require(c.pack.Starts() && c.pack.API != nil && len(c.pack.Checks) > 0, "moves needs an app that Croft can start and check")
	c.require(len(m.Files) > 0, "moves.files is empty")
	for _, file := range m.Files {
		c.require(fs.ValidPath(file) && file != ".", "moves.files: %q must be a path inside the settings folder", file)
	}
	c.require(c.pack.Run != nil && c.inFolders(m.To+"/x"), "moves.to must be a folder in run.folders")
	c.uses("moves.version", m.Version.Call, None)
	c.require(m.Version.At != "", "moves.version: at is missing")
	for i, f := range m.Folders {
		where := fmt.Sprintf("moves.folders[%d]", i)
		c.uses(where, f.Call, None)
		c.require(f.Paths != "", "%s: paths is missing", where)
	}
	for i, j := range m.Joins {
		where := fmt.Sprintf("moves.joins[%d]", i)
		c.uses(where, j.Call, None)
		c.require(j.Each != "" && j.Name != "", "%s needs each and name", where)
		c.require((j.Host == "") == (j.Port == "") && (j.Host == "") != (j.URL == ""), "%s: set host and port, or url", where)
		c.tests(where+".only", j.Only)
		c.tests(where+".unless", j.Unless)
		c.require(j.Own == "" || j.Save != nil, "%s: own needs save", where)
		if j.Save != nil {
			c.uses(where+".save", j.Save.Call, Change)
			c.require(strings.Count(c.pack.Calls[j.Save.Call].Put, "{") == 1, "%s: save needs a put call with one placeholder, which says which entry it is", where)
		}
	}
	if w := m.Welcome; w != nil {
		c.uses("moves.welcome.call", w.Call, None)
		c.uses("moves.welcome.add", w.Add, Change)
		body := c.pack.Calls[w.Add].Body
		filled := false
		for _, value := range body {
			filled = filled || value == AllNames
		}
		c.require(w.Each != "" && c.pack.Calls[w.Add].Post != "" && filled, "moves.welcome needs each, and an add call with {names} in its body")
	}
}

// AllNames is the placeholder for the whole list in a Welcome.
const AllNames = "{names}"
