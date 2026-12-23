package engine

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
)

// An Action is one kind of thing Croft can do to a stack.
type Action string

// The actions a fix can use.
const (
	Start   Action = "start"
	Unpause Action = "unpause"
	Restart Action = "restart"
	// Unmount clears a mount that is dead or stuck.
	Unmount Action = "unmount"
)

// The actions an update uses as well.
const (
	// Pull downloads an image. The apps don't notice.
	Pull Action = "pull"
	// Measure finds out how big a folder is, and stops the plan if there is no room for a copy.
	Measure Action = "measure"
	// Tag gives an image another name.
	Tag Action = "tag"
	// ComposeStop, ComposeStart and ComposeUp work on the services in Compose.
	// ComposeUp makes their containers again if the image changed.
	ComposeStop  Action = "compose stop"
	ComposeStart Action = "compose start"
	ComposeUp    Action = "compose up"
	// Copy copies everything in one folder to another.
	Copy Action = "copy"
	// Empty deletes everything in a folder, to put a copy back.
	Empty Action = "empty"
	// Forget deletes an old copy, now that there is a newer one.
	Forget Action = "forget"
)

// The actions that move apps out of a container that holds several.
const (
	// StopOld stops that container, and StartOld starts it again. Neither changes
	// anything else about it.
	StopOld  Action = "stop old"
	StartOld Action = "start old"
	// GiveOwner makes everything in a folder belong to the stack's user.
	GiveOwner Action = "give owner"
)

// A Step is one thing Croft can do. It only describes it.
type Step struct {
	Do Action `json:"do"`
	// Container is its name. ID is its number in Docker. A new container with
	// the same name has another one.
	Container string `json:"container"`
	ID        string `json:"container_id,omitempty"`
	Image     string `json:"image,omitempty"`
	// SignIn is for Pull, if not everybody can have the image.
	SignIn *SignIn `json:"sign_in,omitempty"`
	// Path is the mount to clear, for Unmount.
	Path string `json:"path,omitempty"`
	// Ref is the new name, for Tag.
	Ref string `json:"ref,omitempty"`
	// From and To are the folders for Copy, Measure and Empty.
	From Folder `json:"from,omitzero"`
	To   Folder `json:"to,omitzero"`
	// Also are more folders to measure, if there has to be room for all of them.
	Also []Folder `json:"also,omitempty"`
	// Compose and Services say what the Compose actions work on.
	Compose  *docker.Compose `json:"compose,omitempty"`
	Services []string        `json:"services,omitempty"`
	// Setting is what to change, for Set.
	Setting *Setting `json:"setting,omitempty"`
	// Edit is what to change, for EditFile.
	Edit *Edit `json:"edit,omitempty"`
	// Tuning is what to change, for Tune.
	Tuning *Tuning `json:"tuning,omitempty"`
	// Search is what to search for, for Seek.
	Search *Search `json:"search,omitempty"`
	// Folders, File and Entry are what to make, for a new stack.
	Folders *Folders `json:"folders,omitempty"`
	File    *File    `json:"file,omitempty"`
	Entry   *Entry   `json:"entry,omitempty"`
	// Sharing is what to do, for ShareQuality. Entry then says between which apps.
	Sharing *Sharing `json:"sharing,omitempty"`
	// Opening is for OpenUp.
	Opening *Opening `json:"opening,omitempty"`
	// Wait and InMount are for what comes once a new app is ready.
	Wait    *Wait        `json:"wait,omitempty"`
	InMount *MountFolder `json:"in_mount,omitempty"`
	// Round and Film are for trying another media server.
	Round *Round    `json:"round,omitempty"`
	Film  *FilmTest `json:"film,omitempty"`
	// Claim is for ClaimApp.
	Claim *Claim `json:"claim,omitempty"`
}

// A Folder is on this machine, or in one of Docker's volumes. One of the two is set.
type Folder struct {
	Path   string `json:"path,omitempty"`
	Volume string `json:"volume,omitempty"`
	// Exact means that no part of Path may be a link. An app can put one in place
	// of a folder that it can change, and Croft would copy or empty another one.
	Exact bool `json:"exact,omitempty"`
}

func (f Folder) String() string {
	if f.Volume != "" {
		return "volume " + f.Volume
	}
	return f.Path
}

