package setup

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// written is what Croft notes in the Compose file, to read the stack back from it.
type written struct {
	Wanted `yaml:",inline"`
	// Ports are the ports on this machine, by app and name.
	Ports map[string]int `yaml:"ports"`
	// Logins are the apps whose first login Croft makes.
	Logins []string `yaml:"logins,omitempty"`
	// Owners are the apps that belong to the person's account at the app's maker.
	Owners []string `yaml:"owners,omitempty"`
}

// ErrNotOurs means that Croft can't build on a Compose file.
var ErrNotOurs = errors.New("croft didn't write it, or someone has changed it since")

// Written reads a stack back from the Compose file that Croft wrote for it.
func Written(file []byte, packs []pack.Pack) (Stack, error) {
	if !engine.Sealed(file) {
		return Stack{}, ErrNotOurs
	}
	var all struct {
		Croft    written `yaml:"x-croft"`
		Services map[string]struct {
			Image     string   `yaml:"image"`
			Container string   `yaml:"container_name"`
			Ports     []string `yaml:"ports"`
		} `yaml:"services"`
	}
	if err := yaml.Load(file, &all); err != nil {
		return Stack{}, err
	}
	s, err := check(all.Croft.Wanted, packs)
	if err != nil {
		return Stack{}, err
	}
	s.text, s.outside, s.images, s.names = string(file), all.Croft.Ports, map[string]string{}, map[string]string{}
	s.logins, s.owners = all.Croft.Logins, all.Croft.Owners
	var ports []string
	for id, service := range all.Services {
		s.images[id], s.names[id] = service.Image, service.Container
		ports = append(ports, service.Ports...)
	}
	s.readOpen(ports)
	return s, nil
}

// Work is everything it takes to get from one stack to another, and back.
type Work struct {
	// Title says what it is for, and Say what the user should know about it.
	Title, Say string
	Steps      []engine.Step
	Back       []engine.Return
	// Undo says what going back does. Done and Undone are true after each.
	Undo, Done, Undone string
	// Whole means that a step which doesn't work takes back all the others, even
	// one that the rest of the stack works without.
	Whole bool
	// Costs is what the user loses by going back, if anything.
	Costs string
	// Finish lists what is left for the user to do.
	Finish []string
	// Ports says where each app answers on this machine.
	Ports []Port
}

// Now is what Croft found on this machine.
type Now struct {
	// Containers says for each container of this stack whether it runs.
	Containers map[string]bool
	// Names are the names of all other containers, and Ports the ports on this
	// machine that something else has.
	Names map[string]bool
	Ports map[int]bool
	// Used reports whether there is something in a folder.
	Used func(folder string) bool
	// Read returns what is in a file, and nil if there is none.
	Read func(file string) ([]byte, error)
	// Has reports whether Docker has an image already, and SignIns how it can
	// get one that isn't public.
	Has     func(image string) bool
	SignIns engine.SignIns
	// Unfinished means that Croft built this stack, and stopped before the steps
	// that wait for a new app.
	Unfinished bool
}

// allRun reports whether every container of the stack runs.
func (s *Stack) allRun(now Now) bool {
	return s != nil && !slices.ContainsFunc(s.Containers(), func(name string) bool { return !now.Containers[name] })
}

// runs reports whether any container of the stack is there. If the apps never
// started, or an undo took them away, only the file is left.
func (s *Stack) runs(now Now) bool {
	return s != nil && slices.ContainsFunc(s.Containers(), func(name string) bool { _, there := now.Containers[name]; return there })
}

// Settle gives the stack its names, versions and ports on this machine. old is
// what the Compose file says now, if Croft wrote one.
func (s *Stack) Settle(old *Stack, now Now) {
	s.busy = now.Ports
	s.join(old)
	s.addOwners(old, now)
	s.addLogins(old)
	s.addJoins(old)
	s.wait(old, old.runs(now))
	if old == nil {
		return
	}
	s.wanted.Speed = cmp.Or(s.wanted.Speed, old.wanted.Speed)
	if s.keeper() != nil {
		s.wanted.Quality = cmp.Or(s.wanted.Quality, old.wanted.Quality)
	}
	s.wanted.Language = cmp.Or(s.wanted.Language, old.wanted.Language)
	s.wanted.Moved = cmp.Or(s.wanted.Moved, old.wanted.Moved) // Without these shares, the apps would lose their films.
	if old.wanted.Trial.in(s.wanted.Apps) {
		s.wanted.Trial = old.wanted.Trial // Without it, history could go the wrong way.
	}
	// An app that is there keeps its version, its name and its ports. Another
	// version needs a copy of its settings first, and that is what an update does.
	s.images, s.names, s.outside = old.images, maps.Clone(old.names), maps.Clone(old.outside)
	if !old.runs(now) { // Something else may have taken these in the meantime.
		maps.DeleteFunc(s.names, func(_, name string) bool { return now.Names[name] })
		maps.DeleteFunc(s.outside, func(_ string, port int) bool { return now.Ports[port] })
	}
}

