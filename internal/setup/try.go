package setup

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// A Trial is in the stack while somebody tries another media server next to
// theirs. See docs/decisions/0046-try-another-media-server.md.
type Trial struct {
	// Of is the server that was there, With the one they try, and Helper the app
	// that copies the watch history. These are pack IDs.
	Of     string `yaml:"of"`
	With   string `yaml:"with"`
	Helper string `yaml:"helper"`
	// Main means that With is the main one now. History then goes both ways, and
	// before that only from Of to With.
	Main bool `yaml:"main,omitempty"`
}

func (t Trial) apps() []string { return []string{t.Of, t.With, t.Helper} }

// in reports whether the trial still makes sense with these apps.
func (t *Trial) in(apps []string) bool {
	return t != nil && !slices.ContainsFunc(t.apps(), func(id string) bool { return !slices.Contains(apps, id) })
}

func (s Stack) checkTrial() error {
	t := s.wanted.Trial
	if t == nil {
		return nil
	}
	if !t.in(s.wanted.Apps) {
		return errors.New("trial names an app that isn't in apps")
	}
	if s.app(t.Of).Job != pack.MediaServer || s.app(t.With).Job != pack.MediaServer || t.Of == t.With || s.app(t.Helper).History == nil {
		return errors.New("trial needs two media servers, and an app that copies watch history")
	}
	return nil
}

// App returns an app in the stack by the ID of its pack.
func (s Stack) App(id string) pack.Pack { return s.app(id) }

func (s Stack) app(id string) pack.Pack {
	if i := slices.IndexFunc(s.Apps, func(p pack.Pack) bool { return p.ID == id }); i >= 0 {
		return s.Apps[i]
	}
	return pack.Pack{}
}

// Trial is nil if nobody tries another media server.
func (s Stack) Trial() *Trial { return s.wanted.Trial }

// Main is the container of the media server that Croft goes by. It is empty if
// nobody tries another one, because then there is no choice.
func (s Stack) Main() string {
	switch t := s.wanted.Trial; {
	case t == nil:
		return ""
	case t.Main:
		return s.container(s.app(t.With))
	default:
		return s.container(s.app(t.Of))
	}
}

// CanTry says which server somebody could try another one next to, and why not
// if they can't.
func (s Stack) CanTry(packs []pack.Pack) (of, helper pack.Pack, err error) {
	servers := s.doing(pack.MediaServer)
	at := slices.IndexFunc(packs, func(p pack.Pack) bool { return p.History != nil && p.Starts() })
	switch {
	case at < 0:
		return of, helper, errors.New("croft knows no app that copies watch history")
	case len(servers) == 0:
		return of, helper, errors.New("there is no media server to compare with")
	case s.wanted.Moved != nil:
		return servers[0], packs[at], errors.New("these apps still use the folders from before they moved, and croft can't share those with a new one yet")
	case len(servers) > 1:
		return servers[0], packs[at], errors.New("you have two media servers already")
	case s.has(packs[at].ID):
		return servers[0], packs[at], fmt.Errorf("you have %s already, and croft would change what it copies. Remove it first", packs[at].Name)
	}
	return servers[0], packs[at], nil
}

// Try returns the stack with another media server next to the one that is there.
func (s Stack) Try(with string, packs []pack.Pack) (Stack, error) {
	if t := s.wanted.Trial; t != nil {
		if t.With != with {
			return Stack{}, fmt.Errorf("you're trying %s already. Stop that first", s.app(t.With).Name)
		}
		s.goesOn = true
		return s, nil
	}
	of, helper, err := s.CanTry(packs)
	if err != nil {
		return Stack{}, err
	}
	at := slices.IndexFunc(packs, func(p pack.Pack) bool { return p.ID == with })
	if at < 0 || !packs[at].Triable() || with == of.ID {
		return Stack{}, fmt.Errorf("croft can't set up %q next to another media server", with)
	}
	w := s.wanted
	w.Accounts = nil // Nobody chose others, so the ones that are there stay.
	w.Apps = append(slices.Clone(w.Apps), with, helper.ID)
	if w.Open != nil {
		w.Open = new(append(slices.Clone(*w.Open), with))
	}
	w.Trial = &Trial{Of: of.ID, With: with, Helper: helper.ID}
	next, err := New(w, packs)
	if err != nil {
		return Stack{}, err
	}
	next.expect()
	next.title, next.done = "Try "+packs[at].Name+" next to "+of.Name+".", packs[at].Name+" runs next to "+of.Name+"."
	return next, nil
}

