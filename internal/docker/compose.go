package docker

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// Compose says which Compose files made a container. The labels are from
// https://github.com/docker/compose/blob/v5.8.1/pkg/api/labels.go
type Compose struct {
	Project string `json:"project"`
	Service string `json:"service"`
	// Dir is the folder that the files' own paths start from.
	Dir      string   `json:"dir"`
	Files    []string `json:"files"`
	EnvFiles []string `json:"env_files,omitempty"`
	// Hash stands for the settings that the container was made with.
	Hash string `json:"-"`
}

const (
	composeLabel = "com.docker.compose."
	projectLabel = composeLabel + "project"
)

func madeBy(labels map[string]string) *Compose {
	list := func(name string) []string {
		if labels[composeLabel+name] == "" {
			return nil
		}
		return strings.Split(labels[composeLabel+name], ",")
	}
	c := Compose{
		Project: labels[projectLabel], Service: labels[composeLabel+"service"], Dir: labels[composeLabel+"project.working_dir"],
		Files: list("project.config_files"), EnvFiles: list("project.environment_file"), Hash: labels[composeLabel+"config-hash"],
	}
	if c.Project == "" || c.Service == "" || c.Dir == "" || c.Files == nil || labels[composeLabel+"oneoff"] == "True" {
		return nil
	}
	return &c
}

// Args returns the arguments that make the docker program work on these files.
func (c Compose) Args(more ...string) []string {
	args := []string{"compose", "--project-name", c.Project, "--project-directory", c.Dir}
	for _, file := range c.Files {
		args = append(args, "--file", file)
	}
	for _, file := range c.EnvFiles {
		args = append(args, "--env-file", file)
	}
	return append(args, more...)
}

// SameStack reports whether two containers come from the same files.
func (c Compose) SameStack(other *Compose) bool {
	return other != nil && c.Project == other.Project && c.Dir == other.Dir && slices.Equal(c.Files, other.Files) && slices.Equal(c.EnvFiles, other.EnvFiles)
}

// Hash returns what a container made from these files now would have as its
// hash. It only reads the files.
func Hash(ctx context.Context, c Compose) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", c.Args("config", "--hash", c.Service)...).Output() //nolint:gosec // There is no shell, and the arguments come from Docker's labels.
	if failed, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", fmt.Errorf("docker compose said %q", Tail(strings.Join(strings.Fields(string(failed.Stderr)), " ")))
	}
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out)) // "service hash"
	if len(fields) != 2 || fields[0] != c.Service {
		return "", errors.New("docker compose gave an answer that Croft doesn't understand")
	}
	return fields[1], nil
}

// badLine matches the start of what Compose says about a line that it can't
// read in a file with variables. It repeats the line after that.
// https://github.com/compose-spec/compose-go/blob/v2.17.0/dotenv/parser.go
var badLine = regexp.MustCompile(`(?s)(unexpected character|unterminated quoted value|nvalid template).*`)

// Tail returns the end of what the docker program wrote. Its warnings come
// first, and the reason comes last.
func Tail(text string) string {
	const most = 300
	text = badLine.ReplaceAllString(text, "$1 (Croft hides the rest, because it can hold a password)")
	if runes := []rune(text); len(runes) > most {
		return "…" + string(runes[len(runes)-most:])
	}
	return text
}

// reference matches an image's name and tag, such as "example.org:5000/a/b:1".
// https://github.com/distribution/reference/blob/v0.6.0/reference.go
var reference = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*(:[0-9]+)?(/[a-z0-9]+([._-]+[a-z0-9]+)*)*(:[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127})?$`)

// Newest asks the image's registry which image a tag stands for now. have
// reports whether that is the one with this ID.
func (c *Client) Newest(ctx context.Context, image, id string) (digest string, have bool, err error) {
	if !reference.MatchString(image) {
		return "", false, fmt.Errorf("%q isn't the name of an image with a tag", image)
	}
	var newest struct {
		Descriptor struct{ Digest string }
	}
	if err := c.get(ctx, "/distribution/"+image+"/json", &newest); err != nil {
		return "", false, err
	}
	digest = newest.Descriptor.Digest
	if !strings.HasPrefix(digest, "sha256:") {
		return "", false, errors.New("the registry didn't say which image is the newest")
	}
	have, err = c.Has(ctx, id, image, digest)
	return digest, have, err
}

// ImageID returns the ID of the image that a name stands for on this machine.
func (c *Client) ImageID(ctx context.Context, image string) (string, error) {
	var found struct{ ID string }
	err := c.get(ctx, "/images/"+(&url.URL{Path: image}).EscapedPath()+"/json", &found)
	return found.ID, err
}

// Version returns what an image on this machine says about its version. It is
// empty if the image isn't here, or doesn't say.
func (c *Client) Version(ctx context.Context, image string) string {
	var found struct {
		Config struct{ Labels map[string]string }
	}
	if err := c.get(ctx, "/images/"+(&url.URL{Path: image}).EscapedPath()+"/json", &found); err != nil {
		return ""
	}
	return versionIn(found.Config.Labels)
}

// Has reports whether the image with this ID came from image's repository with this digest.
func (c *Client) Has(ctx context.Context, id, image, digest string) (bool, error) {
	var mine struct{ RepoDigests []string }
	if err := c.get(ctx, "/images/"+url.PathEscape(id)+"/json", &mine); err != nil {
		return false, err
	}
	return slices.ContainsFunc(mine.RepoDigests, func(d string) bool {
		repository, at, _ := strings.Cut(d, "@")
		return at == digest && lastPart(repository) == lastPart(image)
	}), nil
}

// lastPart returns "b" for "example.org/a/b:1".
func lastPart(image string) string {
	name := image[strings.LastIndex(image, "/")+1:]
	name, _, _ = strings.Cut(name, "@")
	name, _, _ = strings.Cut(name, ":")
	return name
}
