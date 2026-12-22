package pack

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// A Pace is how much of the server the apps may use to make films start, skip
// and arrive fast.
type Pace string

// The paces.
const (
	Fastest  Pace = "fastest"
	Balanced Pace = "balanced"
	Light    Pace = "light"
)

// Paces lists them, with the fastest first.
var Paces = []Pace{Fastest, Balanced, Light}

// A Dial is a value in an app's own settings.
type Dial struct {
	// Call lists the settings. At is where the value is in its answer, or in each
	// of the entries at Each. A pick in Only leaves out the others.
	Call string `yaml:"call"`
	Each string `yaml:"each"`
	Only []Test `yaml:"only"`
	At   string `yaml:"at"`
	// Which tells an entry from the others, and Title names it for people.
	Which string `yaml:"which"`
	Title string `yaml:"title"`
	// Save is the call that changes the value. Its body can have {value}, and
	// values from the answer with the new value in it, such as {answer revision}
	// and {entry id}.
	Save string `yaml:"save"`
	// Locked is where the answer lists settings that the app doesn't let anybody change.
	Locked string `yaml:"locked"`
}

// A SpeedSetting is one thing that decides how fast films start, skip or
// arrive. A pack has one only if the app's documents or source confirm it.
type SpeedSetting struct {
	Dial `yaml:",inline"`
	// ID is for {speed.<id>} in a file or a variable of a new app.
	ID string `yaml:"id"`
	// Name is what the plan calls it, and Row what the page does. Several
	// settings can share a row.
	Name string `yaml:"name"`
	Row  string `yaml:"row"`
	// Values has the value for each pace, and Words says some values in plain words.
	Values map[Pace]any      `yaml:"values"`
	Words  map[string]string `yaml:"words"`
	// Option is where the value is in the container's own command, in place of Call.
	Option string `yaml:"option"`
	// ByHand tells the person how to change it, if Croft can't.
	ByHand string `yaml:"by_hand"`
	// Restart means that the app takes the new value only when it starts.
	Restart bool `yaml:"restart"`
	// Quiet leaves out a setting that is as the pace wants it.
	Quiet bool `yaml:"quiet"`
	// Usual is the value in a new app. With it, Croft also sets this in a new stack.
	Usual any `yaml:"usual"`
}

// On is the row that the setting belongs to.
func (s SpeedSetting) On() string {
	return cmp.Or(s.Row, strings.ToUpper(s.Name[:1])+s.Name[1:])
}

// Word says a value the way that people do.
func (s SpeedSetting) Word(value any) string {
	text := "none"
	if value != nil {
		text = fmt.Sprint(value)
	}
	return cmp.Or(s.Words[text], text)
}

// ProviderUse says how many connections the app may open to each of its usenet
// providers. Host is where an entry has the address of the provider.
type ProviderUse struct {
	Dial `yaml:",inline"`
	Host string `yaml:"host"`
}

func (c *checker) dial(where string, d Dial) {
	c.looks(where+".call", d.Call)
	c.require(d.At != "", "%s: at is missing", where)
	c.require((d.Each == "") == (d.Which == "") && (d.Each == "") == (d.Title == ""), "%s: each, which and title go together", where)
	c.require(len(d.Only) == 0 || d.Each != "", "%s: only needs each", where)
	c.tests(where+".only", d.Only)
	if d.Save == "" {
		return
	}
	c.uses(where+".save", d.Save, Change)
	call := c.pack.Calls[d.Save]
	c.require(call.Post+call.Patch != "" && !strings.Contains(call.Post+call.Patch, "{"), "%s: save needs a post or patch call without placeholders in its path", where)
}

func (c *checker) speed() {
	seen := map[string]bool{}
	for i, s := range c.pack.Speed {
		where := fmt.Sprintf("speed[%d]", i)
		c.require(idPattern.MatchString(s.ID) && !seen[s.ID], "%s: id %q must be lowercase words joined by hyphens, and each only once", where, s.ID)
		seen[s.ID] = true
		c.require(s.Name != "", "%s: name is missing", where)
		c.require(words(s.Row) <= longestWhat, "%s: row can have at most %d words", where, longestWhat)
		for _, pace := range Paces {
			_, ok := s.Values[pace]
			c.require(ok, "%s: values has nothing for %s", where, pace)
		}
		c.require(len(s.Values) == len(Paces), "%s: values can only have %v", where, Paces)
		c.require((s.Save == "") == (s.ByHand != ""), "%s: set save, or by_hand if Croft can't change it", where)
		c.require(words(s.ByHand) <= longestShort, "%s: by_hand can have at most %d words", where, longestShort)
		c.require(s.Option == "" || s.Call == "" && strings.HasPrefix(s.Option, "--"), "%s: option starts with --, and takes the place of call", where)
		if s.Call != "" || s.Save != "" {
			c.dial(where, s.Dial)
		}
		c.require(s.Usual == nil || s.Save != "" && s.Each == "", "%s: usual needs save, and no each, because a new app has no entries", where)
	}
	if p := c.pack.Connections; p != nil {
		c.dial("connections", p.Dial)
		c.require(p.Each != "" && p.Host != "" && p.Save != "", "connections needs each, host and save")
	}
}

// KnowsPace reports whether pace is one of Paces.
func KnowsPace(pace Pace) bool { return slices.Contains(Paces, pace) }

// TakesUsenet reports whether the app can ask usenet providers itself.
func (p Pack) TakesUsenet() bool {
	usenet := func(s Source) bool { return s == UsenetDownloaded || s == UsenetStreamed }
	return usenet(p.Source) || p.Run != nil && p.Run.Also != nil && usenet(p.Run.Also.Source)
}