// atOnce leaves out the steps that make folders in a mount, or wait for one.
func atOnce(steps []engine.Step) []engine.Step {
	return slices.DeleteFunc(steps, func(step engine.Step) bool { return step.Do == engine.WaitFor || step.Do == engine.MakeInMount })
}

// new reports whether a step is about one of the two apps that a trial adds.
// What the others know about each other is none of its business.
func (s Stack) new(step engine.Step) bool {
	t := s.wanted.Trial
	with, helper := s.app(t.With), s.app(t.Helper)
	return step.Container == s.container(with) || step.Container == s.container(helper) || step.Entry.KeyOf == s.container(with)
}

// Tells lists the steps that make other apps tell a media server about new
// films, for each app that can.
func (s Stack) Tells(server string) ([]engine.Step, error) {
	var steps []engine.Step
	for _, late := range []bool{false, true} {
		list, err := s.withs(late)
		if err != nil {
			return nil, err
		}
		for _, step := range list {
			if step.Entry.KeyOf == s.container(s.app(server)) {
				steps = append(steps, step)
			}
		}
	}
	return steps, nil
}

// Managers names the apps that tell the server that somebody tries about new films.
func (s Stack) Managers() []string {
	names := []string{}
	steps, err := s.Tells(s.wanted.Trial.With)
	for _, step := range steps {
		names = append(names, step.Entry.App)
	}
	if err != nil {
		return []string{}
	}
	return names
}

// Copied returns the step after which the server that somebody tries has the
// history. A Comparer can see whether that worked.
func (s Stack) Copied() (engine.Step, error) {
	h := s.app(s.wanted.Trial.Helper).History
	step, err := s.round(s.wanted.Trial.With, "", h.Write.Calls...)
	step.Round.Done = h.Write.Done
	return step, err
}

// TryParts names the line that a person reads for each step of a trial's plan.
func (s Stack) TryParts(steps []engine.Step) []string {
	t := s.wanted.Trial
	of, with, helper := s.app(t.Of), s.app(t.With), s.app(t.Helper)
	var tellers []string
	for _, step := range steps {
		if step.Entry != nil && step.Entry.KeyOf == s.container(with) && step.Container != s.container(helper) {
			tellers = append(tellers, step.Entry.App)
		}
	}
	parts := make([]string, len(steps))
	waited := false
	for i, step := range steps {
		waited = waited || step.Do == engine.WaitFor
		switch {
		case step.Do == engine.Wipe:
			parts[i] = "Clear the settings that " + helper.Name + " has from last time"
		case step.Do == engine.WaitFor, step.Do == engine.Send && step.Container == s.container(with) && step.Round.Late == "":
			parts[i] = "Let " + with.Name + " look through the library"
		case step.Container == s.container(helper) && waited:
			parts[i] = "Copy the watch history to " + with.Name
		case step.Entry != nil && step.Entry.Login != nil: // It belongs to the start, like the code of a server.
			parts[i] = "Start " + with.Name + " with the same library"
		case step.Container == s.container(helper) && (step.Entry != nil || step.Round != nil):
			parts[i] = "Read the watch history of " + of.Name + " with " + helper.Name
		case step.Entry != nil && step.Container != s.container(with):
			parts[i] = "Tell " + strings.Join(tellers, " and ") + " about " + with.Name
		default:
			parts[i] = "Start " + with.Name + " with the same library"
		}
	}
	return parts
}

// StopParts is TryParts for the plan that ends a trial.
func (s Stack) StopParts(steps []engine.Step) []string {
	with, helper := s.app(s.wanted.Trial.With), s.app(s.wanted.Trial.Helper)
	var tellers []string
	for _, step := range steps {
		if step.Do == engine.Remove {
			tellers = append(tellers, step.Entry.App)
		}
	}
	parts := make([]string, len(steps))
	told := true
	for i, step := range slices.Backward(steps) {
		switch {
		case step.Do == engine.Wipe:
			parts[i] = "Delete the settings of " + with.Name + " and " + helper.Name
		case step.Do == engine.Remove || !told:
			told = false
			parts[i] = "Remove " + with.Name + " from " + strings.Join(tellers, " and ")
		default:
			parts[i] = "Stop " + with.Name + " and " + helper.Name
		}
	}
	return parts
}

