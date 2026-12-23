package pack

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Load reads <folder>/pack.yaml from every folder in fsys, sorted by ID.
// The error lists every problem in every pack.
func Load(fsys fs.FS) ([]Pack, error) {
	files, err := fs.Glob(fsys, "*/pack.yaml")
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, errors.New("no packs found")
	}
	var packs []Pack
	var errs []error
	for _, file := range files {
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		p, err := Parse(data)
		if err == nil && p.ID != path.Dir(file) {
			err = fmt.Errorf("id %q must match its folder", p.ID)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s:\n%w", file, err))
			continue
		}
		packs = append(packs, p)
	}
	return packs, errors.Join(errs...)
}

// Parse reads one pack and checks it. It rejects fields it doesn't know.
func Parse(data []byte) (Pack, error) {
	var p Pack
	if err := yaml.Load(data, &p, yaml.WithKnownFields()); err != nil {
		return Pack{}, err
	}
	for i := range p.Follow {
		p.Follow[i].fill(p.Job)
	}
	c := checker{pack: p}
	c.run()
	if len(c.errs) > 0 {
		return Pack{}, errors.Join(c.errs...)
	}
	return p, nil
}

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	askPattern    = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)
	envPattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	namesOnly     = regexp.MustCompile(`^[^.\[]+(\.[^.\[]+)*$`)
	digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	keyFormats    = []string{"xml", "ini", "json", "yaml", "env", "sqlite", "text"}
)

// taken lists the results that the engine gives itself.
var taken = []string{"running", "network", ThroughVPN, "mount", "sees-mount", "links", "hardlinks"}

const (
	// longestWhat and longestShort are how many words fit on the page.
	longestWhat  = 6
	longestShort = 8
)

func words(text string) int { return len(strings.Fields(text)) }

type checker struct {
	pack Pack
	errs []error
}

// require records a problem unless ok is true.
func (c *checker) require(ok bool, format string, args ...any) {
	if !ok {
		c.errs = append(c.errs, fmt.Errorf(format, args...))
	}
}

func (c *checker) run() {
	p := c.pack
	c.require(p.Format == Format, "format must be %d", Format)
	c.require(idPattern.MatchString(p.ID), "id %q must be lowercase words joined by hyphens", p.ID)
	c.require(p.Name != "", "name is missing")
	c.require(words(p.What) <= longestWhat, "what can have at most %d words", longestWhat)
	c.require(slices.Contains(Jobs, p.Job), "job %q must be one of %v", p.Job, Jobs)
	c.require((p.Source != "") == (p.Job == DownloadClient) || p.Job == StreamMount && p.Source.Streams(), "a download client has a source. A stream mount can have one that streams, and no other app does")
	c.require(p.Source == "" || slices.Contains(Sources, p.Source), "source %q must be one of %v", p.Source, Sources)
	c.require(len(p.Recognise.Images) > 0, "recognise.images is empty")
	c.patterns("recognise.images", p.Recognise.Images)
	if m := p.Recognise.Moved; m != nil {
		c.moved(m)
	}
	if p.Run != nil {
		c.runSection()
	}
	c.needs()
	c.require(len(p.Calls) == 0 || p.API != nil, "calls need an api section")
	if p.API != nil {
		c.require(p.Run != nil, "api needs run, which holds the ports")
	}
	if p.API != nil && p.Run != nil {
		c.api()
	}
	for _, name := range slices.Sorted(maps.Keys(p.Calls)) {
		c.call(name, p.Calls[name])
	}
	c.checks()
	var reached []string
	for i, l := range p.Links {
		where := fmt.Sprintf("links[%d]", i)
		c.require(l.As == "" || idPattern.MatchString(l.As) && !slices.Contains(Jobs, Job(l.As)), "%s: as must be lowercase words joined by hyphens, and not a job", where)
		c.require(!slices.Contains(reached, l.ReachID()), "%s: another link has this job, so give this one a name with as", where)
		reached = append(reached, l.ReachID())
		c.require((l.Settings != nil) == (l.Job == Database), "%s: a link to a database has settings, and no other link does", where)
		if l.Settings != nil {
			c.database(where, l)
			continue
		}
		c.uses(where, l.Call, None)
		c.require(slices.Contains(Jobs, l.Job), "%s: job %q must be one of %v", where, l.Job, Jobs)
		c.require(l.Name != "", "%s: name is missing", where)
		c.require((l.Host == "") == (l.Port == "") && (l.Host == "") != (l.URL == ""), "%s: set host and port, or url", where)
		c.tests(where+".only", l.Only)
		c.tests(where+".unless", l.Unless)
		if l.Save != nil {
			c.uses(where+".save.call", l.Save.Call, Change)
			c.require(strings.Count(c.pack.Calls[l.Save.Call].Put, "{") == 1, "%s: save needs a put call with one placeholder, which says which entry it is", where)
		}
		if l.Hold != nil {
			c.first(where+".hold", l.Hold.First)
			c.require(l.Hold.At != "" && l.Hold.ID != "", "%s.hold needs at and id", where)
		}
		sends := p.Job != Helper && p.Job != LibraryCleaner // Those only look at what the others download.
		c.require(l.Job != DownloadClient || len(p.Connect) == 0 || !sends || l.NoHold || l.Hold != nil && l.Save != nil, "%s: an app that Croft connects to download clients needs hold and save, or no_new_downloads can't work. One that can't do it needs no_hold", where)
		c.require(!l.NoHold || l.Job == DownloadClient && l.Hold == nil, "%s: no_hold is only for a download client, and takes the place of hold", where)
	}
	c.follow()
	if p.Playing != nil {
		c.playing()
	}
	if p.Next != nil {
		c.next()
	}
	c.keeps()
	c.speed()
	for _, api := range slices.Sorted(maps.Keys(p.Connect)) {
		c.uses("connect."+api+".call", p.Connect[api].Call, Change)
		if p.Quality == nil || p.Connect[api].Undo != "" { // Croft can't get into such an app again later.
			c.uses("connect."+api+".undo", p.Connect[api].Undo, Change)
		}
		c.test("connect."+api+".kind", p.Connect[api].Kind)
		c.on("connect."+api, p.Connect[api].On)
		c.tests("connect."+api+".chosen", p.Connect[api].Chosen)
		as := p.Connect[api].Link
		c.require(as == "" || slices.ContainsFunc(p.Links, func(l Link) bool { return l.As == as }), "connect.%s: no link has the name %q", api, as)
		for _, name := range p.Connect[api].Before {
			c.uses("connect."+api+".before", name, Change)
			c.require(p.Calls[name].Post != "", "connect.%s.before: %s must be a post call", api, name)
		}
		if l := p.Connect[api].Look; l != nil {
			where := "connect." + api + ".look"
			c.uses(where, l.Call, None)
			c.require(p.Calls[l.Call].Post != "", "%s: look needs a post, so that no key ends up in an address", where)
			c.require(l.Each != "" && len(l.Only) > 0, "%s: look needs each and only", where)
			c.tests(where+".only", l.Only)
			c.tests(where+".or", l.Or)
			c.require(len(l.Or) == 0 || l.OrFirst, "%s: or needs or_first", where)
		}
	}
	if p.Quality != nil {
		c.quality(p.Quality)
	}
	if p.Profiles != nil {
		c.profiles(p.Profiles)
	}
	for i, f := range p.First {
		c.first(fmt.Sprintf("first[%d]", i), f)
	}
	if o := p.People; o != nil {
		c.uses("people.call", o.Call, None)
		c.require(p.Job == MediaServer && o.Each != "" && o.Name != "" && len(o.Owner) > 0, "people needs each, name and owner, and is only for a media server")
		c.tests("people.owner", o.Owner)
	}
	if p.History != nil {
		c.history(p.History)
	}
	if p.Backup != nil {
		c.backup()
	}
	if p.Moves != nil {
		c.moves()
	}
	for i, b := range p.Breaking {
		c.require(b.Version != "" && b.Say != "", "breaking[%d]: version and say are required", i)
	}
}