// at returns the option that shows the folder to a container.
func (f Folder) at(inside, more string) string {
	if f.Volume != "" {
		return "type=volume,source=" + f.Volume + ",target=" + inside + more
	}
	return "type=bind,source=" + f.Path + ",target=" + inside + more
}

// Say describes the step in plain words.
func (s Step) Say() string {
	services := strings.Join(s.Services, " and ")
	switch s.Do {
	case Start:
		return "Start container " + s.Container + "."
	case Unpause:
		return "Let container " + s.Container + " run again."
	case Restart:
		return "Restart container " + s.Container + "."
	case Unmount:
		return "Clear the mount at " + s.Path + ". This uses a throwaway container that can see " + path.Dir(s.Path) + " and may change its mounts."
	case Pull:
		say := "Download the image. Nothing uses it yet."
		if s.Container != "" {
			say = "Download the image for " + s.Container + ". Nothing uses it yet."
		}
		if s.SignIn != nil {
			say += " " + s.SignIn.say()
		}
		return say
	case Measure:
		if len(s.Also) > 0 {
			return fmt.Sprintf("Measure %s and %d more, and stop here if there is no room for a copy of all of them.", s.From.String(), len(s.Also))
		}
		return "Measure " + s.From.String() + ", and stop here if there is no room for a copy."
	case StopOld:
		return "Stop container " + s.Container + ". It stays as it is."
	case StartOld:
		return "Start container " + s.Container + " again."
	case GiveOwner:
		return fmt.Sprintf("Make everything in %s belong to user %d:%d.", s.Folders.In, s.Folders.UID, s.Folders.GID)
	case Tag:
		return "Let the name " + s.Ref + " stand for this image."
	case ComposeStop:
		return "Stop " + services + "."
	case ComposeStart:
		return "Start " + services + " again."
	case ComposeUp:
		return "Start " + services + " from the image, with the settings in your Compose file."
	case Copy:
		return "Copy everything in " + s.From.String() + " to " + s.To.String() + "."
	case Empty:
		return "Empty " + s.To.String() + ", so that the copy in " + s.From.String() + " can go back."
	case Set:
		return s.Setting.say()
	case Tune:
		return s.Tuning.say()
	case Seek:
		return s.Search.Text
	case EditFile:
		return s.Edit.say()
	case MakeFolders:
		return "Make the folders that aren't there yet in " + s.Folders.In + "."
	case WriteFile:
		if s.File.From != "" {
			return "Download " + s.File.What + " for " + s.Container + ", unless it has one."
		}
		if s.File.Typed != "" && s.File.Over {
			return "Put your " + s.File.Typed + " in the settings of " + s.Container + ". It takes the place of the one that is there, and Croft keeps no copy of that."
		}
		if s.File.Typed != "" {
			return "Put your " + s.File.Typed + " in the settings of " + s.Container + "."
		}
		if s.File.Asks() {
			return "Write the first settings for " + s.Container + ", with the key that you typed. Croft doesn't show that here, or keep it in its history."
		}
		if s.File.Settings {
			return "Write the first settings for " + s.Container + ", unless it has some."
		}
		if s.File.Old != "" {
			return "Replace " + s.File.Path + " with a new one. Croft wrote the old one."
		}
		return "Write " + s.File.Path + "."
	case ComposeAll:
		return "Start all the apps in the Compose file, and remove the containers of any others that it had."
	case ComposeDown:
		return "Stop the apps, and remove their containers and their network."
	case Add:
		return s.Entry.say()
	case ShareQuality:
		return s.Sharing.say(*s.Entry)
	case Remove:
		return "Remove " + s.Entry.What + " from " + s.Entry.App + ". What you changed about it in " + s.Entry.App + ", such as a category, goes too."
	case Move:
		return fmt.Sprintf("In %s, change the address of %s from %s to %s.", s.Entry.App, s.Entry.What, s.Entry.at(s.Entry.Same), s.Entry.at(s.Entry.To))
	case Hold:
		return fmt.Sprintf("In %[1]s, give %[2]s %[3]s and no other. %[1]s then sends it nothing new, and still takes in what it has. Undo doesn't bring back other tags.", s.Entry.App, s.Entry.What, s.Entry.Hold.What)
	case Release:
		return fmt.Sprintf("In %s, take %s away from %s, so that it gets new downloads again.", s.Entry.App, s.Entry.Hold.What, s.Entry.What)
	case OpenUp:
		return s.Opening.say()
	case WaitFor:
		return s.Wait.say()
	case MakeInMount:
		return "Make the folder " + s.InMount.path() + " in the mount of " + s.InMount.App + ". This uses a throwaway container that can see only " + s.InMount.In + "."
	case SwitchOn:
		return s.Entry.sayOn()
	case ClaimApp:
		return s.Claim.say()
	case Send:
		return s.Round.Text
	case TryFilm:
		return s.Film.say()
	case Wipe:
		return "Delete everything in " + s.To.String() + ". Croft keeps no copy."
	case Forget:
		return "Delete the copy in " + s.To.String() + ", which is from before the last update. There is a newer one now."
	default:
		return ""
	}
}

