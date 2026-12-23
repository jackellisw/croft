package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Moving says which apps can leave a container that holds several, and what each needs.
type Moving struct {
	Several
	Apps []Mover
	Stay []Stayer
	// Shares are the folders of the old container that the new ones get, at the same places.
	Shares []docker.Mount
	// UID and GID own the settings, so they own the copies too.
	UID, GID int
	// No says why nothing can move. Command helps, if there is one that does.
	No, Command string
}

// A Mover is an app that can move.
type Mover struct {
	Held
	// Port is where it answers now. Outside is 0 if the old container doesn't
	// publish it, and IP is empty if other devices can open it.
	Port docker.Port
	// Entries give what the app has for the others their new addresses.
	Entries []Entry
	// Welcome makes the app answer to its new name, if it needs that.
	Welcome *Entry
}

// A Stayer is an app that can't move, and why, in a few words.
type Stayer struct {
	Pack pack.Pack
	Why  string
}

// A leaver is an app that Croft is still asking about.
type leaver struct {
	app
	folder  string
	why     string
	welcome *Entry
	uses    []use
}

// A use is an entry that leads to another app that could move, with the ID to.
// If it is off, that app can also stay. Then the entry stays as it is.
type use struct {
	to  string
	off bool
	// entry is nil if the address works from everywhere.
	entry *Entry
}

// FindMoving finds out what can move, as user uid. It asks the apps in the old
// container, and changes nothing.
func FindMoving(ctx context.Context, cfg Config, uid int) (Moving, error) {
	p, _, err := inStack(ctx, cfg)
	if err != nil {
		return Moving{}, err
	}
	m := Moving{Several: p.several(ctx)}
	if m.Container.Name == "" {
		return m, ctx.Err()
	}
	outside, err := cfg.Docker.Outside(ctx)
	if err != nil {
		return Moving{}, err
	}
	// An address can lead to a container that isn't in the stack.
	p.containers = append(p.containers, outside...)
	p.cfg.Keys = nil // Those are for whole containers.

	var why string
	if m.Shares, why = p.sharesLeft(ctx, m.Several); why == "" {
		why, m.Command = p.cantStop(m.Container)
	}
	leavers := p.leavers(ctx, m)
	for _, h := range m.Held {
		if h.Pack.Moves == nil {
			m.Stay = append(m.Stay, Stayer{h.Pack, "Croft can't move it yet"})
		}
	}
	for _, l := range leavers {
		if l.why != "" {
			m.Stay = append(m.Stay, Stayer{l.pack, l.why})
			continue
		}
		mover := Mover{Held: Held{l.pack, l.folder}, Welcome: l.welcome}
		for _, u := range l.uses {
			comes := slices.ContainsFunc(leavers, func(o *leaver) bool { return o.pack.ID == u.to && o.why == "" })
			if u.entry != nil && comes {
				mover.Entries = append(mover.Entries, *u.entry)
			}
		}
		mover.Port, _ = publishedAt(m.Container, l.port)
		m.Apps = append(m.Apps, mover)
	}
	slices.SortStableFunc(m.Stay, func(a, b Stayer) int { return strings.Compare(a.Pack.Name, b.Pack.Name) })
	m.Stay = slices.CompactFunc(m.Stay, func(a, b Stayer) bool { return a.Pack.ID == b.Pack.ID })
	if why == "" && len(m.Apps) > 0 {
		m.UID, m.GID, why = p.ownerOf(ctx, m.Apps, uid)
	}
	if m.No = why; why == "" && len(m.Apps) == 0 {
		m.No = "None of its apps can move yet."
	}
	return m, ctx.Err()
}

