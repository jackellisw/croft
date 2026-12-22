package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/jackellisw/croft/internal/docker"
)

// EditFile changes one line of a Compose file.
const EditFile Action = "edit"

// An Edit is a change to one line of a file.
type Edit struct {
	File string `json:"file"`
	// Line counts from 1. Old and New are the whole line.
	Line int    `json:"line"`
	Old  string `json:"old"`
	New  string `json:"new"`
	// Before and After stand for the whole file, so that Croft never writes
	// over someone else's change.
	Before string `json:"before"`
	After  string `json:"after"`
	// Service and Target name the shared folder that this is about. Nothing
	// else in the stack may change.
	Service string `json:"service"`
	Target  string `json:"target"`
}

func (e Edit) say() string {
	return fmt.Sprintf("In %s, change line %d.", clean(e.File), e.Line)
}

func (e Edit) command() string {
	return fmt.Sprintf("- %s\n   + %s", strings.TrimSpace(clean(e.Old)), strings.TrimSpace(clean(e.New)))
}

func (e Edit) back() Edit {
	e.Old, e.New, e.Before, e.After = e.New, e.Old, e.After, e.Before
	return e
}

// Apply returns the file with the line changed. It fails if the file isn't the
// one that the edit was made for. A file that already has the change stays as it is.
func (e Edit) Apply(file []byte) ([]byte, error) {
	switch sum(file) {
	case e.After:
		return file, nil
	case e.Before:
	default:
		return nil, fmt.Errorf("someone changed %s in the meantime", clean(e.File))
	}
	lines := strings.SplitAfter(string(file), "\n")
	if e.Line < 1 || e.Line > len(lines) || strings.TrimRight(lines[e.Line-1], "\r\n") != e.Old {
		return nil, fmt.Errorf("croft can't find line %d of %s", e.Line, clean(e.File))
	}
	lines[e.Line-1] = strings.Replace(lines[e.Line-1], e.Old, e.New, 1)
	changed := []byte(strings.Join(lines, ""))
	if sum(changed) != e.After {
		return nil, fmt.Errorf("the change to %s didn't come out as planned", clean(e.File))
	}
	return changed, nil
}

func sum(file []byte) string {
	s := sha256.Sum256(file)
	return hex.EncodeToString(s[:])
}

// followMounts makes a container see mounts that appear in a shared folder later.
func followMounts(options []string) []string {
	kinds := []string{"private", "rprivate", "shared", "rshared", "slave", "rslave"}
	return append(slices.DeleteFunc(options, func(o string) bool { return slices.Contains(kinds, o) }), "rslave")
}

// allowWriting takes away that a shared folder is read-only.
func allowWriting(options []string) []string {
	return slices.DeleteFunc(options, func(o string) bool { return o == "ro" })
}

// editShare returns the steps that change the options of one of a's shared
// folders in its Compose file, and make the container again. It returns nil if
// Croft can't be sure that nothing else would change.
// See docs/decisions/0003-patch-existing-compose-files.md.
func (p planner) editShare(ctx context.Context, a app, m docker.Mount, change func([]string) []string) []Step {
	c := a.container
	if c.Compose == nil || p.cfg.ComposeFile == nil {
		return nil
	}
	if slices.ContainsFunc(p.containers, func(o docker.Container) bool {
		return o.NetworkOf != "" && (o.NetworkOf == c.ID || o.NetworkOf == c.Name)
	}) {
		return nil // It would lose its network.
	}
	if id, err := p.cfg.Docker.ImageID(ctx, c.Image); err != nil || id != c.ImageID {
		return nil // Making the container again would also update it.
	}
	var found []Edit
	for _, file := range c.Compose.Files {
		if !filepath.IsAbs(file) {
			return nil
		}
		text, err := p.cfg.ComposeFile(file)
		if err != nil {
			return nil
		}
		edits, ok := shareEdits(text, c.Compose.Service, path.Clean(m.Destination), change)
		if !ok {
			return nil
		}
		for _, e := range edits {
			e.File = file
			found = append(found, e)
		}
	}
	if len(found) != 1 || found[0].Old == found[0].New {
		return nil
	}
	edit, up := a.step(EditFile), a.step(ComposeUp)
	edit.Edit, edit.Compose = &found[0], c.Compose
	up.Compose, up.Services = c.Compose, []string{c.Compose.Service}
	return []Step{edit, up}
}

// shareEdits finds the lines that share a folder with a service at target. ok
// is false if the service gets its settings from somewhere else as well.
func shareEdits(file []byte, service, target string, change func([]string) []string) (edits []Edit, ok bool) {
	var doc yaml.Node
	if err := yaml.Unmarshal(file, &doc); err != nil || len(doc.Content) != 1 {
		return nil, false
	}
	root := doc.Content[0]
	services := field(root, "services")
	if field(root, "x-croft") != nil {
		return nil, false // Croft wrote the whole file, and only croft setup may change it.
	}
	if field(root, "include") != nil || services != nil && services.Kind != yaml.MappingNode {
		return nil, false
	}
	own := field(services, service)
	if own == nil {
		return nil, true // It is in another of the files.
	}
	if own.Kind != yaml.MappingNode || own.Anchor != "" || field(own, "extends") != nil {
		return nil, false
	}
	volumes := field(own, "volumes")
	if volumes == nil {
		return nil, true
	}
	if volumes.Kind != yaml.SequenceNode || volumes.Anchor != "" {
		return nil, false
	}
	lines := strings.Split(string(file), "\n")
	for _, item := range volumes.Content {
		if item.Kind != yaml.ScalarNode || item.Anchor != "" || strings.Contains(item.Value, "$") || item.Line > len(lines) {
			continue
		}
		parts := strings.Split(item.Value, ":")
		if len(parts) < 2 || len(parts) > 3 || path.Clean(parts[1]) != target {
			continue
		}
		var options []string
		if len(parts) == 3 {
			options = strings.Split(parts[2], ",")
		}
		next := parts[0] + ":" + parts[1]
		if options = change(options); len(options) > 0 {
			next += ":" + strings.Join(options, ",")
		}
		old := strings.TrimRight(lines[item.Line-1], "\r")
		if strings.Count(old, item.Value) != 1 {
			return nil, false // It is written in a way that Croft doesn't expect.
		}
		e := Edit{Line: item.Line, Old: old, New: strings.Replace(old, item.Value, next, 1), Before: sum(file), Service: service, Target: target}
		all := slices.Clone(lines)
		all[item.Line-1] = strings.Replace(all[item.Line-1], item.Value, next, 1)
		e.After = sum([]byte(strings.Join(all, "\n")))
		edits = append(edits, e)
	}
	return edits, true
}

// field returns the value of a name in a YAML mapping.
func field(node *yaml.Node, name string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == name {
			return node.Content[i+1]
		}
	}
	return nil
}