// Work plans the way to s. old is what the Compose file says now, if Croft wrote one.
func (s Stack) Work(old *Stack, now Now) (Work, error) {
	was, runs := "", old.runs(now)
	s.Settle(old, now)
	if err := errors.Join(s.clash(old), s.settled(old)); err != nil {
		return Work{}, err
	}
	if s.wanted.Trial != nil && len(s.only) == 0 && (old == nil || old.wanted.Trial == nil) {
		return Work{}, errors.New("croft starts a trial only from its page, because you type a login for it. Take trial out of croft.yaml")
	}
	if s.goesOn && !now.Unfinished {
		return Work{}, fmt.Errorf("you're trying %s already", s.app(s.wanted.Trial.With).Name)
	}
	if old != nil {
		old.home = s.home // Nobody writes that down, so both have the one of today.
		if old.UID != s.UID || old.GID != s.GID {
			return Work{}, fmt.Errorf("the files in %s belong to user %d:%d. Croft can't give them to another one", s.Folder, old.UID, old.GID)
		}
		if was = old.text; !old.runs(now) {
			old = nil
		}
	}
	file, err := s.Compose()
	if err != nil {
		return Work{}, err
	}
	text := string(file)
	links, err := s.entries()
	if err != nil {
		return Work{}, err
	}
	logins, err := s.firstLogins()
	if err != nil {
		return Work{}, err
	}
	// If nothing else changes, the others count as done after they were in a plan once.
	var done []engine.Step
	if old != nil && (old.trial() != nil || was != text && !now.Unfinished) { // Nobody can start a trial before all this is done.
		if done, err = old.late(nil); err != nil {
			return Work{}, err
		}
	}
	late, err := s.late(done)
	if err != nil {
		return Work{}, err
	}
	knows := links // A trial leaves alone what the others know about each other.
	if t := s.wanted.Trial; t != nil && (old == nil || old.wanted.Trial == nil || was == text || now.Unfinished) {
		more, err := s.history()
		if err != nil {
			return Work{}, err
		}
		if len(s.only) > 0 || s.goesOn { // The mounts are there already, so only the new server's films take time.
			links = append(atOnce(late), slices.DeleteFunc(slices.Clone(links), func(step engine.Step) bool { return !s.new(step) })...)
			late = nil
		}
		late = append(late, more...)
	}
	if s.stops || s.opens && !now.Unfinished { // Nothing else about the apps changes.
		links, late = nil, nil
	}
	// The apps open after the steps that could be cut off by their restart, and
	// before anything that can take long or waits for a person.
	opening, err := s.opening(false)
	if err != nil {
		return Work{}, err
	}
	later, err := s.opening(true)
	if err != nil {
		return Work{}, err
	}
	logins, links, late, err = s.afterOwner(logins, links, late, s.opensUp(later), now)
	if err != nil {
		return Work{}, err
	}
	opens := slices.Concat(opening.Ports(), later.Ports())
	if was == text && now.Unfinished && old.allRun(now) && len(s.typedIn) == 0 && len(late) > 0 && (s.signs || len(opening.Gates) == 0) {
		return Work{
			Title: "Finish the setup of the stack in " + s.Folder + ".", Steps: late, Done: "Your apps are running.", Ports: s.Ports(),
			Undo: "There is nothing to undo here. To take the whole stack away, run: croft undo",
		}, nil
	}
	w := Work{Whole: len(s.only) > 0, Title: "Build a new stack in " + s.Folder + ".", Done: cmp.Or(s.done, "Your apps are running."), Ports: s.Ports()}
	var before []engine.Step
	if old != nil {
		if before, err = old.entries(); err != nil {
			return Work{}, err
		}
		w.Title, w.Say = s.differs(*old, text)
	}
	w.Title = cmp.Or(s.title, w.Title)
	notes := slices.Concat(s.dangers(), s.older(old, now), s.aboutAccounts(runs), s.aboutOpening(), s.aboutUnheld(old, links))
	if old != nil && old.wanted.pace() != s.wanted.pace() {
		notes = append(notes, "The new speed is only for apps that you add. For the others, choose it on the Performance page.")
	}
	do := func(step engine.Step) { w.Steps = append(w.Steps, step) }
	added := without(s.Apps, old)
	if was == text && (old == nil || !s.opens) {
		added = s.Apps // The last try may have stopped halfway.
	}
	shares, err := s.sharings(added)
	if err != nil {
		return Work{}, err
	}
	notes = append(notes, s.aboutQuality(old, shares)...)

	// Apps that run need nothing new to open, so one start at the end is enough.
	onlyOpens := s.opens && !now.Unfinished && old.allRun(now)
	if !onlyOpens {
		do(engine.Step{Do: engine.MakeFolders, Folders: &engine.Folders{In: s.Folder, Paths: s.folders(), Private: []string{s.Folder + settings}, UID: s.UID, GID: s.GID}})
	}
	if err := s.unanswered(added, now); err != nil {
		return Work{}, err
	}
	if w.Finish, err = s.finish(added); err != nil {
		return Work{}, err
	}
	w.Finish = append(w.Finish, s.leftToShare(old, added, shares)...)
	for _, p := range added {
		step, needed, err := s.download(p, now)
		if err != nil {
			return Work{}, err
		}
		if needed {
			do(step)
		}
	}
	for _, p := range s.Apps {
		if onlyOpens {
			break
		}
		fresh, err := s.fresh(p, now)
		if err != nil {
			return Work{}, err
		}
		if len(p.Run.Asks) > 0 && !fresh {
			if slices.ContainsFunc(p.Run.Asks, s.told) || p.Run.Also != nil && s.answered(pack.UsenetProvider) {
				notes = append(notes, p.Name+" has its settings from before, and Croft leaves them as they are. What you typed for it changes nothing.")
			}
			continue
		}
		if err := errors.Join(s.typedFiles(p, now, do), s.firstFiles(p, do)); err != nil {
			return Work{}, err
		}
	}
	w.Say = strings.TrimSpace(strings.Join(append([]string{w.Say}, notes...), " "))
	// The apps that stay learn first what goes away or moves, while they still answer.
	var restore []engine.Return
	moved := map[string]bool{}
	tell := func(there engine.Step, back ...engine.Step) error {
		if !now.Containers[there.Container] {
			return fmt.Errorf("container %s isn't running, and Croft has to change its settings for %s. Start it first", there.Container, there.Entry.What)
		}
		do(there)
		for _, step := range back {
			restore = append(restore, engine.Return{Step: step, From: len(w.Steps)})
		}
		return nil
	}
	had, has := before, knows
	if old != nil {
		more, err := old.beside()
		if err != nil {
			return Work{}, err
		}
		had = slices.Concat(before, more)
		if more, err = s.beside(); err != nil {
			return Work{}, err
		}
		has = slices.Concat(knows, more)
	}
	for _, step := range gone(had, has, s) {
		there, back, again := step, step, *step.Entry
		there.Do, back.Do, again.Again, back.Entry = engine.Remove, engine.Add, true, &again
		all := []engine.Step{back}
		if step.Do == engine.Hold {
			all = append(all, step)
		}
		if to := successor(links, step); to != nil {
			move := *step.Entry
			move.To = to.Entry.Same
			back.Entry = new(move.Back())
			there.Do, back.Do, there.Entry = engine.Move, engine.Move, &move
			moved[pair(step)] = true
			all = []engine.Step{back}
		}
		if err := tell(there, all...); err != nil {
			return Work{}, err
		}
	}
	if old != nil {
		drops, err := s.drops(old)
		if err != nil {
			return Work{}, err
		}
		for _, step := range drops {
			if err := tell(step); err != nil {
				return Work{}, err
			}
		}
	}
	for _, step := range links {
		if there, back, ok := held(before, step); ok {
			if err := tell(there, back); err != nil {
				return Work{}, err
			}
		}
	}
	write := func(old, text string, ports ...string) engine.Step {
		return engine.Step{Do: engine.WriteFile, File: &engine.File{Path: s.File(), Old: old, Text: text, UID: s.UID, GID: s.GID, Ports: ports}}
	}
	if w.Whole {
		w.Steps = append(w.Steps, s.cleared(now)...)
	}
	list := func(step engine.Step) {
		do(step)
		if s.wanted.Trial != old.trial() && step.File.Old != "" {
			back := *step.File
			back.Old, back.Text = back.Text, back.Old
			restore = append(restore, engine.Return{Step: engine.Step{Do: engine.WriteFile, File: &back}, From: len(w.Steps)})
		}
	}
	if err := s.keepList(now, list); err != nil {
		return Work{}, err
	}
	do(write(was, text))
	replaced := len(w.Steps)
	up := engine.Step{Do: engine.ComposeAll, Compose: s.compose()}
	if !onlyOpens {
		do(up)
	}
	running := len(w.Steps)
	w.Steps = append(w.Steps, logins...)
	if old == nil || was != text { // Otherwise the apps ran before, and people may have chosen something else.
		for _, p := range added {
			if s.wanted.Speed != "" {
				w.Steps = append(w.Steps, engine.TuneNew(p, s.container(p), s.wanted.Speed)...)
			}
		}
	}
	// The apps that ask for films pick one of these profiles when Croft connects them.
	w.Steps = append(w.Steps, shares...)
	w.Steps = append(w.Steps, s.opensUp(opening)...)
	opened := len(w.Steps)
	for _, step := range links {
		if same(before, step) || moved[pair(step)] {
			step.Entry.Again = true
		}
		if was := earlier(before, step); step.Do == engine.Hold && (was == nil || was.Do != engine.Hold) || s.unheld(step) {
			continue // It has the tag now, or was never there.
		}
		do(step)
	}
	for _, step := range late {
		do(step)
	}

	switch {
	case old == nil:
		w.Back = []engine.Return{{Step: engine.Step{Do: engine.ComposeDown, Compose: s.compose(), File: &engine.File{Path: s.File(), Old: text, Text: text, Ports: opens}}, From: running}}
		w.Undo = "To take the stack away again, run: croft undo. Everything in " + s.Folder + " stays, with the settings and films in it."
		w.Undone = "The apps are gone. Everything in " + s.Folder + " is still there."
	case was == text && len(opening.Gates) > 0:
		w.Back = []engine.Return{{Step: write(text, was, opens...), From: opened - 1}, {Step: up, From: opened - 1}}
		w.Undo, w.Undone = closesAgain, "Only the server itself can open these apps again."
	case was == text:
		w.Undo = "There is nothing to undo. This only makes sure that everything is as croft.yaml says."
	default:
		for i, step := range w.Steps {
			if step.Do == engine.Add && !step.Entry.Again && !leaves(step.Container, s, *old) && step.Entry.Removable() {
				step.Do = engine.Remove
				w.Back = append(w.Back, engine.Return{Step: step, From: i + 1})
			}
		}
		w.Back = append(w.Back, engine.Return{Step: write(text, was, opens...), From: replaced}, engine.Return{Step: up, From: replaced})
		w.Back = append(w.Back, restore...)
		w.Undo = "To go back, run: croft undo. Croft deletes no films, and no settings folder, not even that of an app that goes away."
		if slices.ContainsFunc(w.Steps, func(step engine.Step) bool { return step.Do == engine.Remove }) {
			w.Undo += " What Croft removes from an app comes back with Croft's own settings, not with yours."
		}
		if gone := s.dropped(); len(gone) > 0 {
			w.Undo += " Croft keeps no logins, so it can't put " + addresses(gone) + " back. You would add that in the apps again."
		}
		if len(shares) > 0 {
			w.Undo += " Quality profiles that an app got from " + s.keeper().Name + " stay in it."
		}
		if slices.ContainsFunc(logins, func(step engine.Step) bool { return step.Entry != nil }) {
			w.Undo += " A login that Croft set stays in its app."
		}
		w.Costs = noFilms(streaming(without(s.Apps, old)))
		w.Undone = "The stack is as it was. Your croft.yaml still asks for the change, so take it out there too."
		if s.wanted.Trial != old.trial() {
			w.Undone = "The stack is as it was."
		}
		if s.opens {
			w.Undo, w.Undone = closesAgain, "Only the server itself can open these apps again. Your croft.yaml still asks for the change, so take it out there too."
		}
	}
	return w, nil
}

