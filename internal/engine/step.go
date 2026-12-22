package engine

import (
	"path"
	"strings"
)

// An Action is one kind of thing Croft can do to a stack.
type Action string

// The actions a fix can use.
const (
	Start   Action = "start"
	Unpause Action = "unpause"
	Restart Action = "restart"
	// Unmount clears a mount that has no program behind it any more.
	Unmount Action = "unmount"
)

// A Step is one thing Croft can do to fix a problem. It only describes it.
type Step struct {
	Do        Action `json:"do"`
	Container string `json:"container"`
	// ID and Image are the container's, as Docker numbers them. A new container
	// with the same name has another ID.
	ID    string `json:"container_id"`
	Image string `json:"image,omitempty"`
	// Path is the dead mount, for Unmount.
	Path string `json:"path,omitempty"`
}

// Say describes the step in plain words.
func (s Step) Say() string {
	switch s.Do {
	case Start:
		return "Start container " + s.Container + "."
	case Unpause:
		return "Let container " + s.Container + " run again."
	case Restart:
		return "Restart container " + s.Container + "."
	case Unmount:
		return "Clear the dead mount at " + s.Path + ". This uses a throwaway container that can see " + path.Dir(s.Path) + " and may change its mounts."
	default:
		return ""
	}
}

// Docker returns the arguments for the docker program. It is nil for an action it doesn't know.
func (s Step) Docker() []string {
	switch s.Do {
	case Start, Unpause, Restart:
		return []string{string(s.Do), s.Container}
	case Unmount:
		const inside = "/croft" // No image has anything here that this would hide.
		return []string{"run", "--rm", "--pull", "never", "--network", "none", "--user", "0",
			"--cap-drop", "ALL", "--cap-add", "SYS_ADMIN",
			"--mount", "type=bind,source=" + path.Dir(s.Path) + ",target=" + inside + ",bind-propagation=rshared",
			"--entrypoint", "umount", s.Image, "-l", path.Join(inside, path.Base(s.Path))}
	default:
		return nil
	}
}

// Command is the step as you would type it. Croft puts only plain paths and
// Docker's own names in a step, so nothing in it needs quotes.
func (s Step) Command() string { return "docker " + strings.Join(s.Docker(), " ") }

// step describes something to do to a's container.
func (a app) step(do Action) Step {
	return Step{Do: do, Container: a.container.Name, ID: a.container.ID}
}

// simply is a fix with one step, which a person can also type.
func (a app) simply(say string, do Action) *Fix {
	step := a.step(do)
	return &Fix{Say: say, Command: step.Command(), Steps: []Step{step}}
}
