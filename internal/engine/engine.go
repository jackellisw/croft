// Package engine works out what is wrong with a stack.
//
// It turns the stack into a list of questions. Each question names the earlier
// ones it depends on. When one is broken, everything that depends on it is
// blocked and points back to it, so one fault is reported once.
package engine

import (
	"context"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// Blocked is the status of a question that can't be asked until another is fixed.
const Blocked pack.Status = "blocked"

// Config is everything the engine needs from outside.
type Config struct {
	Packs []pack.Pack
	// Known are the services whose address Croft knows. An agent reads none of
	// their names.
	Known  pack.Known
	Docker *docker.Client
	// Keys holds the API keys the user gave Croft, by container name. They
	// come before the keys in the apps' own settings.
	Keys map[string]string
	// ReadMedia allows reading part of a file from a mount, which can cost the user money.
	ReadMedia bool
	// ReadOnly names the one media server that ReadMedia is for. Without it, it is
	// for all of them.
	ReadOnly string
	// Main picks the media server that somebody made their main one from the
	// containers in the stack, or nothing. It goes before the others, and warm up
	// and the speed test use only that one.
	Main func([]docker.Container) string
	// HostMounts returns this machine's mount table.
	HostMounts func() ([]mounts.Entry, error)
	// Probe looks at a folder without getting stuck.
	Probe func(ctx context.Context, path string) mounts.State
	// FirstLink finds the first link on the way to a path, without following it.
	FirstLink func(ctx context.Context, path string) (mounts.Link, mounts.State)
	// ContainerMounts returns the mount table that a container's process sees.
	ContainerMounts func(pid int) ([]mounts.Entry, error)
	// SameUsers reports whether user numbers in a container are the same as on this machine.
	SameUsers func(pid int) bool
	// Owner says who may use a folder.
	Owner func(ctx context.Context, path string) (mounts.Owner, mounts.State)
	// ReadPart times a read of a file on this machine without getting stuck.
	ReadPart func(ctx context.Context, path string, offset, length int64) (mounts.Part, mounts.State)
	// Received counts the bytes that have come in over the network of a process,
	// since that network is there.
	Received func(pid int) (int64, error)
	// Space says how much room is left on the filesystem that holds a folder.
	Space func(ctx context.Context, path string) (mounts.Space, mounts.State)
	// Addresses are this machine's own addresses.
	Addresses []net.IP
	// Dial reports whether something accepts a connection. It sends nothing.
	Dial func(ctx context.Context, address string) error
	// ComposeFile reads one of the user's Compose files. Croft only asks for it
	// when a problem might be fixed there.
	ComposeFile func(path string) ([]byte, error)
	// ReadKey reads an API key from an app's own settings.
	ReadKey func(ctx context.Context, root, file string, source pack.KeySource) (string, appkey.State)
	// Seek looks in a folder for apps' settings, by the names of their files.
	Seek func(ctx context.Context, root string, as []string, wants []appkey.Want) (found []appkey.Place, whole bool)
	// SignIns are for images that not everybody can have.
	SignIns SignIns
}

// A Result is the answer to one question.
type Result struct {
	// ID is the container's name and the check's name, such as "films/answers".
	ID        string      `json:"id"`
	Container string      `json:"container"`
	App       string      `json:"app"`
	Status    pack.Status `json:"status"`
	Say       string      `json:"say"`
	// Short says it in fewer words. It is empty if Say is short enough.
	Short string `json:"short,omitempty"`
	// Topic is what the question was about.
	Topic    pack.Topic `json:"topic"`
	Evidence []string   `json:"evidence,omitempty"`
	// BlockedBy is the ID of the result that caused this one to be blocked. That
	// one is broken, or Loading.
	BlockedBy string `json:"blocked_by,omitempty"`
	// Stopped says when the app stopped. It is nil unless that is the problem.
	Stopped *time.Time `json:"stopped,omitempty"`
	// Fix is what the user can do about a problem.
	Fix *Fix `json:"fix,omitempty"`
	// NeedsYes marks a test that Croft skipped because it can cost money.
	NeedsYes bool `json:"needs_yes,omitempty"`
	// NeedsKey means that Croft has no key for the app, or one that it refuses.
	NeedsKey bool `json:"needs_key,omitempty"`
	// Down means the app, or what it provides, doesn't work at all.
	Down bool `json:"down,omitempty"`
	// Loading means that the app is still busy with its start. That is no fault,
	// but what comes from the app has to wait for it.
	Loading bool `json:"loading,omitempty"`
	// Played means Croft has just read part of a real file.
	Played bool `json:"played,omitempty"`
	// Notes are things to know about an app that works.
	Notes []string `json:"notes,omitempty"`
	// Minor means that the notes are small things that nobody has to act on.
	Minor bool `json:"minor,omitempty"`
	// Remark is something Croft itself wants to add. It isn't a problem.
	Remark string `json:"remark,omitempty"`
	// Peer names the other container, in a result about whether two apps connect.
	Peer string `json:"peer,omitempty"`
	// Place says where the files in a check live: Disk, or the name of
	// the container that provides the mount. Checks about no place have none.
	Place string `json:"place,omitempty"`
	// FullDisk is where the disk is mounted, in a result about a disk with no room left.
	FullDisk string `json:"full_disk,omitempty"`
	TookMS   int64  `json:"took_ms"`
	moot     bool
}

// A Fix is what to do about a problem.
type Fix struct {
	Say string `json:"say"`
	// Command is safe to paste into a terminal.
	Command string `json:"command,omitempty"`
	// Steps are what Croft would do itself. Without them, only the user can fix this.
	Steps []Step `json:"steps,omitempty"`
}

// An App is one container that Croft recognised.
type App struct {
	Container string `json:"container"`
	// Pack is the ID of the pack that recognised it.
	Pack   string      `json:"pack"`
	Name   string      `json:"name"`
	Job    pack.Job    `json:"job"`
	Source pack.Source `json:"source,omitempty"`
	// NetworkOf names the container whose network this one uses, if any.
	NetworkOf string `json:"network_of,omitempty"`
	// Version is empty if nothing names it.
	Version string `json:"version,omitempty"`
	// DataIn names the container with the database that this app uses, if any.
	DataIn string `json:"data_in,omitempty"`
	About
}

// A Report is everything one check found.
type Report struct {
	Apps    []App    `json:"apps"`
	Results []Result `json:"results"`
	// Plays is what the media servers play right now.
	Plays []Play `json:"plays,omitempty"`
	// NotChecked names the containers that no pack recognises.
	NotChecked []string `json:"not_checked"`
}

// Problems returns the causes. It leaves out whatever they block.
func (r Report) Problems() []Result {
	var broken []Result
	for _, result := range r.Results {
		if result.Status == pack.Broken {
			broken = append(broken, result)
		}
	}
	return broken
}

// Check looks at the whole stack once.
func Check(ctx context.Context, cfg Config) (Report, error) {
	p, unknown, err := newPlanner(ctx, cfg)
	if err != nil {
		return Report{}, err
	}
	if p.outside, err = cfg.Docker.Outside(ctx); err != nil {
		return Report{}, err
	}
	questions := p.questions() // This also makes the clients.
	plays := make(chan []Play, 1)
	go func() { plays <- p.playing(ctx) }()
	report := Report{Apps: []App{}, Results: ask(ctx, questions), Plays: <-plays, NotChecked: unknown}
	if err := ctx.Err(); err != nil {
		return Report{}, err // The calls it cut short would look like faults.
	}
	report.Results = slices.DeleteFunc(report.Results, func(r Result) bool { return r.moot })
	p.hideKeys(report.Results)
	found := func(id string) Result {
		i := slices.IndexFunc(report.Results, func(r Result) bool { return r.ID == id })
		if i < 0 {
			return Result{}
		}
		return report.Results[i]
	}
	for _, a := range p.apps {
		shown := a.shown()
		if home := p.home(a.container); home.ID != a.container.ID {
			shown.NetworkOf = home.Name
		}
		if database, ok := p.databaseOf(a); ok {
			shown.DataIn = database.container.Name
		}
		shown.About = p.about(a, found)
		report.Apps = append(report.Apps, shown)
	}
	return report, nil
}

// A Stack is what is in the stack, without a check.
type Stack struct {
	Apps []App
	// Disks holds the numbers of the disks that the apps keep files on, such as "8:1".
	Disks []string
}

// StackOf finds out what is in the stack. It calls no app and opens no folder.
func StackOf(ctx context.Context, cfg Config) (Stack, error) {
	p, _, err := inStack(ctx, cfg)
	if err != nil {
		return Stack{}, err
	}
	var s Stack
	for _, a := range p.apps {
		s.Apps = append(s.Apps, a.shown())
	}
	for _, d := range p.disks() {
		s.Disks = append(s.Disks, d.Device)
	}
	return s, nil
}

// Apps lists the apps in the stack without checking them.
func Apps(ctx context.Context, cfg Config) ([]App, error) {
	containers, err := cfg.Docker.Containers(ctx, variables(cfg.Packs)...)
	if err != nil {
		return nil, err
	}
	found, _ := recognise(containers, cfg.Packs)
	list := []App{}
	for _, a := range found {
		list = append(list, a.shown())
	}
	return list, nil
}

func (a app) shown() App {
	return App{Container: a.container.Name, Pack: a.pack.ID, Name: a.name, Job: a.pack.Job, Source: a.pack.Source, Version: a.version()}
}

// newPlanner finds out what is in the stack, and how to reach it. unknown names
// the containers that no pack recognises.
func newPlanner(ctx context.Context, cfg Config) (p planner, unknown []string, err error) {
	p, unknown, err = inStack(ctx, cfg)
	if err == nil {
		p.findPorts(ctx)
	}
	return p, unknown, err
}

// inStack finds out what is in the stack. It calls no app.
func inStack(ctx context.Context, cfg Config) (p planner, unknown []string, err error) {
	containers, err := cfg.Docker.Containers(ctx, variables(cfg.Packs)...)
	if err != nil {
		return planner{}, nil, err
	}
	table, err := cfg.HostMounts()
	if err != nil {
		return planner{}, nil, err
	}
	apps, unknown := recognise(containers, cfg.Packs)
	chosen := ""
	if cfg.Main != nil {
		chosen = cfg.Main(containers)
		putFirst(apps, chosen)
	}
	return planner{cfg: cfg, main: chosen, containers: containers, apps: apps, table: table, clients: map[string]*client{}}, unknown, nil
}

// putFirst moves the media server that somebody chose in front of the others.
func putFirst(apps []app, container string) {
	first := slices.IndexFunc(apps, func(a app) bool { return a.pack.Job == pack.MediaServer })
	at := slices.IndexFunc(apps, func(a app) bool { return a.pack.Job == pack.MediaServer && a.container.Name == container })
	if at > first {
		chosen := apps[at]
		copy(apps[first+1:at+1], apps[first:at])
		apps[first] = chosen
	}
}

// A question is one thing to find out. Following its after and first lists must
// never lead back to it, or both would wait forever.
type question struct {
	id, app   string
	topic     pack.Topic
	container string
	place     string
	peer      string
	after     []string
	ask       func(context.Context) answer
	// first names other questions whose answers this one needs. Unlike the
	// ones in after, a fault there doesn't block it. The answer decides.
	first []string
	// plays means that the question can read part of a real film.
	plays   bool
	askWith func(ctx context.Context, earlier func(id string) Result) answer
}

type answer struct {
	status   pack.Status
	say      string
	short    string
	evidence []string
	stopped  *time.Time
	fix      *Fix
	needsYes bool
	needsKey bool
	down     bool
	loading  bool
	played   bool
	notes    []string
	minor    bool
	remark   string
	fullDisk string
	// blockedBy is the ID of the fault, if the answer is Blocked.
	blockedBy string
	// moot means the question turned out not to apply, so the report leaves it out.
	moot bool
}

// Waits is what a result says if another problem keeps Croft from asking.
const Waits = "Croft can't check this until another problem is fixed."

// waitsFor is what it says if an app isn't ready yet.
func waitsFor(app string) string { return "Croft can check this when " + app + " is ready." }

// blocked is the answer to a question that has to wait until cause is fixed.
func blocked(cause string) answer {
	return answer{status: Blocked, say: Waits, blockedBy: cause}
}

// ask answers every question, each as soon as the ones it depends on are done.
func ask(ctx context.Context, questions []question) []Result {
	results := make([]Result, len(questions))
	done := make([]chan struct{}, len(questions))
	index := make(map[string]int, len(questions))
	for i, q := range questions {
		done[i] = make(chan struct{})
		index[q.id] = i
	}
	var all sync.WaitGroup
	for i, q := range questions {
		all.Go(func() {
			defer close(done[i])
			cause := ""
			for _, id := range q.after {
				earlier := index[id]
				<-done[earlier]
				if cause == "" {
					cause = causeOf(results[earlier])
				}
			}
			for _, id := range q.first {
				<-done[index[id]]
			}
			if q.askWith != nil {
				q.ask = func(ctx context.Context) answer {
					return q.askWith(ctx, func(id string) Result { return results[index[id]] })
				}
			}
			results[i] = answerOne(ctx, q, cause)
			if at, known := index[results[i].BlockedBy]; known && results[at].Loading {
				results[i].Say = waitsFor(results[at].App)
			}
		})
	}
	all.Wait()
	return results
}

// causeOf returns the ID of the fault behind a result, or "" if there is none.
// An app that is still loading is no fault, but it stops the same questions.
func causeOf(r Result) string {
	switch {
	case r.Status == pack.Broken, r.Loading:
		return r.ID
	case r.Status == Blocked:
		return r.BlockedBy
	default:
		return ""
	}
}

func answerOne(ctx context.Context, q question, cause string) Result {
	r := Result{ID: q.id, Container: q.container, App: q.app, Topic: q.topic, Place: q.place, Peer: q.peer}
	start := time.Now()
	a := blocked(cause)
	if cause == "" {
		a = q.ask(ctx)
	}
	r.Status, r.Say, r.Short, r.Evidence = a.status, a.say, a.short, a.evidence
	r.Stopped, r.Fix, r.NeedsYes, r.NeedsKey = a.stopped, a.fix, a.needsYes, a.needsKey
	r.Down, r.Loading, r.Played, r.Notes, r.Minor, r.Remark = a.down, a.loading, a.played, a.notes, a.minor, a.remark
	r.moot, r.BlockedBy, r.FullDisk = a.moot, a.blockedBy, a.fullDisk
	r.TookMS = time.Since(start).Milliseconds()
	return r
}
