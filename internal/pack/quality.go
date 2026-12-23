package pack

import (
	"fmt"
	"slices"
	"strings"
)

// Quality is for an app that keeps quality profiles and gives them to other apps.
// Those are the ones that Connect names. See docs/decisions/0049-quality.md.
type Quality struct {
	// Choices are what a person picks from. All of their profiles go to the other
	// apps, and the chosen one is what new films and shows get.
	Choices []QualityChoice `yaml:"choices"`
	// From finds where the app has the profiles from. The calls in Parts can use
	// that entry, as in {found id}.
	From Place `yaml:"from"`
	// Before is a setting that has to be right before another app goes in.
	Before *Setup `yaml:"before"`
	// State lists the other apps, with how far each of Parts is.
	State Place `yaml:"state"`
	// Busy, Failed and Done tell that from what the app says about a part.
	Busy   *Test `yaml:"busy"`
	Failed *Test `yaml:"failed"`
	Done   *Test `yaml:"done"`
	// Parts are what the other apps get. The first one is the profiles.
	Parts []QualityPart `yaml:"parts"`
}

// A QualityChoice is one answer to how good films and shows should be.
type QualityChoice struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	Say  string `yaml:"say"`
	// Size says about how much room a film takes.
	Size string `yaml:"size"`
	// Profile is the name of the profile that it stands for.
	Profile string `yaml:"profile"`
	// Usual is true for the one that a stack gets if nobody picks.
	Usual bool `yaml:"usual"`
}

// A Place is a call and the entries in its answer that count.
type Place struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Only []Test `yaml:"only"`
}

// A Setup is a setting that Must pass. Save changes it, and can have values from
// the answer to Call, as in {answer name}.
type Setup struct {
	Call string `yaml:"call"`
	Must *Test  `yaml:"must"`
	Save string `yaml:"save"`
}

// A QualityPart is one of the things that an app gives another one.
type QualityPart struct {
	// What names it in a sentence.
	What string `yaml:"what"`
	// At is where an entry of State has it, and New tells that nobody has chosen
	// anything for it yet. Croft uses Save only then.
	At  string `yaml:"at"`
	New *Test  `yaml:"new"`
	// Save says what the other app gets, and Sync sends it there.
	Save string `yaml:"save"`
	Sync string `yaml:"sync"`
}

// Profiles says how to see the quality profiles that an app has. Name is what an
// entry is called.
type Profiles struct {
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Name string `yaml:"name"`
	// Waits finds a setting that makes the app wait before it downloads anything.
	Waits *Waits `yaml:"waits"`
}

// Waits finds an entry with Only. Each path in Zero has a time in it, and the app
// doesn't wait if all of them are 0.
type Waits struct {
	Place `yaml:",inline"`
	Zero  []string `yaml:"zero"`
}

// Usual is the choice of a stack in which nobody picked.
func (q Quality) Usual() QualityChoice {
	return q.Choices[slices.IndexFunc(q.Choices, func(c QualityChoice) bool { return c.Usual })] // The loader makes sure of it.
}

// Choice returns the choice with this ID, or the usual one if there is no ID.
func (q Quality) Choice(id string) (QualityChoice, bool) {
	if id == "" {
		return q.Usual(), true
	}
	i := slices.IndexFunc(q.Choices, func(c QualityChoice) bool { return c.ID == id })
	if i < 0 {
		return QualityChoice{}, false
	}
	return q.Choices[i], true
}

// KeepsQuality reports whether p gives quality profiles to other apps, and Croft
// can set that up.
func (p Pack) KeepsQuality() bool { return p.Starts() && p.Quality != nil }

func (c *checker) quality(q *Quality) {
	usual := 0
	var seen []string
	for i, o := range q.Choices {
		where := fmt.Sprintf("quality.choices[%d]", i)
		c.require(idPattern.MatchString(o.ID) && !slices.Contains(seen, o.ID), "%s: id %q must be lowercase words joined by hyphens, and each only once", where, o.ID)
		c.require(o.Name != "" && o.Say != "" && o.Size != "" && o.Profile != "", "%s needs name, say, size and profile", where)
		if seen = append(seen, o.ID); o.Usual {
			usual++
		}
	}
	c.require(usual == 1, "quality.choices: exactly one is usual")
	c.require(c.pack.Claims() && len(c.pack.Connect) > 0, "quality needs a login that Croft makes, and connect, which says which apps get the profiles")
	c.place("quality.from", q.From)
	c.place("quality.state", q.State)
	c.require(q.Busy != nil && q.Failed != nil && q.Done != nil && len(q.Parts) > 0, "quality needs busy, failed, done and parts")
	for name, t := range map[string]*Test{"busy": q.Busy, "failed": q.Failed, "done": q.Done} {
		c.test("quality."+name, t)
	}
	if b := q.Before; b != nil {
		call, ok := c.pack.Calls[b.Call]
		c.require(ok && call.Get != "" && call.Effect == None && b.Must != nil, "quality.before needs a get call without an effect, and must")
		c.test("quality.before.must", b.Must)
		c.form("quality.before.save", b.Save)
	}
	for i, p := range q.Parts {
		where := fmt.Sprintf("quality.parts[%d]", i)
		c.require(p.What != "" && p.At != "" && p.New != nil, "%s needs what, at and new", where)
		c.test(where+".new", p.New)
		c.form(where+".save", p.Save)
		c.form(where+".sync", p.Sync)
	}
}

func (c *checker) place(where string, p Place) {
	c.looks(where+".call", p.Call)
	c.require(p.Each != "", "%s: each is missing", where)
	c.tests(where+".only", p.Only)
}

// form checks a call that saves something.
func (c *checker) form(where, name string) {
	c.uses(where, name, Change)
	c.require(c.pack.Calls[name].Post != "", "%s must be a post call", where)
}

func (c *checker) profiles(p *Profiles) {
	c.looks("profiles.call", p.Call)
	c.require(p.Each != "" && p.Name != "", "profiles needs each and name")
	if w := p.Waits; w != nil {
		c.place("profiles.waits", w.Place)
		c.require(len(w.Zero) > 0 && !slices.ContainsFunc(w.Zero, func(at string) bool { return strings.TrimSpace(at) == "" }), "profiles.waits needs zero, which lists where the times are")
	}
}
