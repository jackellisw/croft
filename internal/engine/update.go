package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/mounts"
)

// An Update is everything it takes to move one app to a new image, and back again.
type Update struct {
	// Container and App name what is updated.
	Container, App string
	// Newest is the digest of the new image.
	Newest string
	// To is the version of that image, if anything names it.
	To    string
	Steps []Step
	// Back puts the old image and the old data back.
	Back []Return
	// Copies are the folders that hold the old data afterwards.
	Copies []string
	// Affects names the containers that stop during the update.
	Affects []string
	// Breaking is what the pack says about going back.
	Breaking []string
}

// A Return is one step on the way back. Croft takes it if the update got as
// far as starting step From, counted from 1, but not step Until. An Until of 0
// means there is no limit.
type Return struct {
	Step
	From  int `json:"from_step"`
	Until int `json:"until_step,omitempty"`
}

// A Refusal says why Croft can't update an app.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// UpToDate means there is nothing to update.
const UpToDate Refusal = "it already has the newest image"

// ComposeHash returns the hash that a container made now would have.
type ComposeHash func(context.Context, docker.Compose) (string, error)

// A Pinned is the newer image for an app whose Compose file names one exact image.
type Pinned struct {
	// Image has the digest in it, and File puts it in the Compose file.
	Image string
	File  File
}

// Newer finds the newer image for such an app. Its error is a Refusal if there is none.
type Newer func(docker.Container) (Pinned, error)

// PlanUpdate works out how to update one container. It asks the image's
// registry what is new, or newer if the Compose file names an exact image. It
// changes nothing. copies is an empty place for the
// old data, and old lists the copies from earlier updates. The answer is a Refusal if Croft can't promise to undo the update.
func PlanUpdate(ctx context.Context, cfg Config, hash ComposeHash, newer Newer, container, copies string, old []string) (Update, error) {
	containers, err := cfg.Docker.Containers(ctx, variables(cfg.Packs)...)
	if err != nil {
		return Update{}, err
	}
	// A change can touch what isn't in the stack, such as a container that uses this one's network.
	all, err := cfg.Docker.Everything(ctx)
	if err != nil {
		return Update{}, err
	}
	apps, _ := recognise(containers, cfg.Packs)
	i := slices.IndexFunc(apps, func(a app) bool { return a.container.Name == container })
	if i < 0 {
		return Update{}, Refusal(fmt.Sprintf("Croft doesn't know an app in a container called %q, so it can't tell what to back up", container))
	}
	a := apps[i]
	u := Update{Container: container, App: a.name}
	c := a.container
	inDatabase, unsure := planner{cfg: cfg}.inDatabase(ctx, a)
	switch {
	case a.pack.Run != nil && !a.pack.Starts():
		return Update{}, Refusal("Croft can check " + a.name + ", but it can't update it yet")
	case !c.State.Running || c.State.Paused || c.State.Restarting:
		return Update{}, Refusal(a.name + " isn't running. Fix that first, so that Croft can tell whether the update broke anything")
	case c.Compose == nil:
		return Update{}, Refusal("Docker Compose didn't start " + a.name + ", so Croft can't tell how to start it again")
	case stillLoading(ctx, planner{cfg: cfg, containers: containers, apps: apps}, i):
		return Update{}, Refusal(a.name + " isn't ready yet, and an update would make it begin again. Try later")
	case inDatabase:
		return Update{}, Refusal(a.name + " keeps its data in a database, and Croft can't copy that yet. So it couldn't undo the update")
	}
	if unsure {
		u.Breaking = append(u.Breaking, "Croft can't read all of "+a.name+"'s settings, so it can't tell whether its data is in a database. If it is, Croft can't bring that data back.")
	}
	together, err := withSharedNetwork(all, c)
	if err != nil {
		return Update{}, err
	}
	if err := keepImages(ctx, cfg, together[1:]); err != nil {
		return Update{}, err
	}
	var services []string
	for _, each := range together {
		if err := asWritten(ctx, hash, each); err != nil {
			return Update{}, err
		}
		services = append(services, each.Compose.Service)
		u.Affects = append(u.Affects, each.Name)
	}
	if a.provides() {
		for _, o := range all {
			stranger := app{container: o}
			if o.State.Running && !slices.ContainsFunc(apps, func(known app) bool { return known.container.ID == o.ID }) && !stranger.follows(a) {
				u.Breaking = append(u.Breaking, fmt.Sprintf("Croft doesn't know the app in container %s. It loses the mount until you restart it, because it only sees a mount that was there first.", o.Name))
			}
		}
	}
	for _, other := range apps {
		if !a.provides() || !other.container.State.Running || !other.uses(a) || other.follows(a) {
			continue
		}
		return Update{}, Refusal(fmt.Sprintf("%s would lose the mount, because it only sees a mount that was there first. Add :rslave to that folder of %s in your Compose file, and start it again", other.name, other.name))
	}
	in, err := cfg.SignIns.For(a.pack, c.Image)
	if err != nil {
		return Update{}, err
	}
	var pinned *Pinned
	if strings.Contains(c.Image, "@") {
		found, err := newer(c)
		if err != nil {
			return Update{}, err
		}
		pinned = &found
		_, u.Newest, _ = strings.Cut(found.Image, "@")
		u.To = newVersion(ctx, cfg, a, found.Image, u.Newest)
	} else {
		digest, have, err := "", false, error(nil)
		if in == nil {
			digest, have, err = cfg.Docker.Newest(ctx, c.Image, c.ImageID)
		} else {
			digest, have, err = cfg.SignIns.newest(ctx, cfg.Docker, c.Image, c.ImageID, *in)
		}
		if no, ok := errors.AsType[Refusal](err); ok {
			return Update{}, no
		}
		if err != nil {
			return Update{}, fmt.Errorf("croft can't find out what is new for %s: %w", a.name, err)
		}
		if have {
			return Update{}, UpToDate
		}
		u.Newest = digest
		u.To = newVersion(ctx, cfg, a, c.Image, digest)
	}
	table, err := cfg.HostMounts()
	if err != nil {
		return Update{}, err
	}
	data, err := a.data(table)
	if err != nil {
		return Update{}, err
	}
	if !copyable(copies) {
		return Update{}, Refusal(fmt.Sprintf("Croft can't keep a copy in %q, because its name has a comma, a quote or a line break in it", copies))
	}
	u.plan(a, pinned, in, data, services, copies, old)
	if pinned == nil {
		err = u.sharedName(ctx, cfg, all, c)
	}
	return u, err
}