const closesAgain = "To go back, run: croft undo. Only the server itself can open these apps then. A login that Croft set stays in its app."

func (s Stack) compose() *docker.Compose {
	return &docker.Compose{Project: Project, Dir: s.Folder, Files: []string{s.File()}}
}

// firstFiles writes the settings that an app needs before its first start.
func (s Stack) firstFiles(p pack.Pack, do func(engine.Step)) error {
	for _, g := range p.Run.Gives {
		if s.cameOver(p) {
			break
		}
		do(engine.Step{Do: engine.WriteFile, Container: s.container(p), File: &engine.File{
			Path: s.Folder + shared + "/" + g.Path, From: g.From, SHA256: g.SHA256, What: g.What, UID: s.UID, GID: s.GID,
		}})
	}
	for _, f := range p.Run.Files {
		values := s.values(p, nil)
		for _, q := range p.Run.Asks {
			for _, field := range q.Fields {
				if name := string(q.Ask) + "." + field.ID; values[name] == nil {
					values[name] = field.Usual // Only what can stay empty gets this far.
				}
			}
		}
		filled, err := engine.Fill(f.Text, values)
		if err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		if s.takesUsenetToo(p) {
			more, err := s.providersFor(p)
			if err != nil {
				return err
			}
			filled = fmt.Sprint(filled) + more
		}
		do(engine.Step{Do: engine.WriteFile, Container: s.container(p), File: &engine.File{
			Path: s.onMachine(p, f.Path), Text: fmt.Sprint(filled), UID: s.UID, GID: s.GID, Settings: true,
		}})
	}
	return nil
}