// cantStop says why Croft can't stop the old container and start it again as it was.
func (p planner) cantStop(c docker.Container) (why, command string) {
	switch {
	case c.State.Paused || c.State.Restarting:
		return "It isn't running well now. Fix that first.", ""
	case c.GoesAway:
		return "Docker deletes it when it stops.", ""
	case c.Always:
		return "Docker would start it again by itself.", "docker update --restart unless-stopped " + c.Name
	case c.NetworkOf != "":
		return "It uses the network of another container.", ""
	}
	for _, other := range p.containers {
		if usesNetwork(other, c) {
			return "Container " + other.Name + " uses its network.", ""
		}
	}
	inside, err := p.cfg.ContainerMounts(c.State.Pid)
	if err != nil {
		return "Croft can't tell whether a mount is made inside it.", ""
	}
	for _, e := range inside {
		if !e.FUSE() {
			continue
		}
		if !slices.ContainsFunc(p.table, func(own mounts.Entry) bool { return own.Device == e.Device }) {
			return "A mount is made inside it, and that would be gone.", ""
		}
		// Here the machine sees a mount too, whoever made it.
		if slices.ContainsFunc(c.Mounts, func(m docker.Mount) bool {
			return (m.Propagation == "shared" || m.Propagation == "rshared") && within(e.Path, m.Destination)
		}) {
			return "The mount at " + e.Path + " could be made inside it, and then it would be gone.", ""
		}
	}
	return "", ""
}

// composePath keeps out what has a meaning in a Compose file, such as ":" and "$".
var composePath = regexp.MustCompile(`^(/[A-Za-z0-9_.@+][A-Za-z0-9_.@+ -]*)+$`)

// sharesLeft returns the shares that the new containers can have. One that holds
// an app's settings isn't one of them, because then something could change them.
func (p planner) sharesLeft(ctx context.Context, s Several) (left []docker.Mount, why string) {
	for _, m := range s.Container.Mounts {
		holds := func(h Held) bool { return within(h.Folder, m.Source) || within(m.Source, h.Folder) }
		covers := func(h Held) bool { return h.Pack.Moves != nil && within(m.Destination, h.Pack.Moves.To) }
		if m.Name != "" || ofSystem(m) || slices.ContainsFunc(s.Held, holds) || slices.ContainsFunc(s.Held, covers) ||
			!composePath.MatchString(m.Source) || !composePath.MatchString(m.Destination) {
			continue
		}
		switch p.cfg.Probe(ctx, m.Source) {
		case mounts.Live, mounts.Denied: // Docker can open a folder that Croft can't.
			left = append(left, m)
		case mounts.Failed: // It is a file.
		default:
			return nil, "The folder " + m.Source + " doesn't open."
		}
	}
	return left, ""
}

// ownerOf returns the user and group that own the settings. The new apps run as
// those, and Croft has to be the same user to give them their files.
func (p planner) ownerOf(ctx context.Context, apps []Mover, uid int) (user, group int, why string) {
	for i, a := range apps {
		owner, state := p.cfg.Owner(ctx, a.Folder)
		switch {
		case state != mounts.Live:
			return 0, 0, "Croft can't look at " + a.Folder + "."
		case owner.UID != uid:
			return 0, 0, fmt.Sprintf("The settings belong to user %d, and Croft runs as user %d.", owner.UID, uid)
		case i > 0 && owner.GID != group:
			return 0, 0, "The settings belong to more than one group."
		}
		user, group = owner.UID, owner.GID
	}
	return user, group, ""
}

// publishedAt finds the port on this machine that leads to one inside c. The
// second answer is false if c offers it at some other address than all or 127.0.0.1.
func publishedAt(c docker.Container, inside int) (docker.Port, bool) {
	if c.HostNetwork {
		return docker.Port{Outside: inside, Inside: inside}, true
	}
	best, plain := docker.Port{Inside: inside}, true
	for _, o := range c.Published {
		if o.Inside != inside {
			continue
		}
		ip := net.ParseIP(o.IP)
		switch {
		case o.IP == "":
			return o, true
		case ip != nil && ip.IsLoopback():
			best = o
		default:
			plain = false
		}
	}
	return best, plain
}