// stillLoading reports whether the app at i isn't ready yet.
func stillLoading(ctx context.Context, p planner, i int) bool {
	if !p.apps[i].canLoad() {
		return false
	}
	p.findPorts(ctx)
	return p.loading(ctx, p.apps[i]) != ""
}

// plan fills in the steps. The order matters: nothing that the old version
// needs changes before there is a whole copy of its data.
func (u *Update) plan(a app, pinned *Pinned, in *SignIn, data []Folder, services []string, copies string, old []string) {
	c := a.container
	tagless, _ := splitTag(c.Image)
	newest := tagless + "@" + u.Newest
	// Compose has to find the new image under the name in its file, and the old one after an undo.
	name, unname := Step{Do: Tag, Image: newest, Ref: c.Image}, Step{Do: Tag, Image: c.ImageID, Ref: c.Image}
	if pinned != nil {
		newest = pinned.Image
		undone := pinned.File
		undone.Old, undone.Text = undone.Text, undone.Old
		name, unname = Step{Do: WriteFile, File: &pinned.File}, Step{Do: WriteFile, File: &undone}
	}
	do := func(step Step) int {
		step.Container = c.Name
		u.Steps = append(u.Steps, step)
		return len(u.Steps)
	}
	back := func(from, until int, step Step) {
		step.Container = c.Name
		u.Back = append(u.Back, Return{Step: step, From: from, Until: until})
	}
	compose := func(action Action) Step { return Step{Do: action, Compose: c.Compose, Services: services} }

	do(Step{Do: Pull, Image: newest, SignIn: in})
	// Without a name of its own, "docker image prune" would delete the old image.
	do(Step{Do: Tag, Image: c.ImageID, Ref: "croft-undo/" + strings.ToLower(c.Name) + ":" + path.Base(copies)})
	for i, folder := range data {
		u.Copies = append(u.Copies, filepath.Join(copies, strconv.Itoa(i+1)))
		do(Step{Do: Measure, Image: c.ImageID, From: folder, To: Folder{Path: u.Copies[i]}})
	}
	stopped := do(compose(ComposeStop))
	for i, folder := range data {
		do(Step{Do: Copy, Image: c.ImageID, From: folder, To: Folder{Path: u.Copies[i]}})
	}
	for _, folder := range old {
		if len(u.Copies) > 0 {
			do(Step{Do: Forget, Image: c.ImageID, From: Folder{Path: u.Copies[0]}, To: Folder{Path: folder}})
		}
	}
	named := do(name)
	up := do(compose(ComposeUp))

	back(up, 0, compose(ComposeStop))
	for i, folder := range data {
		back(up, 0, Step{Do: Empty, Image: c.ImageID, From: Folder{Path: u.Copies[i]}, To: folder})
		back(up, 0, Step{Do: Copy, Image: c.ImageID, From: Folder{Path: u.Copies[i]}, To: folder})
	}
	back(named, 0, unname)
	back(up, 0, compose(ComposeUp))
	back(stopped, up, compose(ComposeStart))
	for _, b := range a.pack.Breaking {
		u.Breaking = append(u.Breaking, b.Say)
	}
}