// inside is where a throwaway container sees the folders it works on. No image
// has anything here that they would hide.
const inside = "/croft"

// Docker returns the arguments for the docker program. It is nil for an action it doesn't know.
func (s Step) Docker() []string {
	switch s.Do {
	case Start, Unpause, Restart:
		return []string{string(s.Do), s.Container}
	case StopOld:
		// An app with a big database needs more than Docker's usual ten seconds to close it.
		return []string{"stop", "--time", "120", s.Container}
	case StartOld:
		return []string{"start", s.Container}
	case GiveOwner:
		return s.throwaway([]string{"CHOWN", "DAC_READ_SEARCH"}, []string{Folder{Path: s.Folders.In}.at(inside, "")},
			"chown", "-R", "-h", fmt.Sprintf("%d:%d", s.Folders.UID, s.Folders.GID), inside)
	case Unmount:
		// The folder above can belong to a user who lets nobody else in.
		return s.throwaway([]string{"SYS_ADMIN", "DAC_READ_SEARCH"}, []string{Folder{Path: path.Dir(s.Path)}.at(inside, ",bind-propagation=rshared")},
			"umount", "-l", path.Join(inside, path.Base(s.Path)))
	case Pull:
		pull := []string{"pull", "--quiet", s.Image}
		if s.SignIn != nil && s.SignIn.Way == ByCroft {
			return append([]string{"--config", s.SignIn.Folder}, pull...)
		}
		return pull
	case Tag:
		return []string{"tag", s.Image, s.Ref}
	case Measure:
		seen, places := []string{s.From.at(inside, ",readonly")}, []string{inside}
		if len(s.Also) > 0 {
			seen, places = nil, nil
			for i, folder := range append([]Folder{s.From}, s.Also...) {
				places = append(places, fmt.Sprintf("%s/%d", inside, i+1))
				seen = append(seen, folder.at(places[i], ",readonly"))
			}
		}
		return s.throwaway([]string{"DAC_READ_SEARCH"}, seen, "du", append([]string{"-x", "-s", "-k"}, places...)...)
	case Copy:
		return s.throwaway([]string{"CHOWN", "DAC_OVERRIDE", "FOWNER", "FSETID"},
			[]string{s.From.at(inside+"/from", ",readonly"), s.To.at(inside+"/to", "")}, "cp", "-a", inside+"/from/.", inside+"/to/")
	case MakeInMount:
		return s.InMount.args(s)
	case Empty, Forget, Wipe:
		return s.throwaway([]string{"DAC_OVERRIDE", "FOWNER"}, []string{s.To.at(inside, "")}, "find", inside, "-xdev", "-mindepth", "1", "-delete")
	}
	if s.Compose == nil {
		return nil
	}
	switch s.Do {
	case ComposeStop:
		return s.Compose.Args(append([]string{"stop"}, s.Services...)...)
	case ComposeStart:
		return s.Compose.Args(append([]string{"start"}, s.Services...)...)
	case ComposeUp:
		return s.Compose.Args(append([]string{"up", "--detach", "--no-deps", "--no-build", "--pull", "never"}, s.Services...)...)
	case ComposeAll:
		return s.Compose.Args("up", "--detach", "--no-build", "--pull", "missing", "--remove-orphans")
	case ComposeDown:
		return s.Compose.Args("down")
	default:
		return nil
	}
}

// Peek returns the arguments that make docker print the name of one thing in
// From. It prints nothing if the folder is empty.
func (s Step) Peek() []string {
	return s.throwaway([]string{"DAC_READ_SEARCH"}, []string{s.From.at(inside, ",readonly")}, "find", inside, "-mindepth", "1", "-maxdepth", "1", "-print", "-quit")
}

