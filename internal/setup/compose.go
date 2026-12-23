package setup

import (
	"fmt"
	"maps"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// Every container has the shared folders at the same path, so that an app can
// use a path that another app gives it, and a link leads to the same file.
//
// An app that saves in two of them gets the folder around them as one share.
// Files can't be linked from one share to another, even on one disk.
//
// An app whose image wants a folder at a place of its own gets only that folder.
const shared = "/data"

// A service is one app in a Compose file. The order here is the order in the file.
type service struct {
	Image         string                `yaml:"image"`
	ContainerName string                `yaml:"container_name"`
	Restart       string                `yaml:"restart"`
	User          quoted                `yaml:"user,omitempty"`
	Command       []string              `yaml:"command,omitempty"`
	NetworkMode   string                `yaml:"network_mode,omitempty"`
	DependsOn     map[string]dependency `yaml:"depends_on,omitempty"`
	CapAdd        []string              `yaml:"cap_add,omitempty"`
	Devices       []string              `yaml:"devices,omitempty"`
	SecurityOpt   []string              `yaml:"security_opt,omitempty"`
	EnvFile       []string              `yaml:"env_file,omitempty"`
	Environment   map[string]string     `yaml:"environment,omitempty"`
	Ports         []quoted              `yaml:"ports,omitempty"`
	Volumes       []string              `yaml:"volumes,omitempty"`
}

// quoted is text that some YAML readers would take for a number, such as "53:53".
type quoted string

// MarshalYAML implements yaml.Marshaler.
func (q quoted) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.DoubleQuotedStyle, Value: string(q)}, nil
}

type dependency struct {
	Condition string `yaml:"condition"`
	// Restart makes Compose restart this app when it restarts the other one.
	Restart bool `yaml:"restart"`
}

// Compose writes the Compose file.
func (s Stack) Compose() ([]byte, error) {
	services := make([]service, len(s.Apps))
	index := map[string]int{}
	for i, p := range s.Apps {
		index[p.ID] = i
		var err error
		if services[i], err = s.service(p); err != nil {
			return nil, err
		}
	}
	ports := s.ports()
	for i, p := range s.Apps {
		// An app that uses a VPN's network has no ports of its own.
		home := i
		if vpn := s.vpnFor(p); vpn != nil {
			home = index[vpn.ID]
			services[i].NetworkMode = "service:" + vpn.ID
			services[i].DependsOn = map[string]dependency{vpn.ID: {Condition: ready(*vpn), Restart: true}}
		}
		for _, name := range slices.Sorted(maps.Keys(p.Run.Ports)) {
			at := ports[p.ID+"/"+name]
			if p.Run.PortEnv != "" && name == p.API.Port {
				services[i].Environment[p.Run.PortEnv] = strconv.Itoa(at.inside)
			}
			published := fmt.Sprintf("%d:%d", at.outside, at.inside)
			if !slices.Contains(s.open, p.ID) {
				published = "127.0.0.1:" + published
			}
			services[home].Ports = append(services[home].Ports, quoted(published))
		}
	}

	list := &yaml.Node{Kind: yaml.MappingNode}
	for i, p := range s.Apps {
		var body yaml.Node
		if err := body.Encode(services[i]); err != nil {
			return nil, err
		}
		key := &yaml.Node{Kind: yaml.ScalarNode, Value: p.ID}
		if p.Run.Permissions != nil {
			key.HeadComment = "# " + p.Run.Permissions.Why
		}
		list.Content = append(list.Content, key, &body)
	}
	notes := written{Wanted: s.choices(), Ports: map[string]int{}, Logins: s.logins, Owners: s.owners}
	for name, at := range ports {
		notes.Ports[name] = at.outside
	}
	var croft yaml.Node
	if err := croft.Encode(notes); err != nil {
		return nil, err
	}
	file := &yaml.Node{Kind: yaml.MappingNode, HeadComment: "# Croft wrote this file. To change it, change croft.yaml and run croft setup again.", Content: []*yaml.Node{
		{Kind: yaml.ScalarNode, Value: "name"}, {Kind: yaml.ScalarNode, Value: Project},
		{Kind: yaml.ScalarNode, Value: "services"}, list,
		{Kind: yaml.ScalarNode, Value: "x-croft"}, &croft,
	}}
	text, err := yaml.Dump(file, yaml.WithIndent(2), yaml.WithCompactSeqIndent(false))
	return seal(text), err
}

// A port is where an app answers, in its container and on this machine.
type port struct{ inside, outside int }

// ports gives every app its ports, by app and name. If something else has the
// usual one on this machine, the app gets the next that is free. An app that is
// there already keeps the ones it has.
func (s Stack) ports() map[string]port {
	ports, taken := map[string]port{}, map[int]bool{}
	for _, p := range s.Apps {
		for name := range p.Run.Ports {
			taken[s.outside[p.ID+"/"+name]] = true
		}
	}
	for _, p := range s.Apps {
		for _, name := range slices.Sorted(maps.Keys(p.Run.Ports)) {
			at := port{s.inner(p, name), p.Run.Ports[name]}
			if has := s.outside[p.ID+"/"+name]; has != 0 {
				at.outside = has
			} else {
				for taken[at.outside] || s.busy[at.outside] {
					at.outside++
				}
				taken[at.outside] = true
			}
			if p.Run.PortEnv != "" && name == p.API.Port {
				at.inside = at.outside
			}
			ports[p.ID+"/"+name] = at
		}
	}
	return ports
}