func (c *checker) patterns(where string, images []string) {
	for _, pattern := range images {
		_, err := path.Match(pattern, "")
		c.require(err == nil, "%s: bad pattern %q", where, pattern)
	}
}

func (c *checker) moved(m *Moved) {
	c.require(len(m.Images) > 0 && len(m.Folders) > 0 && c.pack.Run != nil, "recognise.moved needs images and folders, and a run section that says where they usually are")
	c.patterns("recognise.moved.images", m.Images)
	for _, name := range slices.Sorted(maps.Keys(m.Folders)) {
		known := c.pack.Run != nil && c.pack.Run.Folders[name] != ""
		c.require(known && cleanAbsolute(m.Folders[name]), "recognise.moved.folders.%s must be a full path, and a folder in run", name)
	}
}

func (c *checker) database(where string, l Link) {
	s := l.Settings
	c.require(c.pack.API != nil && len(c.pack.Checks) > 0 && c.pack.Job != Database, "%s: only an app that has checks, and isn't a database itself, can use one", where)
	c.require(l.Call == "" && l.Name == "" && l.Host == "" && l.URL == "" && l.Save == nil, "%s: settings take the place of call, name, host, url and save", where)
	named := len(s.Host) > 0 && s.UsualPort > 0 && s.UsualPort < 65536
	unnamed := len(s.Host)+len(s.Port)+s.UsualPort == 0 && len(s.Hidden) > 0
	c.require(named || unnamed, "%s.settings needs host and usual_port, or only hidden", where)
	c.sources(where+".settings.host", s.Host)
	c.sources(where+".settings.port", s.Port)
	c.sources(where+".settings.hidden", s.Hidden)
}

func (c *checker) first(where string, f First) {
	c.uses(where+".call", f.Call, Change)
	c.uses(where+".list", f.List, None)
	call := c.pack.Calls[f.Call]
	c.require(call.Post+call.Put+call.Patch != "" && !strings.Contains(call.Put+call.Patch, "{") && f.What != "" && f.Each != "" && len(f.Same) > 0, "%s needs a post call, or a put or patch call without placeholders in its path, and what, each and same", where)
	c.tests(where+".same", f.Same)
	c.test(where+".chosen", f.Chosen)
	c.require(call.Put == "" || c.pack.HasOwner() && f.With == "", "%s: a put call is only for an app with run.owner, and not after another app", where)
	c.require(f.With == "" || f.Folder == "", "%s: with and folder don't go together", where)
	c.on(where, f.On)
	if f.Then != "" {
		c.uses(where+".then", f.Then, Change)
		then := c.pack.Calls[f.Then]
		c.require(strings.Count(then.Post, "{") == 1 && then.Body == nil && f.On == nil && call.Put == "", "%s: then must be a post call with one placeholder and no body, after a post call without on", where)
	}
	c.require(f.When == "" || f.With != "" && (f.When == Early || f.When == Last), "%s: when must be early or last, and needs with", where)
	c.require((len(f.Of) > 0) == strings.Contains(call.Post, "{"), "%s: of goes with a post call that has a placeholder", where)
	c.tests(where+".of", f.Of)
	_, err := regexp.Compile(f.Says)
	c.require(err == nil && (f.Says == "" || c.pack.Calls[f.Undo].Post != ""), "%s: says must be a pattern, and needs an undo with a post call", where)
	if f.Undo != "" {
		c.uses(where+".undo", f.Undo, Change)
		undo := c.pack.Calls[f.Undo]
		c.require(strings.Count(undo.Delete, "{") == 1 || undo.Post != "" && !strings.Contains(undo.Post, "{"), "%s: undo must be a delete call with one placeholder, or a post call without", where)
	}
}

// history checks how the app copies watch history.
func (c *checker) history(h *History) {
	c.uses("history.servers", h.Servers, None)
	c.require(h.Each != "" && h.ID != "" && h.Reads != "" && h.Writes != "" && len(h.Hourly) > 0, "history needs each, id, reads, writes and hourly")
	c.uses("history.direct", h.Direct, Change)
	c.require(c.pack.Calls[h.Direct].Patch != "", "history.direct must be a patch call")
	for _, name := range h.Hourly {
		c.uses("history.hourly", name, Change)
	}
	for where, once := range map[string]Once{"history.read": h.Read, "history.write": h.Write} {
		c.require(len(once.Calls) > 0 && len(once.Done) > 0, "%s needs calls and done", where)
		c.tests(where+".done", once.Done)
		for _, name := range slices.Concat(once.Calls, once.Then) {
			c.uses(where, name, Change)
		}
	}
}