// differs says what changes between the old stack and s.
func (s Stack) differs(old Stack, text string) (title, say string) {
	if old.text == text {
		return "Make sure that the stack in " + s.Folder + " is as croft.yaml says.", ""
	}
	var parts, notes []string
	if added := without(s.Apps, &old); len(added) > 0 {
		parts = append(parts, "add "+names(added))
	}
	if removed := without(old.Apps, &s); len(removed) > 0 {
		parts = append(parts, "remove "+names(removed))
		if streams := streaming(removed); len(streams) > 0 {
			notes = append(notes, noFilms(streams))
		}
		notes = append(notes, "The settings of "+names(removed)+" stay in "+s.Folder+"/settings.")
		if loaders := slices.DeleteFunc(removed, func(p pack.Pack) bool { return p.Job != pack.DownloadClient }); len(loaders) > 0 {
			notes = append(notes, "What "+names(loaders)+" hasn't finished doesn't get into your library any more.")
		}
	}
	// stopped returns the apps that get no new downloads in a, and did in b.
	stopped := func(a, b Stack) []pack.Pack {
		return slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool {
			return !slices.Contains(a.paused, p.ID) || slices.Contains(b.paused, p.ID)
		})
	}
	if apps := stopped(s, old); len(apps) > 0 {
		users := slices.DeleteFunc(slices.Clone(s.Apps), func(p pack.Pack) bool {
			return !slices.ContainsFunc(p.Needs, func(n pack.Need) bool { return n.Job == pack.DownloadClient })
		})
		parts = append(parts, "send no new downloads to "+names(apps))
		notes = append(notes, "What "+names(apps)+" already has finishes, and still goes into your library. It is done when nothing from it is left in the queue of "+names(users)+".")
		if streams := streaming(apps); len(streams) > 0 {
			notes = append(notes, "Films that come through "+names(streams)+" still play until you take "+names(streams)+" out of apps.")
		}
	}
	if apps := stopped(old, s); len(apps) > 0 {
		parts = append(parts, "send new downloads to "+names(apps)+" again")
	}
	for _, a := range s.typedIn {
		if !slices.Contains(s.before[a.ask], a.at) {
			parts = append(parts, "add "+s.called(a))
		}
	}
	if gone := s.dropped(); len(gone) > 0 {
		parts = append(parts, "remove "+addresses(gone))
	}
	if len(parts) == 0 {
		return "Change the stack in " + s.Folder + ".", ""
	}
	return "Change the stack in " + s.Folder + ": " + strings.Join(parts, ", ") + ".", strings.Join(notes, " ")
}