// SwitchParts is TryParts for a plan that Switch made.
func (s Stack) SwitchParts(main bool, steps []engine.Step) []string {
	of, with := s.app(s.wanted.Trial.Of), s.app(s.wanted.Trial.With)
	first, history := of, "Copy watch history only to "+with.Name+" from now on"
	if main {
		first, history = with, "Keep watch history the same in both"
	}
	parts := make([]string, len(steps))
	for i, step := range steps {
		switch step.Do {
		case engine.TryFilm:
			parts[i] = "Check that " + first.Name + " plays a film"
		case engine.Send:
			parts[i] = history
		default:
			parts[i] = "Use " + first.Name + " for warm up, speed tests and Home"
		}
	}
	return parts
}

func (s *Stack) trial() *Trial {
	if s == nil {
		return nil
	}
	return s.wanted.Trial
}

// cleared returns the steps that empty the settings of the app that copies
// history, if there are any from an earlier trial. They could make it write to
// the wrong server before Croft can tell it anything.
func (s Stack) cleared(now Now) []engine.Step {
	return slices.DeleteFunc(s.wipe(s.wanted.Trial.Helper), func(step engine.Step) bool { return !now.Used(step.To.Path) })
}

func (s Stack) wipe(id string) []engine.Step {
	p := s.app(id)
	var steps []engine.Step
	for _, name := range slices.Sorted(maps.Keys(p.Run.Folders)) {
		steps = append(steps, engine.Step{Do: engine.Wipe, Container: s.container(p), Image: s.image(p), To: engine.Folder{Path: s.settings(p, name), Exact: true}})
	}
	return steps
}

// TriedBefore reports whether the server that somebody is about to try has
// settings from an earlier time. It then still has the login from then.
func (s Stack) TriedBefore(now Now) bool {
	return slices.ContainsFunc(s.wipe(s.wanted.Trial.With), func(step engine.Step) bool { return now.Used(step.To.Path) })
}

// expect fills in what the person types only when they approve the plan. It goes
// to the two new apps, and to no app that was there.
func (s *Stack) expect() {
	t := s.wanted.Trial
	s.only = []string{t.With, t.Helper}
	if s.app(t.With).TakesCode() {
		s.typed = []string{t.With}
	}
	s.typedIn = []account{{ask: pack.Login, what: "your login", values: map[string]any{
		"name": engine.Typed("login.name"), "password": engine.Typed("login.password"),
	}}}
	s.join(nil)
}

// Asks says what a person types to approve the plan for this stack, by the name
// that Answers takes. A plan that only goes on asks for nothing.
func (s Stack) Asks() (login []pack.Pack, code *pack.Takes) {
	if len(s.only) == 0 {
		return nil, nil
	}
	for _, id := range s.only {
		if p := s.app(id); s.takesAccount(p, pack.Login) {
			login = append(login, p)
		}
		if p := s.app(id); p.TakesCode() {
			code = p.Run.Takes
		}
	}
	return login, code
}

// plainName is what every one of these apps takes as a name.
var plainName = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

// Answers checks what the person typed, and returns it by the names that the
// plan's steps use. The error never repeats any of it.
func (s Stack) Answers(typed map[string]string) (map[string]string, error) {
	login, code := s.Asks()
	answers := map[string]string{}
	if len(login) > 0 {
		answers["login.name"], answers["login.password"] = typed["login.name"], typed["login.password"]
		if !plainName.MatchString(answers["login.name"]) {
			return nil, errors.New("the name can have only small letters, numbers and _")
		}
		if err := checkPassword(answers["login.password"]); err != nil {
			return nil, err
		}
	}
	if code != nil {
		text := strings.TrimSpace(typed["code"])
		if err := checkCode(*code, text); err != nil {
			return nil, err
		}
		answers[s.container(s.app(s.wanted.Trial.With))] = text
	}
	return answers, nil
}

func checkCode(t pack.Takes, text string) error {
	if ok, err := regexp.MatchString(t.Pattern, text); err != nil || !ok {
		return fmt.Errorf("that isn't a %s", t.File)
	}
	return nil
}

// Stop returns the stack without the server that somebody tried, and without the
// app that copied the history.
func (s Stack) Stop(packs []pack.Pack) (Stack, error) {
	t := s.wanted.Trial
	if t == nil {
		return Stack{}, errors.New("you aren't trying another media server")
	}
	rest := slices.DeleteFunc(slices.Clone(s.wanted.Apps), func(id string) bool { return id == t.With || id == t.Helper })
	next, err := s.With(rest, "", packs)
	next.stops = true
	next.title = "Stop trying " + s.app(t.With).Name + "."
	next.done = s.app(t.With).Name + " is gone. " + s.app(t.Of).Name + " runs as before."
	if t.Main {
		next.done = s.app(t.With).Name + " is gone, and " + s.app(t.Of).Name + " is your main one again."
	}
	return next, err
}