func (c *checker) on(where string, on *SwitchOn) {
	if on == nil {
		return
	}
	c.uses(where+".on.call", on.Call, Change)
	c.require(strings.Count(c.pack.Calls[on.Call].Put, "{") == 1 && namesOnly.MatchString(on.At), "%s.on needs at, and a put call with one placeholder", where)
}

func (c *checker) runSection() {
	r := c.pack.Run
	if r.Image+r.Version+r.Digest != "" { // Without all three, Croft only checks the app.
		c.require(r.Image != "" && r.Version != "", "run: image and version are required")
		// Nobody can look up the digest of a private image without a sign-in.
		c.require(digestPattern.MatchString(r.Digest) || r.Digest == "" && r.SignIn != nil, "run.digest must be sha256: and 64 hex digits")
	}
	if i := r.SignIn; i != nil {
		complete := i.Name != "" && i.Say != "" && i.User != "" && i.Token != "" && i.Note != "" && i.Ended != ""
		c.require(c.pack.Starts() && complete, "run.sign_in needs an image, and name, say, user, token, note and ended")
	}
	c.require(len(r.UserEnv) == 0 || len(r.UserEnv) == 2, "run.user_env must name the user and group variables")
	for _, name := range slices.Sorted(maps.Keys(r.Env)) {
		ours := name == "TZ" || name == r.PortEnv || slices.Contains(r.UserEnv, name)
		c.require(envPattern.MatchString(name) && !ours, "run.env: Croft can't set %q", name)
		c.require(!strings.ContainsAny(r.Env[name], "$\n"), "run.env.%s: Docker Compose gives $ and a line break a meaning", name)
	}
	for _, name := range slices.Sorted(maps.Keys(r.Ports)) {
		c.require(r.Ports[name] > 0 && r.Ports[name] < 65536, "run.ports.%s is not a port", name)
	}
	for _, name := range slices.Sorted(maps.Keys(r.Folders)) {
		c.require(cleanAbsolute(r.Folders[name]), "run.folders.%s must be a full path", name)
	}
	for _, word := range r.Command {
		c.require(word != "" && !strings.ContainsAny(word, "$\n"), "run.command: Docker Compose gives $ and a line break a meaning")
	}
	if l := r.Library; l != nil {
		c.require(c.pack.Job == DownloadClient && slices.Contains(c.pack.Provides, Streams), "run.library is only for a download client that provides streams")
		c.require(strings.HasPrefix(l.Films, "{streams}/") && strings.HasPrefix(l.TV, "{streams}/"), "run.library: films and tv must be folders in {streams}")
		_, until := c.pack.Slow()
		c.require(until != "", "run.library: its folders come late, so a check needs loading.until")
	}
	if a := r.Ready; a != nil {
		c.uses("run.ready.call", a.Call, None)
		c.test("run.ready.must", a.Must)
		c.tests("run.ready.only", a.Only)
		c.require(a.Each != "" || len(a.Only) == 0, "run.ready: only needs each")
		c.require(a.Must != nil && a.Until != "" && !c.pack.Calls[a.Call].ReadsMedia, "run.ready needs must and until, and a call that reads no media")
		for _, name := range a.Start {
			c.uses("run.ready.start", name, Change)
			c.require(c.pack.Calls[name].Get+c.pack.Calls[name].Post != "", "run.ready.start takes get and post calls")
		}
	}
	if r.Also != nil {
		c.also(r)
	}
	for i, folder := range r.Makes {
		c.require(slices.ContainsFunc(c.pack.Needs, func(n Need) bool {
			return n.Folder != "" && strings.HasPrefix(folder, n.Folder+"/") && path.Clean(folder) == folder
		}), "run.makes[%d]: %q must be inside a shared folder that the app needs", i, folder)
	}
	for i, f := range r.Files {
		c.require(c.inFolders(f.Path) && f.Text != "", "run.files[%d] needs a path inside run.folders, and a text", i)
	}
	c.require(r.EnvFile == "" || slices.ContainsFunc(r.Files, func(f File) bool { return f.Path == r.EnvFile }), "run.env_file must be the path of one of run.files")
	if o := r.Choice; o != nil {
		c.require(c.pack.Starts() && o.Short != "" && o.Say != "", "run.choice needs short and say, and an app that Croft can start")
		c.require(o.Try == nil || o.Try.Line != "" && o.Try.Logins != "" && c.pack.Job == MediaServer, "run.choice.try needs line and logins, and is only for a media server")
	}
	if t := r.Takes; t != nil {
		c.require(t.Name != "" && t.Say != "" && t.File != "", "run.takes needs name, say and file")
		_, bad := regexp.Compile(t.Pattern)
		switch t.Format {
		case WireGuard:
			c.require(r.Details != "" && t.Pattern+t.Link+t.Late == "", "run.takes: a file needs run.details for people who write the details themselves, and no pattern, link or late")
		case Code:
			c.require(r.Details == "" && bad == nil && strings.HasPrefix(t.Pattern, "^") && strings.HasSuffix(t.Pattern, "$") && strings.HasPrefix(t.Link, "https://") && t.Late != "" && len(c.pack.API.Key) > 0, "run.takes: a code needs a whole pattern, link, late, and a key that Croft can read, and no run.details")
		default:
			c.require(false, "run.takes: format must be %s or %s", WireGuard, Code)
		}
		c.require(c.inFolders(t.Path), "run.takes: path must be inside run.folders")
		for _, name := range slices.Sorted(maps.Keys(t.Env)) {
			c.require(envPattern.MatchString(name) && !strings.ContainsAny(t.Env[name], "$#'\"\\\n"), "run.takes.env: Croft can't set %q", name)
		}
	}
	if r.Owner != nil {
		c.owner(r.Owner)
	}
	if o := r.Shortcut; o != nil {
		c.require(o.Say != "" && strings.HasPrefix(o.Path, "/") && !strings.HasPrefix(o.Path, "//") && c.pack.API != nil, "run.shortcut needs say and a path in the app, such as /settings")
	}
	c.gives(r)
	for i, a := range r.Accounts {
		where := fmt.Sprintf("run.accounts[%d]", i)
		c.require(slices.Contains(Asks, a.Ask), "%s: ask must be one of %v", where, Asks)
		c.uses(where+".call", a.Call, Change)
		call := c.pack.Calls[a.Call]
		if a.List != "" || a.Taken == 0 { // Otherwise the app says only in this way that it has a login.
			c.uses(where+".list", a.List, None)
			c.require(a.Each != "", "%s needs each", where)
		}
		c.require(call.Post+call.Patch != "" || call.Put != "" && a.Ask == Login && a.Session == nil && a.List != "", "%s needs a post or patch call. Only a login without a session can have put", where)
		c.tests(where+".same", a.Same)
		if a.Try != nil {
			c.uses(where+".try", a.Try.Call, None)
			c.require(c.pack.Calls[a.Try.Call].Post != "" && a.Try.Wrong != "", "%s.try needs a post call and wrong", where)
			c.test(where+".try.must", a.Try.Must)
		}
		c.require((a.Undo == "") == (len(a.Ours) == 0), "%s: undo and ours go together", where)
		if a.Undo != "" {
			c.uses(where+".undo", a.Undo, Change)
			c.tests(where+".ours", a.Ours)
			c.require(len(a.Same) > 0, "%s: undo needs same, which finds the account", where)
		}
		c.claim(where, a)
	}
	for i, q := range r.Asks {
		c.question(fmt.Sprintf("run.asks[%d]", i), q)
	}
	c.require(r.Left == "" || len(r.Accounts) > 0 || r.Takes != nil, "run.left is only for an app with accounts or takes")
	c.require(r.Finish == "" && !slices.ContainsFunc(r.Accounts, func(a Account) bool { return a.Finish != "" }) || c.pack.API != nil, "run.finish needs an api section, which says which port has the page")
	c.require(r.PortEnv == "" || c.pack.API != nil, "run.port_env needs an api section, which says which port it moves")
	c.require(!r.AnyUser || len(r.UserEnv) == 0, "run: set user_env or any_user, not both")
	if m := r.Permissions; m != nil {
		c.require(len(m.Capabilities)+len(m.Devices)+len(m.Security) > 0 && m.Why != "" && !strings.Contains(m.Why, "\n"), "run.permissions needs capabilities, devices or security, and one sentence that says why")
	}
}