// image names the image that the app has already, or else the one that the rig tested.
func (s Stack) image(p pack.Pack) string {
	if has := s.images[p.ID]; has != "" {
		return has
	}
	image := p.Run.Image + ":" + p.Run.Version
	if p.Run.Digest == "" {
		return image // It isn't public, so nobody could look up which one that is.
	}
	return image + "@" + p.Run.Digest
}

func (s Stack) service(p pack.Pack) (service, error) {
	r := p.Run
	made := service{
		Image:         s.image(p),
		ContainerName: s.container(p),
		Restart:       "unless-stopped",
		Command:       r.Command,
		Environment:   map[string]string{"TZ": s.Timezone},
	}
	for name, value := range r.Env {
		filled, err := engine.Fill(value, s.values(p, nil))
		if err != nil {
			return service{}, fmt.Errorf("%s, %s: %w", p.Name, name, err)
		}
		made.Environment[name] = fmt.Sprint(filled)
	}
	if p.TakesCode() && slices.Contains(s.logins, p.ID) { // It stays there, or the app would start again for nothing.
		maps.Copy(made.Environment, r.Takes.Env)
	}
	switch {
	case len(r.UserEnv) == 2:
		made.Environment[r.UserEnv[0]], made.Environment[r.UserEnv[1]] = strconv.Itoa(s.UID), strconv.Itoa(s.GID)
	case r.AnyUser:
		made.User = quoted(fmt.Sprintf("%d:%d", s.UID, s.GID))
	}
	if r.Permissions != nil {
		made.CapAdd, made.Devices, made.SecurityOpt = r.Permissions.Capabilities, r.Permissions.Devices, r.Permissions.Security
	}
	if r.Details != "" {
		made.EnvFile = []string{s.detailsFile(p)}
	}
	if r.EnvFile != "" {
		made.EnvFile = append(made.EnvFile, s.onMachine(p, r.EnvFile))
	}
	for _, name := range slices.Sorted(maps.Keys(r.Folders)) {
		made.Volumes = append(made.Volumes, s.settings(p, name)+":"+r.Folders[name])
	}
	made.Volumes = append(made.Volumes, s.shares(p)...)
	return made, nil
}

// settings holds the folders of all apps. Only the owner can open it, because some
// apps let everybody read the file with their key. Docker shares the folders in it
// one by one, so the apps don't notice.
const settings = "/settings"

// settings is where the machine keeps one of the app's own folders.
func (s Stack) settings(p pack.Pack, name string) string {
	return s.Folder + settings + "/" + p.ID + "/" + name
}

// detailsFile is what only the user knows, such as the login for a VPN.
func (s Stack) detailsFile(p pack.Pack) string { return s.Folder + "/" + p.ID + ".env" }

// shares returns the shared folders that the app needs.
func (s Stack) shares(p pack.Pack) []string {
	if s.cameOver(p) {
		return s.wanted.Moved.Shares
	}
	var one, parts []string
	writes := 0
	streams := ""
	for _, n := range p.Needs {
		if n.Folder == "" || n.Folder == pack.Streams && !s.streams() {
			continue
		}
		option := ""
		if n.Access == pack.Read {
			option = ":ro"
		}
		if n.Part != "" {
			parts = append(parts, s.Folder+shared+"/"+n.Folder+"/"+n.Part+":"+n.At+option)
			continue
		}
		if n.Folder == pack.Streams {
			// The mount can come, or come back, while the app runs, and the app has
			// to see that. So it doesn't wait for the mount, and films on disk play
			// without it.
			option, streams = option+",rslave", ":rslave"
		}
		if n.Access == pack.Write {
			writes++
		}
		inside := shared + "/" + n.Folder
		one = append(one, s.Folder+inside+":"+inside+option)
	}
	for _, folder := range p.Provides {
		one = append(one, s.Folder+shared+"/"+folder+":"+shared+"/"+folder+":rshared")
	}
	if writes > 1 {
		one = []string{s.Folder + shared + ":" + shared + streams}
	}
	return s.withOldShares(p, append(one, parts...))
}

// vpnFor returns the VPN that the app's traffic goes through, if any.
func (s Stack) vpnFor(p pack.Pack) *pack.Pack {
	if vpns := s.doing(pack.VPN); p.VPNNeed() != nil && len(vpns) > 0 {
		return &vpns[0]
	}
	return nil
}

// ready is what Docker waits for before it starts an app that needs p.
func ready(p pack.Pack) string {
	if slices.ContainsFunc(p.Checks, func(k pack.Check) bool { return k.Healthy }) {
		return "service_healthy" // The pack says that the image has a health test.
	}
	return "service_started"
}

// Notes says what the user has to do, or should know, before starting the stack.
func (s Stack) Notes() []string {
	var notes []string
	for _, d := range s.Details() {
		notes = append(notes, d.Say)
	}
	return append(notes, s.dangers()...)
}

// dangers says which apps go without something that keeps the user safe.
func (s Stack) dangers() []string {
	var notes []string
	for _, p := range s.Apps {
		if need := p.VPNNeed(); need != nil && s.vpnFor(p) == nil {
			notes = append(notes, fmt.Sprintf("%s doesn't go through a VPN. %s", p.Name, need.Why))
		}
	}
	return notes
}