// withSharedNetwork returns the container and every running one that uses its
// network. Those lose it when the container is made again.
func withSharedNetwork(containers []docker.Container, c docker.Container) ([]docker.Container, error) {
	together := []docker.Container{c}
	for _, other := range containers {
		if other.NetworkOf == "" || other.NetworkOf != c.ID && other.NetworkOf != c.Name || !other.State.Running {
			continue
		}
		if !c.Compose.SameStack(other.Compose) {
			return nil, Refusal(fmt.Sprintf("Container %s uses the network of %s, but it isn't in the same Compose file, so Croft can't restart them together", other.Name, c.Name))
		}
		together = append(together, other)
	}
	return together, nil
}

// sharedName looks at the other containers that use c's image under the same
// name. The update moves that name for them too.
func (u *Update) sharedName(ctx context.Context, cfg Config, containers []docker.Container, c docker.Container) error {
	now, err := cfg.Docker.ImageID(ctx, c.Image)
	if err != nil {
		return nil //nolint:nilerr // Nothing has the name now, so there is nothing to put back.
	}
	renamed := false
	for _, other := range containers {
		switch {
		case other.ID == c.ID || other.Image != c.Image:
		case other.ImageID == c.ImageID:
			u.Breaking = append(u.Breaking, fmt.Sprintf("Container %s uses the same image name. The next docker compose up gives it the new version too, without a copy of its data. To keep a copy, run this straight after: croft update %s", other.Name, other.Name))
		case other.ImageID == now && !renamed:
			// The other one runs the new version already. On the way back, the name
			// is the old image only until c has started with it.
			old := u.Back[slices.IndexFunc(u.Back, func(b Return) bool { return b.Do == Tag })]
			u.Back = append(u.Back, Return{Step: Step{Do: Tag, Container: c.Name, Image: now, Ref: c.Image}, From: old.From})
			renamed = true
		}
	}
	return nil
}

// keepImages makes sure that Docker Compose would make these containers again
// from the image that they run now. If someone has downloaded a newer one, that
// would be an update without a copy of the data.
func keepImages(ctx context.Context, cfg Config, containers []docker.Container) error {
	for _, c := range containers {
		if strings.Contains(c.Image, "@") {
			continue // It is one exact image.
		}
		if id, err := cfg.Docker.ImageID(ctx, c.Image); err != nil || id != c.ImageID {
			return Refusal(fmt.Sprintf("Croft has to make container %s again too, and Docker would give it another version, because %s is another image on this machine by now. Update that container first", c.Name, clean(c.Image)))
		}
	}
	return nil
}

// CanMakeAgain makes sure that the steps start containers with the settings and
// the image that they have now.
func CanMakeAgain(ctx context.Context, cfg Config, hash ComposeHash, steps []Step) error {
	containers, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return err
	}
	for _, step := range steps {
		if step.Do != ComposeUp {
			continue
		}
		for _, c := range containers {
			if c.Name != step.Container {
				continue
			}
			if err := asWritten(ctx, hash, c); err != nil {
				return err
			}
			if err := keepImages(ctx, cfg, []docker.Container{c}); err != nil {
				return err
			}
		}
	}
	return nil
}

// asWritten makes sure that the Compose file still says what the container was
// made from. If it doesn't, starting the app again would change more than the image.
func asWritten(ctx context.Context, hash ComposeHash, c docker.Container) error {
	if c.Compose == nil {
		return Refusal("Docker Compose didn't start container " + c.Name)
	}
	now, err := hash(ctx, *c.Compose)
	if err != nil {
		return Refusal(fmt.Sprintf("Croft can't read the Compose file for container %s: %v", c.Name, err))
	}
	if now != c.Compose.Hash {
		return Refusal(fmt.Sprintf("The Compose file has changes for %s that aren't running yet. Run docker compose up --detach first, and check that all is well", c.Compose.Service))
	}
	return nil
}