// leavers asks every app that could move what it uses.
func (p planner) leavers(ctx context.Context, m Moving) []*leaver {
	old := m.Container
	var all []*leaver
	inside := p
	inside.apps, inside.clients = nil, map[string]*client{}
	for _, h := range m.Held {
		if h.Pack.Moves == nil {
			continue
		}
		if i := slices.IndexFunc(all, func(l *leaver) bool { return l.pack.ID == h.Pack.ID }); i >= 0 {
			all[i].why = "There are two of it"
			continue
		}
		// In a container of its own, the app's settings would be here.
		c := old
		c.Name = h.Pack.ID
		c.Mounts = append([]docker.Mount{{Source: h.Folder, Destination: h.Pack.Moves.To, RW: true}}, old.Mounts...)
		a := app{container: c, pack: h.Pack, name: h.Pack.Name}
		l := &leaver{app: a, folder: h.Folder}
		// Croft copies only from real folders, and the table of mounts has those too.
		if real, err := filepath.EvalSymlinks(h.Folder); err == nil {
			l.folder = real
		}
		all = append(all, l)
		inside.apps = append(inside.apps, a)
	}
	inside.findPorts(ctx)
	var asked sync.WaitGroup
	for i, l := range all {
		l.app = inside.apps[i]
		inside.clients[l.container.Name] = inside.newClient(l.app)
	}
	for _, l := range all {
		if l.why == "" {
			asked.Go(func() { inside.ask(ctx, l, m) })
		}
	}
	asked.Wait()
	// An app that uses one that stays has to stay too, and so on.
	for again := true; again; {
		again = false
		for _, l := range all {
			for _, u := range l.uses {
				i := slices.IndexFunc(all, func(o *leaver) bool { return o.pack.ID == u.to })
				if l.why == "" && !u.off && all[i].why != "" {
					l.why, again = "It uses "+all[i].pack.Name+", which stays", true
				}
			}
		}
	}
	return all
}

const (
	noAnswer  = "It doesn't answer with its own key"
	notClear  = "Croft can't read all of its settings"
	unknownIn = "It uses something else in the old one"
)

// ask fills in what an app uses, or why it has to stay.
func (p planner) ask(ctx context.Context, l *leaver, m Moving) {
	a := l.app
	c := p.clients[a.container.Name]
	if l.why = p.cantCopy(l.folder); l.why != "" {
		return
	}
	for _, name := range ownVariables(a.pack) {
		if a.container.Env[name] != "" {
			l.why = "Some of its settings are variables of the old one"
			return
		}
	}
	if yes, unsure := p.inDatabase(ctx, a); yes || unsure {
		l.why = map[bool]string{true: "Its data is in a database", false: notClear}[yes]
		return
	}
	if _, plain := publishedAt(m.Container, a.port); !plain {
		l.why = "It answers at only one address of this machine"
		return
	}
	if !c.key(ctx).own {
		l.why = noAnswer
		return
	}
	asked := func(call string) (any, bool) {
		doc, failed := c.askSettings(ctx, a.pack.Calls[call])
		return doc, failed == nil
	}
	doc, ok := asked(a.pack.Moves.Version.Call)
	if !ok {
		l.why = noAnswer
		return
	}
	now := dotted.FindStringSubmatch(textAt(doc, a.pack.Moves.Version.At))
	switch {
	case now == nil:
		l.why = "Croft can't tell which version it is"
		return
	case newerThan(now[1], a.pack.Run.Version):
		l.why = "It is newer than the one Croft starts"
		return
	}
	for _, n := range a.pack.Needs {
		if n.Where != nil && l.why == "" {
			doc, ok := asked(n.Where.Call)
			l.why = p.usable(ctx, a, m, doc, ok, pack.Used{Where: *n.Where, Shared: true}, true)
		}
	}
	for _, u := range a.pack.Moves.Folders {
		if l.why == "" {
			doc, ok := asked(u.Call)
			l.why = p.usable(ctx, a, m, doc, ok, u, false)
		}
	}
	for _, j := range a.pack.Moves.Joins {
		if l.why == "" {
			doc, ok := asked(j.Call)
			l.why = p.join(l, m, j, doc, ok)
		}
	}
	if w := a.pack.Moves.Welcome; w != nil && l.why == "" {
		doc, ok := asked(w.Call)
		l.welcome, ok = welcome(a, *w, doc, ok)
		if !ok {
			l.why = notClear
		}
	}
	if l.why == "" && c.denied.Load() {
		l.why = noAnswer
	}
}