// Wipe lists the steps that delete the settings of the two apps that Stop takes away.
func (s Stack) Wipe() []engine.Step {
	return append(s.wipe(s.wanted.Trial.With), s.wipe(s.wanted.Trial.Helper)...)
}

// Switch plans to make the server that somebody tries the main one, or to go
// back to the one from before. No container notices.
func (s Stack) Switch(main bool, now Now) (Work, error) {
	t := s.wanted.Trial
	if t == nil {
		return Work{}, errors.New("you aren't trying another media server")
	}
	if t.Main == main {
		return Work{}, fmt.Errorf("%s is your main one already", s.byContainer(s.Main()).Name)
	}
	next := s
	next.wanted.Trial = &Trial{Of: t.Of, With: t.With, Helper: t.Helper, Main: main}
	file, err := next.Compose()
	if err != nil {
		return Work{}, err
	}
	of, with := s.app(t.Of), s.app(t.With)
	first, other := with, of
	w := Work{Title: "Make " + with.Name + " your main one.", Say: of.Name + " keeps running, so you can switch back.", Done: with.Name + " is your main one.", Undone: of.Name + " is your main one again."}
	if !main {
		first, other = of, with
		w = Work{Title: "Switch back to " + of.Name + ".", Say: with.Name + " keeps running until you stop trying it.", Done: of.Name + " is your main one again.", Undone: with.Name + " is your main one."}
	}
	w.Undo = "Croft can make " + other.Name + " your main one again at any time."
	w.Steps = []engine.Step{{Do: engine.TryFilm, Container: s.container(first), Film: &engine.FilmTest{App: first.Name}}}
	to, err := next.directions()
	if err != nil {
		return Work{}, err
	}
	back, err := s.directions()
	if err != nil {
		return Work{}, err
	}
	if main { // The old server is the last that gets written to, and the first that doesn't.
		slices.Reverse(to)
		slices.Reverse(back)
	}
	for i := range to {
		w.Steps = append(w.Steps, to[i])
		w.Back = slices.Insert(w.Back, 0, engine.Return{Step: back[i], From: len(w.Steps)})
	}
	if err := next.keepList(now, func(step engine.Step) { w.Steps = append(w.Steps, step) }); err != nil {
		return Work{}, err
	}
	write := engine.File{Path: s.File(), Old: s.text, Text: string(file), UID: s.UID, GID: s.GID}
	undo := write
	undo.Old, undo.Text = write.Text, write.Old
	w.Steps = append(w.Steps, engine.Step{Do: engine.WriteFile, File: &write})
	w.Back = append([]engine.Return{{Step: engine.Step{Do: engine.WriteFile, File: &undo}, From: len(w.Steps)}}, w.Back...)
	return w, nil
}

func (s Stack) byContainer(name string) pack.Pack {
	i := slices.IndexFunc(s.Apps, func(p pack.Pack) bool { return s.container(p) == name })
	return s.Apps[i]
}

// uses reports whether p works with peer. An app for requests knows one media
// server, and that stays the one it was set up with.
func (s Stack) uses(p, peer pack.Pack) bool {
	t := s.wanted.Trial
	return t == nil || peer.ID != t.With || p.Job != pack.RequestManager
}

// tries reports whether somebody tries p next to the server that they had.
func (s Stack) tries(p pack.Pack) bool {
	return s.wanted.Trial != nil && s.wanted.Trial.With == p.ID
}

// helps reports whether p copies the history for a trial.
func (s Stack) helps(p pack.Pack) bool {
	return s.wanted.Trial != nil && s.wanted.Trial.Helper == p.ID
}

// copies says whether the app that copies history reads from a server, and
// whether it writes to it. Only a server that somebody tries gets written to,
// until they make that one their main one.
func (s Stack) copies(server string) (reads, writes bool) {
	t := s.wanted.Trial
	if t == nil || t.Main {
		return true, t != nil
	}
	return server != t.With, server == t.With
}

// servers adds the two media servers to the app that copies the history.
func (s Stack) servers() (of, with engine.Step, err error) {
	t := s.wanted.Trial
	if of, err = s.server(t.Of); err == nil {
		with, err = s.server(t.With)
	}
	return of, with, err
}

func (s Stack) server(id string) (engine.Step, error) {
	p, peer := s.app(s.wanted.Trial.Helper), s.app(id)
	l, offer := link(p, peer)
	if l == nil {
		return engine.Step{}, fmt.Errorf("%s can't copy history to or from %s", p.Name, peer.Name)
	}
	return s.connection(p, peer, *l, p.Connect[offer], s.findsBy(*l, peer))
}