// data returns the folders on this machine that hold the app's data.
func (a app) data(table []mounts.Entry) ([]Folder, error) {
	if a.pack.Backup == nil {
		return nil, nil
	}
	var folders []Folder
	for _, inside := range a.pack.Backup.Include {
		m, ok := a.mountFor(inside)
		if !ok {
			return nil, Refusal(fmt.Sprintf("%s keeps its data inside its container at %s, where an update would delete it. Share that folder in your Compose file first", a.name, inside))
		}
		host, _ := a.hostPath(inside)
		if i := slices.IndexFunc(a.container.Mounts, func(other docker.Mount) bool {
			// A share from inside the same folder is part of the copy anyway, and one
			// that the app can only read holds none of its data.
			return other.RW && other.Destination != m.Destination && within(other.Destination, inside) && !within(other.Source, host) && !a.skipped(other.Destination)
		}); i >= 0 {
			return nil, Refusal(fmt.Sprintf("%s keeps some of its data in a folder of its own, %s, and Croft would copy only %s", a.name, clean(a.container.Mounts[i].Destination), inside))
		}
		// The table has real paths, and Docker keeps the one from the Compose file.
		if real, err := filepath.EvalSymlinks(host); err == nil {
			// The way to the shared folder is the owner's. What is below it is the app's.
			top, err := filepath.EvalSymlinks(m.Source)
			if err == nil && m.Name == "" && path.Join(top, strings.TrimPrefix(path.Clean(host), path.Clean(m.Source))) != real {
				return nil, Refusal(fmt.Sprintf("A part of %s is a link, and %s could change where it leads. Croft copies and empties only real folders", clean(host), a.name))
			}
			host = real
		} else if errors.Is(err, os.ErrPermission) && m.Name == "" {
			return nil, Refusal(fmt.Sprintf("Croft isn't allowed to look at %s, so it can't tell whether it is safe to copy", clean(host)))
		}
		// Croft would copy the mount as well, and empty it to put the copy back.
		if i := slices.IndexFunc(table, func(e mounts.Entry) bool { return within(e.Path, host) && path.Clean(e.Path) != path.Clean(host) }); i >= 0 {
			return nil, Refusal(fmt.Sprintf("Something else is mounted at %s, inside the folder with %s's data, so Croft can't copy that folder safely", table[i].Path, a.name))
		}
		folder := Folder{Volume: m.Name}
		if m.Name == "" {
			folder.Path, folder.Exact = host, true
		} else if path.Clean(m.Destination) != path.Clean(inside) {
			return nil, Refusal(a.name + "'s data is only part of a volume, and Croft can't copy a part")
		}
		if !copyable(folder.Path) {
			return nil, Refusal(fmt.Sprintf("Croft can't copy %q, because its name has a comma, a quote or a line break in it", folder.Path))
		}
		folders = append(folders, folder)
	}
	return folders, nil
}

// skipped reports whether a's pack says that a folder doesn't need a copy.
func (a app) skipped(inside string) bool {
	return slices.ContainsFunc(a.pack.Backup.Skip, func(skip string) bool { return within(inside, skip) })
}

// copyable reports whether Docker can share a folder with this path. It splits
// the option at commas, and reads quotes in it.
func copyable(folder string) bool { return !strings.ContainsAny(folder, ",\"\n") }

// follows reports whether a sees it when provider makes its mount again.
func (a app) follows(provider app) bool {
	for _, m := range a.container.Mounts {
		shared := slices.ContainsFunc(provider.sharedFolders(), func(f string) bool { return within(m.Source, f) || within(f, m.Source) })
		if shared && !strings.Contains(m.Propagation, "slave") && !strings.Contains(m.Propagation, "shared") {
			return false
		}
	}
	return true
}

// CanUndo makes sure that a container still runs the image it was updated to,
// with the settings in its Compose file. A container that is gone is fine. An
// empty newest stands for an update that was cut off, so any image will do.
// affects names the containers that the update stopped. No other may depend on it now.
func CanUndo(ctx context.Context, cfg Config, hash ComposeHash, container, newest string, affects []string) error {
	containers, err := cfg.Docker.Containers(ctx)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(containers, func(c docker.Container) bool { return c.Name == container })
	if i < 0 {
		return nil
	}
	c := containers[i]
	if newest != "" {
		have, err := cfg.Docker.Has(ctx, c.ImageID, c.Image, newest)
		if err != nil {
			return err
		}
		if !have {
			return Refusal(fmt.Sprintf("Container %s doesn't run the image that Croft gave it any more", container))
		}
	}
	if c.Compose != nil {
		all, err := cfg.Docker.Everything(ctx)
		if err != nil {
			return err
		}
		together, err := withSharedNetwork(all, c)
		if err != nil {
			return err
		}
		for _, other := range together {
			if !slices.Contains(affects, other.Name) {
				return Refusal(fmt.Sprintf("Container %s uses the network of %s since the update, and it would lose it", other.Name, container))
			}
		}
		if err := keepImages(ctx, cfg, together[1:]); err != nil {
			return err
		}
	}
	apps, _ := recognise(containers, cfg.Packs)
	table, err := cfg.HostMounts()
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(apps, func(a app) bool { return a.container.ID == c.ID }); i >= 0 {
		if _, err := apps[i].data(table); err != nil {
			return err
		}
	}
	return asWritten(ctx, hash, c)
}