// streaming returns the apps whose films are never on this machine.
func streaming(apps []pack.Pack) []pack.Pack {
	return slices.DeleteFunc(slices.Clone(apps), func(p pack.Pack) bool {
		return p.Source != pack.UsenetStreamed && p.Source != pack.Debrid && !slices.Contains(p.Provides, pack.Streams)
	})
}

// noFilms says what it means to lose apps that stream films.
func noFilms(apps []pack.Pack) string {
	if len(apps) == 0 {
		return ""
	}
	return "Films that come through " + names(apps) + " stop playing, because they were never saved on this machine. " +
		"Croft deletes nothing from your library, so the links to them stay there and lead nowhere, and your other apps can still list them as films that you have. " +
		"They play again if you add " + names(apps) + " again."
}

func names(apps []pack.Pack) string {
	var list []string
	for _, p := range apps {
		list = append(list, p.Name)
	}
	return strings.Join(list, " and ")
}

func addresses(accounts []account) string {
	var list []string
	for _, a := range accounts {
		list = append(list, a.at)
	}
	return strings.Join(list, " and ")
}

// without returns the apps that aren't in other.
func without(apps []pack.Pack, other *Stack) []pack.Pack {
	if other == nil {
		return apps
	}
	return slices.DeleteFunc(slices.Clone(apps), func(p pack.Pack) bool { return other.has(p.ID) })
}