// round describes calls about one server to the app that copies history. During
// a trial, the app may write to no other server than the one that somebody tries.
func (s Stack) round(server, say string, calls ...string) (engine.Step, error) {
	p, peer := s.app(s.wanted.Trial.Helper), s.app(server)
	h := p.History
	r := engine.Round{App: p.Name, Text: say, List: p.Calls[h.Servers].Address(), Each: h.Each, About: peer.Name}
	if l, _ := link(p, peer); l != nil {
		r.Same = append(s.findsBy(*l, peer), pack.Test{At: h.ID, Is: peer.ID})
	}
	if server == s.wanted.Trial.With && !s.wanted.Trial.Main {
		r.Others, r.Name = []pack.Test{{At: h.Writes, Is: false}}, h.ID
	}
	var err error
	r.Send, err = s.requests(p, calls, &peer)
	return engine.Step{Do: engine.Send, Container: s.container(p), Round: &r}, err
}

func (s Stack) requests(p pack.Pack, calls []string, peer *pack.Pack) ([]engine.Request, error) {
	var list []engine.Request
	for _, name := range calls {
		r, err := s.request(p, name, peer)
		if err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, nil
}

// directions lists the steps that say what the app reads, and where it writes.
func (s Stack) directions() ([]engine.Step, error) {
	var steps []engine.Step
	for _, id := range []string{s.wanted.Trial.Of, s.wanted.Trial.With} {
		step, err := s.direction(id)
		if err != nil {
			return nil, err
		}
		steps = append(steps, step)
	}
	return steps, nil
}

func (s Stack) direction(server string) (engine.Step, error) {
	helper, peer := s.app(s.wanted.Trial.Helper), s.app(server)
	h := helper.History
	reads, writes := s.copies(server)
	say := "Let " + helper.Name + " read from " + peer.Name + ", and never write to it."
	switch {
	case reads && writes:
		say = "Let " + helper.Name + " read from " + peer.Name + " and write to it."
	case writes:
		say = "Let " + helper.Name + " write to " + peer.Name + ", and not read from it."
	}
	step, err := s.round(server, say, h.Direct)
	step.Round.Done = []pack.Test{{At: h.Reads, Is: reads}, {At: h.Writes, Is: writes}}
	step.Round.Others = nil // This is the step that puts it right.
	return step, err
}

// history lists the steps that copy the watch history to a server that somebody
// tries. The first copy to it comes after the one from the old server, and not
// before the new one knows its films. Every step can be done twice.
func (s Stack) history() ([]engine.Step, error) {
	t := s.wanted.Trial
	helper := s.app(t.Helper)
	with, h := s.app(t.With), helper.History
	add := func(steps *[]engine.Step, step engine.Step, err error) error {
		*steps = append(*steps, step)
		return err
	}
	var steps []engine.Step
	ofEntry, withEntry, err := s.servers()
	if err != nil {
		return nil, err
	}
	steps = append(steps, ofEntry)
	of, err := s.direction(t.Of)
	if err := add(&steps, of, err); err != nil {
		return nil, err
	}
	read, err := s.round(t.Of, "Read the watch history of "+s.app(t.Of).Name+", and check that it worked.", h.Read.Calls...)
	if err := add(&steps, read, err); err != nil {
		return nil, err
	}
	read.Round.Done, read.Round.Long = h.Read.Done, true
	if read.Round.Then, err = s.requests(helper, h.Read.Then, nil); err != nil {
		return nil, err
	}
	steps = append(steps, withEntry)
	to, err := s.direction(t.With)
	if err := add(&steps, to, err); err != nil {
		return nil, err
	}
	if start := with.Run.Ready.Start; start != "" {
		send, err := s.requests(with, []string{start}, nil)
		if err != nil {
			return nil, err
		}
		steps = append(steps, engine.Step{Do: engine.Send, Container: s.container(with), Round: &engine.Round{App: with.Name, Text: "Let " + with.Name + " look through your library now.", Send: send}})
	}
	write, err := s.round(t.With, "Copy the watch history to "+with.Name+", and check that it worked.", h.Write.Calls...)
	if err != nil {
		return nil, err
	}
	write.Round.Done, write.Round.Long = h.Write.Done, true
	if write.Round.Then, err = s.requests(helper, h.Write.Then, nil); err != nil {
		return nil, err
	}
	hourly, err := s.round(t.With, "Copy it every hour from now on.", h.Hourly...)
	if err != nil {
		return nil, err
	}
	last, err := s.after(&with, "", []engine.Step{write, hourly})
	return append(steps, last...), err
}