// also checks how a download client takes usenet too.
func (c *checker) also(r *Run) {
	a := r.Also
	c.require(c.pack.Job == DownloadClient && (a.Source == UsenetStreamed || a.Source == UsenetDownloaded), "run.also is only for a download client, and its source must be usenet")
	c.require(a.Name != "" && a.Name != c.pack.Name && len(a.Offers) > 0, "run.also needs a name of its own, and offers")
	c.require(len(r.Files) == 1 && strings.Contains(a.Text, "{backups}") && a.Backup != "", "run.also needs one file in run.files, a text with {backups} in it, and backup")
	c.require(!slices.ContainsFunc(r.Accounts, func(a Account) bool { return a.Ask == UsenetProvider }), "run.also takes the usenet provider, so run.accounts can't")
}

// question checks what only this app asks for.
func (c *checker) question(where string, q Question) {
	c.require(c.pack.Starts() && len(c.pack.Run.Files) > 0, "%s: the answers go in run.files, and there are none", where)
	c.require(askPattern.MatchString(string(q.Ask)) && !slices.Contains(Asks, q.Ask) && !strings.HasPrefix(string(q.Ask), "sign-in"), "%s: Croft can't use the name %q", where, q.Ask)
	c.require(q.Name != "" && q.What != "" && q.Say != "" && len(q.Fields) > 0, "%s needs name, what, say and fields", where)
	for _, f := range q.Fields {
		c.require(askPattern.MatchString(f.ID) && f.Name != "", "%s: each field needs an id and a name", where)
		for _, o := range f.Options {
			c.require(o.ID != "" && o.Name != "", "%s: each option of %s needs an id and a name", where, f.ID)
		}
	}
}

func (c *checker) needs() {
	for i, n := range c.pack.Needs {
		where := fmt.Sprintf("needs[%d]", i)
		c.require((n.Job == "") != (n.Folder == ""), "%s: set job or folder, not both", where)
		if n.Folder != "" {
			c.require(n.Access == Read || n.Access == Write, "%s: access must be read or write", where)
			c.require(!n.Many && !n.Network, "%s: many and network are only for a job", where)
			c.require((n.Part == "") == (n.At == ""), "%s: part and at go together", where)
			c.require(n.Part == "" || fs.ValidPath(n.Part) && n.Part != ".", "%s: part must be a folder inside the shared one", where)
			c.require(n.At == "" || cleanAbsolute(n.At), "%s: at must be a full path", where)
			c.require(n.Part == "" || n.Folder != Streams, "%s: a mount can't be in parts", where)
			if n.Where != nil {
				c.uses(where+".where", n.Where.Call, None)
				c.require(n.Where.Paths != "", "%s: where needs paths", where)
			}
		} else {
			c.require(n.Job == "" || slices.Contains(Jobs, n.Job), "%s: job %q must be one of %v", where, n.Job, Jobs)
			c.require(n.Access == "" && n.Where == nil && n.Part+n.At == "", "%s: access, where, part and at are only for a folder", where)
			c.require(!n.Network || n.Job == VPN, "%s: network is only for a vpn", where)
			c.require(!n.Network || c.pack.Job != VPN, "%s: a vpn can't need another", where)
		}
	}
}

func (c *checker) api() {
	a := c.pack.API
	_, known := c.pack.Run.Ports[a.Port]
	c.require(known, "api.port %q is not in run.ports", a.Port)
	c.require((a.Header == "") == (a.Value == ""), "api: header and value go together")
	c.require(a.Param == "" || a.Header == "" && len(a.Key) > 0, "api: param needs key, and takes the place of header")
	c.require(a.Value == "" || strings.Contains(a.Value, "{key}"), "api: value must contain {key}")
	c.require(a.Header == "" || len(a.Key) > 0 || a.Ask != "", "api: say where to read the key, or what to ask")
	c.require(!a.Optional || a.Ask != "", "api: optional needs ask, which says how to switch the API on")
	if n := a.Names; n != nil {
		c.require(n.Refused >= 400 && n.Refused < 500, "api.names: refused must be an HTTP status from 400 to 499")
		c.require(strings.Contains(n.Allow, "{name}"), "api.names: allow must contain {name}")
		c.require(len(c.pack.Checks) > 0, "api.names needs a check, whose call Croft uses to try a name")
	}
	c.sources("api.key", a.Key)
	c.sources("api.key_for_apps", a.KeyForApps)
	c.require(len(a.KeyForApps) == 0 || len(c.pack.Offers) > 0, "api.key_for_apps needs offers, which says what the other apps use")
	c.places("api.port_in", a.PortIn)
}