// cantCopy says why Croft can't copy a folder with settings whole, or "".
func (p planner) cantCopy(folder string) string {
	switch {
	case !copyable(folder):
		return "Its folder has an odd name"
	case slices.ContainsFunc(p.table, func(e mounts.Entry) bool { return within(e.Path, folder) && path.Clean(e.Path) != path.Clean(folder) }):
		return "Something else is mounted in its settings"
	}
	return ""
}

// ownVariables lists the variables that hold one of the app's own settings.
func ownVariables(p pack.Pack) []string {
	return slices.DeleteFunc(variables([]pack.Pack{p}), func(name string) bool {
		return name == p.Recognise.VersionEnv || slices.Contains(p.Run.UserEnv, name)
	})
}

// newerThan compares two versions by their numbers.
func newerThan(a, b string) bool {
	numbers := func(text string) []int {
		var list []int
		text, _, _ = strings.Cut(text, "-")
		for part := range strings.SplitSeq(text, ".") {
			n, _ := strconv.Atoi(part)
			list = append(list, n)
		}
		return list
	}
	return slices.Compare(numbers(a), numbers(b)) > 0
}

// usable says why a new container couldn't use the folders in an answer, or "".
// open means that they also have to open now.
func (p planner) usable(ctx context.Context, a app, m Moving, doc any, ok bool, u pack.Used, open bool) string {
	items := []any{doc}
	if ok && u.Each != "" {
		items, ok = list(doc, u.Each)
	}
	if !ok {
		return notClear
	}
	old := app{container: m.Container}
	for _, item := range items {
		folders, ok := texts(item, u.Paths)
		if !ok {
			return notClear
		}
		for _, folder := range folders {
			switch {
			case folder == "":
				continue
			case !path.IsAbs(folder) && (u.Shared || !within(path.Join("/", "in", folder), "/in")):
				return "Its downloads are with its settings"
			case !path.IsAbs(folder):
				continue
			}
			host, _ := old.hostPath(folder)
			share, _ := old.mountFor(folder)
			if !slices.Contains(m.Shares, share) {
				return shorten(clean(folder)) + " is only in the old one"
			}
			if open && p.cfg.Probe(ctx, host) != mounts.Live {
				return shorten(clean(folder)) + " doesn't open"
			}
			link, state := p.cfg.FirstLink(ctx, host)
			if target := link.Target; state == mounts.Live && path.IsAbs(target) {
				if there, _ := old.mountFor(target); !slices.Contains(m.Shares, there) {
					return shorten(clean(folder)) + " leads to a folder that isn't shared"
				}
			}
		}
	}
	return ""
}

// join goes through one list of other apps. It notes what gets another address,
// and says why the app has to stay if one of them can't.
func (p planner) join(l *leaver, m Moving, j pack.Join, doc any, ok bool) string {
	items, isList := list(doc, j.Each)
	if !ok || !isList {
		return notClear
	}
	for _, item := range items {
		off := len(j.Unless) > 0 && all(j.Unless, item) == yes || len(j.Only) > 0 && all(j.Only, item) == no
		found, why := p.joinOne(l.app, m, j, item)
		if why != "" && !off {
			return why
		}
		if found.off = off; found.to != "" && why == "" {
			l.uses = append(l.uses, found)
		}
	}
	return ""
}