// throwaway runs one program from an image that is already here. It gets no
// network and only the permissions it needs.
func (s Step) throwaway(permissions, mounts []string, program string, args ...string) []string {
	user := "0"
	if f := s.InMount; f != nil {
		user = fmt.Sprintf("%d:%d", f.UID, f.GID)
	}
	list := []string{"run", "--rm", "--pull", "never", "--network", "none", "--user", user, "--cap-drop", "ALL"}
	for _, p := range permissions {
		list = append(list, "--cap-add", p)
	}
	for _, m := range mounts {
		list = append(list, "--mount", m)
	}
	return append(append(list, "--entrypoint", program, s.Image), args...)
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_-]+$`)

// Command is the step as you would type it, or exactly what Croft sends or writes.
func (s Step) Command() string {
	switch s.Do {
	case Tune:
		return s.Tuning.command(s.Container)
	case Seek:
		return s.Search.command(s.Container)
	case EditFile:
		return s.Edit.command()
	case MakeFolders:
		return strings.Join(s.Folders.Paths, "\n   ")
	case WriteFile:
		if s.File.From != "" {
			return s.File.Path + "\n     from " + s.File.From + "\n     Croft uses it only if its SHA-256 is " + s.File.SHA256 + "."
		}
		if s.File.Typed != "" {
			return s.File.Path + "\n     | (your " + s.File.Typed + ", which Croft doesn't show because it holds a key)"
		}
		if s.File.Old != "" {
			return s.File.Path + "\n     " + strings.Join(s.File.change(), "\n     ")
		}
		return s.File.Path + "\n     | " + strings.ReplaceAll(strings.TrimSuffix(s.File.Text, "\n"), "\n", "\n     | ")
	case Add:
		return s.Entry.command(s.Container)
	case ShareQuality:
		return s.Sharing.command(*s.Entry, s.Container)
	case Remove:
		if d := s.Entry.Drop; d != nil {
			return fmt.Sprintf("%s %s to container %s, with %s.", d.Method, d.Path, s.Container, d.Body)
		}
		return "DELETE " + s.Entry.Delete + " to container " + s.Container + ", with the number that " + s.Entry.App + " gave it."
	case Move:
		return "PUT " + withQuery(s.Entry.Put, s.Entry.PutQuery) + " to container " + s.Container + ". This sends the whole entry back, with only the address changed. Croft skips this if the entry isn't at the first address any more."
	case Hold:
		return s.Entry.Hold.command(s.Container) + "\n   PUT " + withQuery(s.Entry.Put, s.Entry.PutQuery) + " to container " + s.Container + ". This sends the whole entry back, with only the tags changed. Croft skips what is done already."
	case Release:
		return "PUT " + withQuery(s.Entry.Put, s.Entry.PutQuery) + " to container " + s.Container + ". This sends the whole entry back, without that tag. Croft skips this if it doesn't have the tag."
	case OpenUp:
		return s.Opening.command()
	case WaitFor:
		return s.Wait.command(s.Container)
	case SwitchOn:
		return s.Entry.commandOn(s.Container)
	case ClaimApp:
		return s.Claim.command(s.Container)
	case Send:
		return s.Round.command(s.Container)
	case TryFilm:
		return s.Film.command(s.Container)
	case Set:
		return fmt.Sprintf("PUT %s to container %s. This sends the whole entry back, with only the %s changed.", s.Setting.path(), s.Container, s.Setting.Field)
	}
	words := append([]string{"docker"}, s.Docker()...)
	if s.SignIn != nil && s.SignIn.Way == ByHand {
		words = slices.Insert(words, 1, "--config", "a new folder with your "+s.SignIn.Name)
	}
	for i, w := range words {
		if !plainWord.MatchString(w) {
			words[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
	}
	return strings.Join(words, " ")
}

// step describes something to do to a's container.
func (a app) step(do Action) Step {
	return Step{Do: do, Container: a.container.Name, ID: a.container.ID}
}

// simply is a fix with one step, which a person can also type.
func (a app) simply(say string, do Action) *Fix {
	step := a.step(do)
	return &Fix{Say: say, Command: step.Command(), Steps: []Step{step}}
}
