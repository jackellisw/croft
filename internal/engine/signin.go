package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/signin"
)

// A Way is where Docker gets the sign-in for an image that isn't public.
type Way string

// The ways. The first one that there is wins.
const (
	// ByHand is a sign-in that the person typed for this plan.
	ByHand Way = "by hand"
	// ByCroft is one that Croft keeps, because the person asked for that.
	ByCroft Way = "by croft"
	// ByDocker means that this person's Docker is signed in already. Croft knows
	// that there is a sign-in, and never what it is.
	ByDocker Way = "by docker"
)

// A SignIn says how Docker gets an image that not everybody can have. It holds
// no name and no token, because a plan must not have them.
type SignIn struct {
	Registry string `json:"registry"`
	// Name is what the person knows the sign-in by.
	Name string `json:"name"`
	Way  Way    `json:"way"`
	// Ask is the first part of the names under which the person typed it.
	Ask string `json:"ask,omitempty"`
	// Keep means that Croft saves it for updates, once it has worked.
	Keep bool `json:"keep,omitempty"`
	// Folder is where Croft keeps it.
	Folder string `json:"folder,omitempty"`
	// Ended is the reason why a sign-in that worked before can stop working.
	Ended string `json:"ended"`
}

// AskSignIn is the name of the account that a person types for a pack's image.
func AskSignIn(p pack.Pack) string { return "sign-in-" + p.ID }

// NoSignIn means that Croft has to ask for one first. It is a Refusal too.
type NoSignIn struct{ Pack pack.Pack }

func (n NoSignIn) Error() string {
	in := n.Pack.Run.SignIn
	return fmt.Sprintf("The image of %s isn't public, and Docker isn't signed in to %s. Croft needs your %s first", n.Pack.Name, signin.Registry(n.Pack.Run.Image), in.Name)
}

// Unwrap makes this a reason that a person has to read.
func (n NoSignIn) Unwrap() error { return Refusal(n.Error()) }

// SignIns is what Croft knows about the sign-ins on this machine.
type SignIns struct {
	// Folder is where Croft keeps its own keys.
	Folder signin.Folder
	// InDocker reports whether this person's Docker is signed in to a registry.
	InDocker func(registry string) bool
	// Typed holds what the person typed for this plan, by names such as "sign-in-example.token".
	Typed map[string]string
	// Look asks a registry what a tag stands for now. It has a way to sign in,
	// and what the person typed if that is the way.
	Look func(ctx context.Context, image string, in SignIn, typed signin.Login) (docker.Remote, error)
}

// newest asks a registry that needs a sign-in what is new. have reports whether
// that is the image with this ID.
func (s SignIns) newest(ctx context.Context, d *docker.Client, image, id string, in SignIn) (digest string, have bool, err error) {
	login := in.Login(s.Typed)
	found, err := s.Look(ctx, image, in, login)
	switch {
	case Refuses(err):
		return "", false, Refusal(in.Refused() + ". " + strings.TrimSuffix(login.Hide(err.Error()), "."))
	case err != nil:
		return "", false, errors.New(login.Hide(err.Error()))
	}
	have, err = d.Is(ctx, id, found)
	return found.Digest, have, err
}

// For says how Docker gets an image of p. It returns nil if anybody can have it.
func (s SignIns) For(p pack.Pack, image string) (*SignIn, error) {
	if p.Run == nil || p.Run.SignIn == nil || Tagless(image) != p.Run.Image {
		return nil, nil
	}
	in := SignIn{Registry: signin.Registry(image), Name: p.Run.SignIn.Name, Ended: p.Run.SignIn.Ended}
	switch {
	case s.Typed[AskSignIn(p)+".token"] != "":
		in.Way, in.Ask = ByHand, AskSignIn(p)
		if in.Keep = s.Typed[in.Ask+".keep"] == Yes; in.Keep {
			in.Folder = s.Folder.Kept()
		}
	case s.Folder != "" && s.Folder.Has(in.Registry):
		in.Way, in.Folder = ByCroft, s.Folder.Kept()
	case s.InDocker != nil && s.InDocker(in.Registry):
		in.Way = ByDocker
	default:
		return nil, NoSignIn{p}
	}
	return &in, nil
}

// Yes is the answer to a question that has only two.
const Yes = "yes"

// Tagless returns the name of an image without its tag and its digest.
func Tagless(image string) string {
	image, _, _ = strings.Cut(image, "@")
	name, _ := splitTag(image)
	return name
}

// Login returns what the person typed.
func (s SignIn) Login(typed map[string]string) signin.Login {
	return signin.Login{Registry: s.Registry, Name: typed[s.Ask+".name"], Token: typed[s.Ask+".token"]}
}

// say tells how Docker gets the image.
func (s SignIn) say() string {
	switch {
	case s.Way == ByDocker:
		return "It isn't public. Docker on this machine is signed in to " + s.Registry + " already, and Croft uses that."
	case s.Way == ByCroft:
		return "It isn't public, so Croft uses the " + s.Name + " that it keeps in " + s.Folder + "."
	case s.Keep:
		return "It isn't public, so Croft uses the " + s.Name + " that you typed. If that works, Croft keeps it for updates in " + s.Folder + ", where only you can open it."
	default:
		return "It isn't public, so Croft uses the " + s.Name + " that you typed. Docker reads it from a file that only you can open, and Croft deletes that file right after."
	}
}

// Refused says why a registry didn't give the image. It can't tell a sign-in
// that is wrong from one that no longer opens this image.
func (s SignIn) Refused() string {
	say := fmt.Sprintf("%s didn't give Croft the image. Either %s, or the %s is wrong or can't open this image", s.Registry, s.Ended, s.Name)
	if s.Way == ByDocker {
		say += ". Croft used the one that Docker has. To replace that, run: docker login " + s.Registry
	}
	return say
}

// Refuses reports whether an error from Docker means that the registry doesn't
// let this sign-in have the image. Some registries say that there is no such
// image, so that nobody learns about it.
func Refuses(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, sign := range []string{"denied", "unauthorized", "authentication required", "no basic auth", "forbidden", "not found", "manifest unknown", "manifest_unknown", "name_unknown", "name unknown", "does not exist", "no such manifest"} {
		if strings.Contains(text, sign) {
			return true
		}
	}
	return false
}