func (c *checker) sources(where string, sources []KeySource) {
	for i, k := range sources {
		c.source(fmt.Sprintf("%s[%d]", where, i), k)
	}
}

func (c *checker) source(where string, k KeySource) {
	c.require((k.File == "") != (k.Env == ""), "%s: set file or env, not both", where)
	c.require(k.Flag == "", "%s: flag is only for a setting in keeps, or alone in port_in", where)
	if k.File == "" {
		return
	}
	c.require(c.inFolders(k.File), "%s: %q is not inside run.folders", where, k.File)
	c.require(slices.Contains(keyFormats, k.Format), "%s: format must be one of %v", where, keyFormats)
	c.require((k.At == "") == (k.Format == "text"), "%s: at is missing, or the whole file is the key and at says nothing", where)
	c.require((k.Format == "sqlite") == (k.Table != ""), "%s: table is required for sqlite, and only for sqlite", where)
	c.require(k.Inside == "" || k.Format == "sqlite", "%s: inside is only for sqlite", where)
}

func (c *checker) call(name string, call Call) {
	where := "calls." + name
	paths := slices.DeleteFunc([]string{call.Get, call.Post, call.Put, call.Patch, call.Delete}, func(s string) bool { return s == "" })
	c.require(len(paths) == 1, "%s: set one of get, post, put, patch and delete", where)
	for _, p := range paths {
		c.require(strings.HasPrefix(p, "/") && !strings.ContainsAny(p, "?#"), "%s: the path must start with / and leave parameters to query", where)
	}
	c.require(call.Body == nil || call.Post+call.Patch != "" || c.pack.Run != nil && slices.ContainsFunc(c.pack.Run.Accounts, func(a Account) bool { return a.Call == name && call.Put != "" }), "%s: only post and patch can have a body, and the put for a login", where)
	c.require(call.Items == nil || call.Body == nil && call.Post+call.Patch != "", "%s: only post and patch can have items, and not with a body", where)
	c.require(!call.Form || call.Body != nil && call.Post != "", "%s: form needs post and a body", where)
	c.require(!call.Page || call.Get+call.Post != "" && !call.Form && !call.Text && !call.Redirect && !call.Blank && !call.ReadsMedia && call.Items == nil, "%s: page is only for a get or post, and takes the place of form", where)
	c.require(call.Sheet == "" || strings.HasPrefix(call.Sheet, "/") && !strings.ContainsAny(call.Sheet, "?#{") && call.Post != "" && len(call.Body) > 0 && !call.Form && !call.Page, "%s: sheet is the path of a page, and needs post and a body, without form and page", where)
	for _, header := range slices.Sorted(maps.Keys(call.Headers)) {
		c.require(headerName.MatchString(header) && !strings.Contains(call.Headers[header], "\n") && c.forLogin(name), "%s: headers are for the login of an app, and %q must be a name", where, header)
	}
	c.require(call.Basic == nil || call.Basic.Name != "" && call.Basic.Password != "" && c.forLogin(name), "%s: basic is for the login of an app, and needs a name and a password", where)
	c.require(!call.Page || call.Get == "" || len(call.Query) == 0, "%s: a page that Croft reads has no query", where)
	c.require(!call.ReadsMedia || call.Get != "", "%s: only get can read media", where)
	c.test(where+".none", call.None)
	c.require(!call.Blank || call.Get != "" && !call.Redirect && !call.Text && !call.ReadsMedia, "%s: blank is only for a get call that answers in JSON", where)
	c.require(!call.Redirect || call.Get != "" && call.Open && !call.Text && !call.ReadsMedia && call.Faults == nil, "%s: redirect needs an open get call without text, faults or reads_media", where)
	c.require(!slices.ContainsFunc(call.Faults, func(status int) bool { return status < 500 || status > 599 }), "%s: faults must be HTTP statuses from 500 to 599", where)
	c.require((call.Done != nil) == (call.Effect == Refresh), "%s: done belongs to a call with effect refresh, and each needs one", where)
	if call.Done != nil {
		c.uses(where+".done", call.Done.Call, None)
		c.require(call.Post != "" && call.Done.Must != nil, "%s: a refresh needs post and done.must", where)
		c.test(where+".done.must", call.Done.Must)
	}
	c.require(call.Put+call.Patch == "" || call.Effect == Change, "%s: put and patch must have effect change", where)
	switch call.Effect {
	case None:
		c.require(call.Delete == "", "%s: delete can't have effect none", where)
	case Refresh, Change:
		c.require(call.Why != "", "%s: effect %s needs a why", where, call.Effect)
	default:
		c.require(false, "%s: effect must be none, refresh or change", where)
	}
}

