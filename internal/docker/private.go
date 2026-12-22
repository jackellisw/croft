package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// A Remote is an image in a registry, for this machine's kind of processor.
type Remote struct {
	// Digest names the image in the registry.
	Digest string
	// Config is the digest of its settings, which most Dockers use as its ID.
	Config string
}

// Private asks a registry which image a tag stands for now, if not everybody can
// have it. The docker program does that, with the sign-in in its settings.
// settings is the folder with those, or empty for the person's own. Croft never
// reads what is in them. It only reads the registry, and downloads no image.
func Private(ctx context.Context, settings, image string) (Remote, error) {
	if !reference.MatchString(image) {
		return Remote{}, fmt.Errorf("%q isn't the name of an image with a tag", image)
	}
	var args []string
	if settings != "" {
		args = append(args, "--config", settings)
	}
	args = append(args, "manifest", "inspect", "--verbose")
	if strings.HasPrefix(image, "localhost:") || strings.HasPrefix(image, "127.0.0.1:") {
		args = append(args, "--insecure") // Docker itself does without encryption there too.
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", append(args, image)...).Output() //nolint:gosec // There is no shell, and reference has checked the name.
	if failed, ok := errors.AsType[*exec.ExitError](err); ok {
		return Remote{}, errors.New(Tail(strings.Join(strings.Fields(string(failed.Stderr)), " ")))
	}
	if err != nil {
		return Remote{}, err
	}
	return remote(out, runtime.GOARCH)
}

// remote finds the image for a processor in what docker manifest inspect says.
// That is a list, or one image if there is only one.
// https://github.com/docker/cli/blob/v29.0.0/cli/command/manifest/inspect.go
func remote(said []byte, arch string) (Remote, error) {
	type settings struct {
		Config struct{ Digest string }
	}
	type one struct {
		Descriptor struct {
			Digest   string
			Platform struct {
				Architecture string
				OS           string
			}
		}
		OCIManifest, SchemaV2Manifest *settings
	}
	var list []one
	if err := json.Unmarshal(said, &list); err != nil {
		var only one
		if err := json.Unmarshal(said, &only); err != nil {
			return Remote{}, errors.New("docker gave an answer about the image that Croft doesn't understand")
		}
		list = []one{only}
	}
	for _, image := range list {
		of, about := image.Descriptor.Platform, image.OCIManifest
		if about == nil {
			about = image.SchemaV2Manifest
		}
		if about == nil || !strings.HasPrefix(image.Descriptor.Digest, "sha256:") || of.Architecture != "" && (of.OS != "linux" || of.Architecture != arch) {
			continue
		}
		return Remote{Digest: image.Descriptor.Digest, Config: about.Config.Digest}, nil
	}
	return Remote{}, fmt.Errorf("the registry has no image for this machine's processor, %s", arch)
}

// Is reports whether the image with this ID is the one in the registry. Docker
// can know it by its settings, by its digest, or by a list that it is part of.
// https://docs.docker.com/reference/api/engine/version/v1.48/#tag/Image/operation/ImageInspect
func (c *Client) Is(ctx context.Context, id string, r Remote) (bool, error) {
	var mine struct {
		ID          string `json:"Id"`
		RepoDigests []string
		Descriptor  *struct{ MediaType string }
		Manifests   []struct{ ID string }
	}
	if err := c.get(ctx, "/images/"+url.PathEscape(id)+"/json?manifests=true", &mine); err != nil {
		return false, err
	}
	if mine.ID == r.Config || mine.ID == r.Digest {
		return true, nil
	}
	for _, digest := range mine.RepoDigests {
		if strings.HasSuffix(digest, "@"+r.Digest) {
			return true, nil
		}
	}
	for _, part := range mine.Manifests {
		if part.ID == r.Digest {
			return true, nil
		}
	}
	if d := mine.Descriptor; d != nil && len(mine.Manifests) == 0 && (strings.Contains(d.MediaType, "index") || strings.Contains(d.MediaType, "list")) {
		return false, errors.New("docker doesn't say which image it has")
	}
	return false, nil
}
