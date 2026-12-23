package engine

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/pack"
)

// The actions for what has to wait until a new app is ready. They come after
// everything else, because that can take hours.
const (
	// WaitFor waits for an app. It changes nothing. What comes after it, up to
	// the next one, needs that app.
	WaitFor Action = "wait"
	// MakeInMount makes a folder inside an app's mount.
	MakeInMount Action = "make folder in mount"
	// SwitchOn switches on an entry that Add left switched off.
	SwitchOn Action = "switch on"
)

const (
	// LongestWait is how long Croft waits for all the apps together, and
	// BetweenLooks the time between two questions.
	LongestWait  = 6 * time.Hour
	BetweenLooks = time.Minute
)

// A Wait says which app to wait for.
type Wait struct {
	App string `json:"app"`
	// Until ends the sentence "Wait for the app to".
	Until string `json:"until"`
	// Holds is a sentence about what can't work before that, if anything.
	Holds string `json:"holds,omitempty"`
	// Call is what Croft asks the app.
	Call string `json:"call"`
}

// A MountFolder is a folder to make in a mount.
type MountFolder struct {
	// App is the one whose mount it is.
	App string `json:"app"`
	// In is the folder on this machine that has the mount in it, and Path the
	// new folder, seen from there.
	In   string `json:"in"`
	Path string `json:"path"`
	UID  int    `json:"uid"`
	GID  int    `json:"gid"`
}

// makeInMount runs in a throwaway container. $1 is the folder that has the mount
// in it, $2 the one that gets a new folder, and $3 that new folder. Without the
// mount, $2 isn't there, or it is on the same filesystem as $1. The new folder
// would then be on the disk, where the mount hides it later. A mount can also
// hang for ever, so this gives up after a minute. The container then ends, and
// takes what hangs with it.
const makeInMount = `trap 'echo "the mount does not answer" >&2; exit 1' TERM
(sleep 60; kill $$) >/dev/null 2>&1 & timer=$!
( disk=$(stat -c %d "$1") && here=$(stat -c %d "$2") && [ "$disk" != "$here" ] || { echo "nothing is mounted there" >&2; exit 1; }
[ -d "$3" ] || mkdir "$3" ) & wait $!; code=$?
kill $timer; exit $code`

func (f MountFolder) args(s Step) []string {
	at := path.Join(inside, f.Path)
	return s.throwaway(nil, []string{Folder{Path: f.In}.at(inside, "")}, "sh", "-c", makeInMount, "sh", inside, path.Dir(at), at)
}

func (f MountFolder) path() string { return path.Join(f.In, f.Path) }

func (w Wait) say() string {
	return strings.TrimSpace("Wait for " + w.App + " to " + w.Until + ". This can take over an hour. " + w.Holds)
}

func (w Wait) command(container string) string {
	return fmt.Sprintf("GET %s to container %s, every %d seconds and for at most %d hours. This changes nothing.", w.Call, container, int(BetweenLooks.Seconds()), int(LongestWait.Hours()))
}

func (e Entry) sayOn() string {
	return fmt.Sprintf("Switch %s on in %s. %s tests it with one search first.", e.What, e.App, e.App)
}

func (e Entry) commandOn(container string) string {
	return fmt.Sprintf("PUT %s to container %s. This sends the whole entry back, with only %q changed to true. Croft skips this if it is on already.", e.Put, container, e.On)
}

// SwitchedOn is the call that switches on an entry that Find found. It returns
// no path if it is on already.
func (e Entry) SwitchedOn(item any) (path string, body []byte, err error) {
	entry, ok := item.(map[string]any)
	if !ok {
		return "", nil, errNotUnderstood
	}
	place, field, err := holder(entry, e.On)
	if err != nil || place[field] == true {
		return "", nil, err
	}
	if path, err = fillPath(e.Put, item); err != nil {
		return "", nil, err
	}
	place[field] = true
	return e.save(path, entry)
}

// Instructions say how a person does these steps, if Croft doesn't get to them.
func Instructions(steps []Step) []string {
	var list []string
	wait, making := "", false
	add := func(say string) {
		if wait != "" {
			say = wait + " Then " + strings.ToLower(say[:1]) + say[1:]
		}
		wait, list = "", append(list, say)
	}
	for _, s := range steps {
		if s.Do == ClaimApp {
			return append(list, s.Claim.SignInFirst()) // Everything after it needs that.
		}
		made := making
		making = s.Do == MakeInMount
		switch s.Do {
		case WaitFor:
			wait = "Wait for " + s.Wait.App + " to " + s.Wait.Until + "."
		case MakeInMount:
			add("Make this folder on this machine: " + s.InMount.path() + ".")
		case Add:
			say := fmt.Sprintf("In %s, add %s as %s.", s.Entry.App, s.Entry.at(s.Entry.Same), s.Entry.What)
			switch {
			case s.Entry.On != "":
				say = fmt.Sprintf("In %s, switch on %s.", s.Entry.App, s.Entry.What)
			case s.Entry.Set:
				say = fmt.Sprintf("In %s, change %s.", s.Entry.App, s.Entry.What)
			}
			if made {
				list[len(list)-1] += " " + say
			} else {
				add(say)
			}
		case SwitchOn:
			add(fmt.Sprintf("In %s, switch %s on.", s.Entry.App, s.Entry.What))
		}
	}
	return list
}

// isReady tests what an app says about itself.
func isReady(r pack.Ready, answer any) bool {
	if r.Each == "" {
		return test(r.Must, answer) == yes
	}
	items, _ := list(answer, r.Each)
	items = slices.DeleteFunc(slices.Clone(items), func(item any) bool { return all(r.Only, item) != yes })
	return len(items) > 0 && !slices.ContainsFunc(items, func(item any) bool { return test(r.Must, item) != yes })
}

// Ready asks the app in a container whether the others can use it now. It asks
// no other app, and looks into no folder.
func Ready(ctx context.Context, cfg Config, container string) (bool, error) {
	p, _, err := inStack(ctx, cfg)
	if err != nil {
		return false, err
	}
	i := slices.IndexFunc(p.apps, func(a app) bool { return a.container.Name == container })
	if i < 0 {
		return false, fmt.Errorf("croft can't find the app in container %s", container)
	}
	p.apps = p.apps[i : i+1]
	p.findPorts(ctx)
	a := p.apps[0]
	if !a.container.State.Running || a.pack.API == nil {
		return false, nil
	}
	c := p.newClient(a)
	if r := a.pack.Run.Ready; r != nil {
		answer, failed := c.ask(ctx, a.pack.Calls[r.Call])
		return failed == nil && isReady(*r, answer), nil
	}
	return a.canLoad() && !slices.ContainsFunc(a.pack.Checks, func(k pack.Check) bool {
		return k.Loading != nil && p.check(ctx, a, c, k).status != pack.OK
	}), nil
}