func (s Stack) has(id string) bool {
	return slices.ContainsFunc(s.Apps, func(p pack.Pack) bool { return p.ID == id })
}

// leaves reports whether a container is only in one of the two stacks. What it
// has in it comes and goes with it.
func leaves(container string, a, b Stack) bool {
	return !slices.Contains(a.Containers(), container) || !slices.Contains(b.Containers(), container)
}

// beside lists the entries that Croft can take out again and that entries()
// leaves out: those that wait for an app, and the ones of a trial.
func (s Stack) beside() ([]engine.Step, error) {
	list, err := s.withs(true, "")
	if err != nil || s.wanted.Trial == nil {
		return list, err
	}
	of, with, err := s.servers()
	return append(list, of, with), err
}

// gone returns the entries that are in before and not in after, from apps that stay.
func gone(before, after []engine.Step, s Stack) []engine.Step {
	return slices.DeleteFunc(slices.Clone(before), func(step engine.Step) bool {
		return !slices.Contains(s.Containers(), step.Container) || !step.Entry.Removable() || same(after, step)
	})
}

// held returns the step that stops or allows new downloads, if that changes for
// an entry that is there, and the step back. The entry can move in between, so
// each step looks for it at its address of that moment.
func held(before []engine.Step, step engine.Step) (there, back engine.Step, ok bool) {
	was := earlier(before, step)
	if was == nil || was.Do == step.Do {
		return there, back, false
	}
	there, back = step, *was
	now, then := *step.Entry, *was.Entry
	if step.Do == engine.Hold {
		back.Do, then.Hold = engine.Release, now.Hold
	} else {
		there.Do, now.Hold = engine.Release, then.Hold
	}
	there.Entry, back.Entry = &now, &then
	return there, back, true
}

// pair names the two apps of a step. One app can be two download clients, and
// those have different names.
func pair(step engine.Step) string {
	return step.Container + " " + step.Entry.KeyOf + " " + step.Entry.What
}

// earlier returns the step for the same two apps in the stack from before.
func earlier(before []engine.Step, step engine.Step) *engine.Step {
	i := slices.IndexFunc(before, func(other engine.Step) bool {
		return step.Entry.KeyOf != "" && pair(other) == pair(step)
	})
	if i < 0 {
		return nil
	}
	return &before[i]
}

// successor returns the entry for the same app at its new address, if the app's pack says how to move one.
func successor(links []engine.Step, step engine.Step) *engine.Step {
	i := slices.IndexFunc(links, func(other engine.Step) bool {
		return step.Entry.Put != "" && step.Entry.KeyOf != "" && pair(other) == pair(step)
	})
	if i < 0 {
		return nil
	}
	return &links[i]
}

// older warns about new apps that find settings from an earlier time.
func (s Stack) older(old *Stack, now Now) []string {
	var notes []string
	for _, p := range without(s.Apps, old) {
		used := slices.ContainsFunc(slices.Collect(maps.Keys(p.Run.Folders)), func(name string) bool { return now.Used(s.settings(p, name)) })
		if s.images[p.ID] == "" && used {
			notes = append(notes, fmt.Sprintf("%s finds settings from before in %s. If an older version made them, this one changes them for good, and undo can't change them back. Copy the folder first if you need them.", p.Name, s.Folder+"/settings/"+p.ID))
		}
	}
	return notes
}

// same reports whether the list has the entry too.
func same(list []engine.Step, step engine.Step) bool {
	return slices.ContainsFunc(list, func(other engine.Step) bool {
		return other.Entry != nil && step.Entry != nil && other.Container == step.Container && other.Entry.List == step.Entry.List && reflect.DeepEqual(other.Entry.Same, step.Entry.Same)
	})
}