// joinOne finds out where one entry leads. The answer is empty if that isn't an app that could move.
func (p planner) joinOne(a app, m Moving, j pack.Join, item any) (found use, why string) {
	name := textAt(item, j.Name)
	is := func(at, value string) pack.Test { return pack.Test{At: at, Is: value} }
	host, port, at := textAt(item, j.Host), 0, textAt(item, j.URL)
	if host == "" && at == "" {
		return use{}, "" // Nobody filled it in.
	}
	ok := true
	if j.URL != "" {
		host, port, ok = plainURL(at)
	} else {
		port, _ = strconv.Atoi(textAt(item, j.Port))
	}
	if !ok || name == "" {
		return use{}, notClear
	}
	to, why := p.leads(m, host, port)
	if to == nil || why != "" {
		return use{}, why
	}
	if j.Save == nil {
		if p.stays(host) {
			return use{to: to.pack.ID}, ""
		}
		return use{}, "It uses " + to.pack.Name + " at an address that Croft can't change"
	}
	named := is(j.Name, name)
	same, next := []pack.Test{named}, []pack.Test{named}
	if j.URL != "" {
		same, next = append(same, is(j.URL, at)), append(next, is(j.URL, readdress(at, *to)))
	} else {
		same = append(same, is(j.Host, host), is(j.Port, strconv.Itoa(port)))
		next = append(next, is(j.Host, to.pack.ID), is(j.Port, strconv.Itoa(to.port)))
	}
	if own := textAt(item, j.Own); own != "" {
		host, port, ok := plainURL(own)
		if !ok {
			return use{}, notClear
		}
		me, why := p.leads(m, host, port)
		if why != "" {
			return use{}, why
		}
		if me != nil && me.pack.ID == a.pack.ID {
			same, next = append(same, is(j.Own, own)), append(next, is(j.Own, readdress(own, *me)))
		}
	}
	call, save := a.pack.Calls[j.Call], a.pack.Calls[j.Save.Call]
	return use{to: to.pack.ID, entry: &Entry{
		App: a.name, What: clean(name), List: call.Address(), None: call.None, Each: j.Each, Named: &named,
		Same: same, To: next, Put: save.Put, PutQuery: save.Query, Without: j.Save.Without,
	}}, ""
}

// stays reports whether host is this machine, as its own network knows it. The
// ports there stay the same.
func (p planner) stays(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && !ip.IsLoopback() && p.thisMachine(ip)
}

// plainURL takes an address apart. It is no good to Croft with a login or a
// key in it, because a plan must never hold one.
func plainURL(address string) (host string, port int, ok bool) {
	if u, err := url.Parse(address); err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", 0, false
	}
	return splitURL(address)
}

// readdress returns the address with another app in it, and the rest as it was.
func readdress(address string, to app) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	return strings.Replace(address, u.Host, net.JoinHostPort(to.pack.ID, strconv.Itoa(to.port)), 1)
}

// leads finds the app inside the old container that an address leads to. It is
// nil if the address leads somewhere that a new container can reach too. If
// it can't, why says so.
func (p planner) leads(m Moving, host string, port int) (to *app, why string) {
	old := m.Container
	ip := net.ParseIP(host)
	r := p.route(old, host, port)
	switch {
	case r.to != nil && r.to.ID == old.ID:
		for i, a := range p.apps {
			if a.port == r.port {
				return &p.apps[i], ""
			}
		}
		for _, h := range m.Held {
			if h.Pack.API != nil && h.Pack.Run != nil && h.Pack.Run.Ports[h.Pack.API.Port] == r.port {
				return nil, "It uses " + h.Pack.Name + ", which stays"
			}
		}
		return nil, unknownIn
	case p.stays(host):
		return nil, ""
	case r.to != nil:
		return nil, "It uses container " + r.to.Name + ", which it can't reach from a new one"
	case host == "localhost" || ip != nil && ip.IsLoopback():
		return nil, unknownIn
	case old.ExtraHosts[strings.ToLower(host)] != "" || ip == nil && !strings.Contains(host, "."):
		return nil, "Croft can't tell where " + shorten(clean(host)) + " is"
	}
	return nil, ""
}

// welcome is the entry that adds the app's new name to the ones it answers to.
func welcome(a app, w pack.Welcome, doc any, ok bool) (*Entry, bool) {
	names, isList := list(doc, w.Each)
	if !ok || !isList {
		return nil, false
	}
	if slices.Contains(names, any(a.pack.ID)) {
		return nil, true
	}
	add, get := a.pack.Calls[w.Add], a.pack.Calls[w.Call]
	body := map[string]any{}
	for field, value := range add.Body {
		if body[field] = value; value == pack.AllNames {
			body[field] = strings.Join(append(every(names, ""), a.pack.ID), ", ")
		}
	}
	text, err := json.Marshal(body)
	return &Entry{
		App: a.name, What: "the name " + a.pack.ID, Post: add.Post, Query: add.Query, Body: text, Form: add.Form,
		List: get.Address(), None: get.None, Each: w.Each, Same: []pack.Test{{At: ".", Is: a.pack.ID}},
	}, err == nil
}