var headerName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*$`)

// forLogin reports whether only the first login of the app makes a call. No other
// call can hold what somebody typed outside its body.
func (c *checker) forLogin(name string) bool {
	return c.pack.Run != nil && slices.ContainsFunc(c.pack.Run.Accounts, func(a Account) bool {
		return a.Session != nil && (a.Call == name || a.Session.Call == name || a.Key != nil && a.Key.Call == name)
	})
}

func (c *checker) gives(r *Run) {
	for i, g := range r.Gives {
		where := fmt.Sprintf("run.gives[%d]", i)
		inside := slices.ContainsFunc(r.Makes, func(folder string) bool { return path.Dir(g.Path) == folder })
		c.require(inside && path.Clean(g.Path) == g.Path && g.What != "", "%s needs what, and a path in one of run.makes", where)
		c.require(strings.HasPrefix(g.From, "https://") && fileSum.MatchString(g.SHA256), "%s needs from, which starts with https://, and sha256 with 64 hex digits", where)
	}
}

var fileSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (c *checker) checks() {
	c.require(len(c.pack.Checks) > 0 || len(c.pack.Provides) > 0, "a pack needs checks, or a folder it provides")
	var seen, given []string
	for _, l := range c.pack.Links {
		given = append(given, l.ReachID())
	}
	if c.pack.VPNNeed() != nil {
		given = append(given, ThroughVPN)
	}
	for _, k := range c.pack.Checks {
		where := "checks." + k.ID
		c.require(idPattern.MatchString(k.ID), "%s: id must be lowercase words joined by hyphens", where)
		c.require(!slices.Contains(seen, k.ID) && !slices.Contains(taken, k.ID) && !strings.HasPrefix(k.ID, "reaches-"), "%s: id is taken", where)
		for _, earlier := range k.After {
			c.require(slices.Contains(seen, earlier) || slices.Contains(given, earlier) && len(seen) > 0, "%s: after %q must name an earlier check, a link, or a vpn that the app needs", where, earlier)
		}
		seen = append(seen, k.ID)

		if k.Listens {
			c.require(c.pack.API != nil && k.Call == "" && k.Each == "" && len(k.Only) == 0 && !k.Healthy, "%s: listens needs an api section, and no call, each, only or healthy", where)
		} else if len(k.Variables) == 0 {
			c.uses(where+".call", k.Call, None)
		}
		c.variables(where, k)
		if l := k.Loading; l != nil {
			c.require((l.Status == 0) != (l.When == nil) && l.Say != "", "%s: loading needs status or when, and a sentence", where)
			c.require(l.Status == 0 || l.Status > 400 && l.Status < 600 && l.Status != 401 && l.Status != 403, "%s: loading.status must be an HTTP status that isn't about a login", where)
			c.require(k.Must != nil && k.Paths == "" && k.Each == "", "%s: loading needs must, and no paths or each", where)
			c.require(len(k.Only)+len(k.Variables) == 0, "%s: loading goes without only and variables", where)
			c.test(where+".loading.when", l.When)
			c.require(words(cmp.Or(l.Short, l.Say)) <= longestShort, "%s: loading needs a short sentence, which has at most %d words", where, longestShort)
		}
		if r := k.Refused; r != nil {
			c.require(k.Call != "" && c.pack.API != nil && c.pack.API.Header == "", "%s: refused is only for an app without a key", where)
			c.require(r.Say != "", "%s: refused needs a sentence", where)
			c.require(words(cmp.Or(r.Short, r.Say)) <= longestShort, "%s: refused needs a short sentence, which has at most %d words", where, longestShort)
		}
		if k.Refresh != "" {
			c.uses(where+".refresh", k.Refresh, Refresh)
		}
		if k.Then != "" {
			c.then(where, k)
		}
		kinds := 0
		for _, set := range []bool{k.Must != nil, k.Paths != "", k.Read != "", k.Listens} {
			if set {
				kinds++
			}
		}
		asksAboutPaths := k.Must != nil && k.Paths != "" && k.Read == ""
		c.require(kinds == 1 || asksAboutPaths, "%s: set must, paths, read or listens. Only must and paths go together", where)
		c.test(where+".must", k.Must)
		c.tests(where+".only", k.Only)
		if k.Note != nil {
			c.require(len(k.Note.Only) > 0, "%s: note.only is missing", where)
			c.tests(where+".note.only", k.Note.Only)
			c.require(k.Must != nil && k.Note.Say != "", "%s: a note needs must and a sentence", where)
		}
		if k.Read != "" {
			c.uses(where+".read", k.Read, None)
			c.require(c.pack.Calls[k.Read].ReadsMedia, "%s: %q must be marked reads_media", where, k.Read)
		}
		c.require(!k.Healthy || k.Must != nil && k.Paths == "" && k.Each == "" && len(k.Only) == 0, "%s: healthy needs must, and no paths, each or only", where)
		c.require(k.Access == "" || k.Access == Write && asksAboutPaths, "%s: access can only be write, and it needs paths and must", where)
		c.require((k.Read == "") == (k.File == ""), "%s: read and file go together", where)
		c.require(k.Read == "" || k.Each != "", "%s: read needs each", where)
		c.require(!c.pack.Calls[k.Call].ReadsMedia, "%s: use read for a call that reads media", where)
		c.require((k.Each != "" || len(k.Only)+len(k.Variables) > 0) == (k.Empty != nil), "%s: each and empty go together, and so do only and empty, and variables and empty", where)
		c.require(k.Each != "" || len(k.Variables) > 0 || k.Enough == "", "%s: enough needs each or variables", where)
		c.require(k.Enough == "" || k.Enough == "one", "%s: enough must be one", where)
		if k.Empty != nil {
			known := slices.Contains([]Status{OK, Broken, Unknown, Skipped}, k.Empty.Status)
			c.require(known && k.Empty.Say != "", "%s: empty needs a status and a sentence", where)
		}
		c.require(k.OK != "" && k.Broken != "", "%s: ok and broken sentences are required", where)
		c.require(k.Topic == "" || slices.Contains(Topics, k.Topic), "%s: topic must be one of %v", where, Topics)
		c.require(k.Short.Empty == "" || k.Empty != nil, "%s: short.empty needs empty", where)
		c.require(k.Short.Note == "" || k.Note != nil, "%s: short.note needs a note", where)
		for _, short := range []string{k.Short.OK, k.Short.Broken, k.Short.Empty, k.Short.Note} {
			c.require(words(short) <= longestShort, "%s: %q is too long for a short sentence, which has at most %d words", where, short, longestShort)
		}
	}
}

// then checks what a check says about its second call.
func (c *checker) then(where string, k Check) {
	c.uses(where+".then", k.Then, None)
	call := c.pack.Calls[k.Then]
	c.require(!call.ReadsMedia, "%s: then can't read media", where)
	c.require(strings.Contains(call.Get, "{"), "%s: then needs a call with a placeholder in its path", where)
	c.require(k.Each != "" && k.Must != nil && k.Paths == "" && k.Enough == "", "%s: then needs each and must, and no paths or enough", where)
}

// variables checks what a check says about the variables of the app's container.
func (c *checker) variables(where string, k Check) {
	if len(k.Variables) == 0 {
		return
	}
	alone := k.Call == "" && k.Each == "" && k.Refresh == "" && k.Paths == "" && k.Read == ""
	c.require(alone && k.Must != nil && !k.Listens && !k.Healthy && !k.Down, "%s: variables take the place of call, and go with must, only, enough and empty", where)
	for _, name := range k.Variables {
		c.require(envPattern.MatchString(name), "%s: Croft can't read %q", where, name)
	}
	said := []string{k.OK, k.Broken, k.Short.OK, k.Short.Broken, k.Short.Note}
	if k.Note != nil {
		said = append(said, k.Note.Say)
	}
	for _, text := range said {
		c.require(!strings.Contains(strings.ReplaceAll(text, "{name}", ""), "{"), "%s: %q can't show more of a variable than its {name}", where, text)
	}
}

func (c *checker) tests(where string, tests []Test) {
	for i := range tests {
		c.test(fmt.Sprintf("%s[%d]", where, i), &tests[i])
	}
}

func (c *checker) test(where string, t *Test) {
	if t == nil {
		return
	}
	c.require(t.At != "", "%s: at is missing", where)
	kinds := 0
	for _, set := range []bool{t.Is != nil, len(t.In) > 0, len(t.NotIn) > 0, t.Exists, t.Future, t.WithinHours > 0} {
		if set {
			kinds++
		}
	}
	c.require(kinds == 1, "%s: set one of is, in, not_in, exists and future, or within_hours", where)
}

// fill adds what a pack doesn't have to say.
func (f *Follow) fill(job Job) {
	if kind := job.Kind(); kind != "" && f.Kind == "" {
		f.Kind = kind
	}
	for i := range f.Stops {
		if f.Stops[i].State == "" {
			f.Stops[i].State = Stuck
		}
	}
}

func (c *checker) follow() {
	job := c.pack.Job
	seen := map[Kind]bool{}
	for i, f := range c.pack.Follow {
		where := fmt.Sprintf("follow[%d]", i)
		c.require(job.Stage() >= 0, "%s: nothing goes through an app with the job %q", where, job)
		c.require(slices.Contains(Kinds, f.Kind) && !seen[f.Kind], "%s: kind must be one of %v, and each only once", where, Kinds)
		c.require(job.Kind() == "" || job.Kind() == f.Kind, "%s: the kind follows from the job, so leave it out", where)
		seen[f.Kind] = true
		c.items(where, f)
		if f.Parts != nil {
			c.parts(where+".parts", *f.Parts)
		}
		if f.Queue != nil {
			c.queue(where+".queue", *f.Queue)
		}
		if f.Search != nil {
			c.search(where+".search", *f.Search)
		}
		c.stops(where, f)
	}
}

// items checks how a list of items is found and read.
func (c *checker) items(where string, f Follow) {
	c.looks(where+".call", f.Call)
	if f.All != "" {
		c.looks(where+".all", f.All)
	}
	list := c.pack.Calls[f.Listing()]
	needsTitle := strings.Contains(list.Get, "{title}")
	for _, value := range list.Query {
		needsTitle = needsTitle || strings.Contains(value, "{title}")
	}
	c.require(!needsTitle, "%s: a call that needs a title also needs all, which lists every item without one", where)
	c.list(where, f.Each)
	c.tests(where+".only", f.Only)
	c.require(len(f.Only) == 0 || c.pack.Job.Finds(), "%s: only is for an app that finds items", where)
	c.require(len(f.IDs) > 0 && len(f.Titles) > 0 && f.Year != "", "%s: ids, titles and year are required", where)
	for name, id := range f.IDs {
		c.require(id.At != "", "%s.ids.%s: at is missing", where, name)
	}
	c.require(f.Has != "" && f.Lacks.Say != "", "%s: has and lacks.say are required", where)
	c.explains(where+".lacks", f.Lacks.After)
	keeps := f.About == nil && (f.File != "" || f.Got != nil || f.Parts != nil)
	c.require(f.Added == "" || keeps, "%s: an app that says when an item was added also has its titles and its file", where)
	c.require(!c.pack.Job.Finds() || keeps, "%s: an app that finds items has their titles, and file, got or parts", where)
	c.test(where+".got", f.Got)
	if f.About != nil {
		c.looks(where+".about.call", f.About.Call)
		c.tests(where+".about.only", f.About.Only)
	}
}

func (c *checker) list(where, each string) {
	c.require(each == "." || namesOnly.MatchString(each), "%s.each must be . or a path of names", where)
}

func (c *checker) parts(where string, p Parts) {
	c.require(p.One != "" && p.Many != "", "%s: one and many are the words for a part, and both are required", where)
	c.require(p.Wanted != "" && p.Here != "", "%s: wanted and here are required", where)
	c.tests(where+".while", p.While)
	if l := p.List; l != nil {
		c.looks(where+".list.call", l.Call)
		c.list(where+".list", l.Each)
		c.require(l.ID != "" && l.Name != "" && l.Got != nil, "%s.list: id, name and got are required", where)
		c.test(where+".list.got", l.Got)
		c.tests(where+".list.only", l.Only)
	}
}

func (c *checker) queue(where string, q Queue) {
	c.looks(where+".call", q.Call)
	c.list(where, q.Each)
	c.require(!strings.Contains(c.pack.Calls[q.Call].Get, "{"), "%s: the call lists every download, so it has no placeholders", where)
	c.require(q.Item != "" && q.ItemID != "", "%s: item and item_id are required", where)
	c.require((q.Size == "") == (q.Left == ""), "%s: size and left go together", where)
	c.tests(where+".only", q.Only)
}

func (c *checker) search(where string, s Search) {
	c.require(c.pack.Job.Finds(), "%s is for an app that finds items", where)
	c.uses(where+".call", s.Call, Change)
	call, one := c.pack.Calls[s.Call], c.pack.Calls[s.One]
	c.require(call.Post != "" && len(call.Query) == 0 && !call.Form && strings.Contains(fmt.Sprint(call.Body), "{id}"), "%s.call: %q must be a plain post with {id} in its body", where, s.Call)
	c.looks(where+".one", s.One)
	c.require(strings.Contains(one.Get, "{id}") && len(one.Query) == 0, "%s.one: %q must have {id} in its path, and no query", where, s.One)
	c.require(s.ID != "" && s.Took != nil && s.Say != "", "%s: id, took and say are required", where)
	c.require(!strings.Contains(s.Say, "{"), "%s.say can't name the item, because the plan does", where)
	c.test(where+".took", s.Took)
}

func (c *checker) stops(in string, f Follow) {
	c.require((f.Search != nil) == slices.ContainsFunc(f.Stops, func(s Stop) bool { return s.Search }), "%s: search goes together with a stop where a search helps", in)
	for i, s := range f.Stops {
		where := fmt.Sprintf("%s.stops[%d]", in, i)
		c.require(!s.Queued || f.Queue != nil, "%s: queued needs a queue", where)
		c.require(slices.Contains(States, s.State), "%s: state must be one of %v", where, States)
		c.tests(where+".only", s.Only)
		c.require(s.Say != "" && s.Short != "", "%s: say and short are required", where)
		c.require(words(s.Short) <= longestShort, "%s: %q is too long for a short sentence, which has at most %d words", where, s.Short, longestShort)
		c.explains(where, s.After)
	}
}

func (c *checker) playing() {
	p := c.pack.Playing
	c.looks("playing.call", p.Call)
	c.require(p.Each != "" && len(p.Device) > 0 && len(p.Title) > 0, "playing: each, device and title are required")
	c.require(len(p.Direct) > 0 && len(p.Converted) > 0, "playing: say how to tell direct from converted")
	c.tests("playing.only", p.Only)
	c.tests("playing.direct", p.Direct)
	c.tests("playing.converted", p.Converted)
	for i, w := range p.Why {
		c.require(w.At != "" && len(w.Words) > 0, "playing.why[%d]: at and words are required", i)
		for _, reason := range slices.Sorted(maps.Keys(w.Words)) {
			c.require(words(w.Words[reason]) <= longestShort, "playing.why[%d].words.%s can have at most %d words", i, reason, longestShort)
		}
	}
}

func (c *checker) next() {
	n := c.pack.Next
	c.require(c.pack.Playing != nil, "next needs playing, which says what somebody plays now")
	c.require(n.ID != "" && n.Series != "" && n.At != "" && n.Length != "" && n.Second > 0, "next: id, series, at, length and second are required")
	c.require(n.Item.ID != "" && n.Item.File != "" && len(n.Item.Title) > 0 && n.Item.Series != "" && n.Item.Season != "" && n.Item.Episode != "", "next.item: id, file, title, series, season and episode are required")
	c.list("next", n.Each)
	c.looks("next.one", n.One)
	c.looks("next.after", n.After)
	c.looks("next.new", n.New)
	c.looks("next.of", n.Of)
	if n.Stopped != "" {
		c.looks("next.stopped", n.Stopped)
	}
	c.require((n.Stopped == "") == (n.Item.Stopped == ""), "next: stopped and item.stopped go together")
	c.uses("next.read", n.Read, None)
	c.require(c.pack.Calls[n.Read].ReadsMedia, "next.read: %q must be marked reads_media", n.Read)
	c.require(c.pack.Follows(Film) != nil && c.pack.Follows(TV) != nil, "next needs follow for film and tv, which says whether somebody asked for something new")
}

func (c *checker) keeps() {
	c.require(len(c.pack.Keeps) == 0 || c.pack.Source.Streams() || c.pack.Job == StreamMount, "keeps is only for an app that streams films")
	for i, k := range c.pack.Keeps {
		where := fmt.Sprintf("keeps[%d]", i)
		c.require(k.For != nil || k.Fleeting, "%s: say for how long, or that it is fleeting", where)
		c.require((k.Call == "") == (len(k.Only) == 0), "%s: call and only go together", where)
		if k.Call != "" {
			c.looks(where+".call", k.Call)
		}
		c.tests(where+".only", k.Only)
		for j, s := range k.Set {
			c.setting(fmt.Sprintf("%s.set[%d]", where, j), k, s)
			c.require(s.Is != "", "%s.set[%d]: is is missing", where, j)
		}
		if k.For != nil {
			c.setting(where+".for", k, *k.For)
			c.require(k.For.Is == "", "%s.for can't have is", where)
		}
	}
}

func (c *checker) setting(where string, k Keep, s Setting) {
	c.require(len(s.In) == 0 || s.At == "", "%s: set in or at, not both", where)
	c.require(len(s.In) > 0 || s.At != "" || s.Usual != "", "%s needs in, at or usual", where)
	c.require(s.At == "" || k.Call != "", "%s: at needs a call", where)
	c.require(s.Unit == "" || s.At != "", "%s: unit goes with at", where)
	places := slices.Clone(s.In)
	for i := range places {
		if places[i].File != "" {
			places[i].Flag = "" // The text in the file can have flags too.
		}
	}
	c.places(where+".in", places)
}

// places checks sources that can also be a flag in the container's command.
func (c *checker) places(where string, sources []KeySource) {
	for i, source := range sources {
		where := fmt.Sprintf("%s[%d]", where, i)
		if source.Flag != "" && source.File == "" {
			c.require(source.Env == "", "%s: set flag or env, not both", where)
			continue
		}
		c.source(where, source)
	}
}

// looks checks that name is a call that changes nothing and can't cost money.
func (c *checker) looks(where, name string) {
	c.uses(where, name, None)
	c.require(!c.pack.Calls[name].ReadsMedia, "%s: %q reads media", where, name)
}

// explains checks that after names results that the app has.
func (c *checker) explains(where string, after []string) {
	for _, id := range after {
		c.require(slices.ContainsFunc(c.pack.Checks, func(k Check) bool { return k.ID == id }) ||
			slices.ContainsFunc(c.pack.Links, func(l Link) bool { return l.ReachID() == id }), "%s: after %q must name a check or a link", where, id)
	}
}

func (c *checker) backup() {
	b := c.pack.Backup
	c.require(len(b.Include) > 0, "backup.include is empty")
	for _, p := range slices.Concat(b.Include, b.Skip) {
		c.require(c.inFolders(p), "backup: %q is not inside run.folders", p)
	}
}

// uses checks that name is a listed call with the given effect.
func (c *checker) uses(where, name string, effect Effect) {
	call, ok := c.pack.Calls[name]
	c.require(ok, "%s: no call named %q", where, name)
	c.require(!ok || call.Effect == effect, "%s: %q must have effect %s", where, name, effect)
	c.require(!call.Page || effect == Change, "%s: %q is for a page, and only a step can read one", where, name)
}

func (c *checker) inFolders(p string) bool {
	if !cleanAbsolute(p) {
		return false
	}
	if c.pack.Run == nil {
		return false
	}
	for _, folder := range c.pack.Run.Folders {
		if p == folder || strings.HasPrefix(p, folder+"/") {
			return true
		}
	}
	return false
}

func cleanAbsolute(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p
}
