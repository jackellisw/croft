package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/pack"
)

// ClaimApp makes a new app belong to the person's account at its maker. The person
// signs in there first. What comes after it needs that. See decision 48.
const ClaimApp Action = "claim"

// OwnerCode and OwnerIsMe are the names of what a sign-in leaves for the step that
// waits for it: a code, or the proof that the app is the person's already.
const (
	OwnerCode = "owner.code"
	OwnerIsMe = "owner.me"
)

// A Claim gives an app its owner. Like an Entry, it never holds a key or a code.
type Claim struct {
	App  string `json:"app"`
	Post string `json:"post"`
	// Query has a placeholder for the code.
	Query map[string]string `json:"query"`
	// List shows whether the app belongs to somebody, and Same is true then.
	List string      `json:"list"`
	Same []pack.Test `json:"same"`
	// Mine is a call that needs the app's own key once it has an owner.
	Mine string `json:"mine"`
	// Asks are the addresses at the app's maker that Croft calls for the sign-in.
	Asks []string `json:"asks"`
	// Late is what to say if the app didn't take the code.
	Late string `json:"late"`
}

// Owned reads the app's answer to List.
func (c Claim) Owned(answer any) (bool, error) {
	switch all(c.Same, answer) {
	case yes:
		return true, nil
	case no:
		return false, nil
	default:
		return false, errNotUnderstood
	}
}

// Address is the call with the code in it. It is a secret.
func (c Claim) Address(code string) string {
	filled := map[string]string{}
	for name, value := range c.Query {
		filled[name] = strings.ReplaceAll(value, Typed(OwnerCode), code)
	}
	return withQuery(c.Post, filled)
}

func (c Claim) say() string {
	return fmt.Sprintf("Make the new %[1]s yours, once you have signed in to %[1]s.", c.App)
}

func (c Claim) command(container string) string {
	return "Croft asks these addresses while you sign in, and tells them nothing about you or your apps:\n   " + strings.Join(c.Asks, "\n   ") +
		fmt.Sprintf("\n   Then POST %s to container %s, with the code from there. Croft doesn't show the code, or keep it in its history. If %s belongs to somebody else already, Croft leaves it alone.", c.Post, container, c.App)
}

// SignInFirst tells a person what is left if a plan ends before a Claim.
func (c Claim) SignInFirst() string {
	return fmt.Sprintf("Sign in to %s on Croft's page, and Croft does the rest. If the page isn't open, run: croft serve", c.App)
}

// Owned reports whether the app in a container belongs to somebody, by a call that
// everybody can make.
func Owned(ctx context.Context, cfg Config, container string) (bool, error) {
	door, o, p, err := ownerDoor(ctx, cfg, container)
	if err != nil {
		return false, err
	}
	status, answer, err := askDoor(ctx, door, p.Calls[o.List].Address())
	if err != nil || status != http.StatusOK {
		return false, errors.Join(err, noOwnerAnswer(p, status))
	}
	return Claim{Same: o.Same}.Owned(answer)
}

// IsOwner reports whether a token from the app's maker opens the app as its owner.
func IsOwner(ctx context.Context, cfg Config, container, token string) (bool, error) {
	door, o, p, err := ownerDoor(ctx, cfg, container)
	if err != nil {
		return false, err
	}
	at := p.Calls[o.Mine].Address()
	// An app that lets in everybody proves nothing.
	status, _, err := askDoor(ctx, door, at)
	if err != nil || status == http.StatusOK {
		return false, err
	}
	door.Header, door.Value = p.API.Header, strings.ReplaceAll(p.API.Value, "{key}", token)
	status, _, err = askDoor(ctx, door, at)
	if status >= http.StatusInternalServerError {
		err = noOwnerAnswer(p, status)
	}
	return err == nil && status == http.StatusOK, err
}

func noOwnerAnswer(p pack.Pack, status int) error {
	if status == 0 || status == http.StatusOK {
		return nil
	}
	return fmt.Errorf("%s answered with HTTP status %d", p.Name, status)
}

// ownerDoor is the way in to an app without its key.
func ownerDoor(ctx context.Context, cfg Config, container string) (Door, pack.Owner, pack.Pack, error) {
	planned, _, err := newPlanner(ctx, cfg)
	if err != nil {
		return Door{}, pack.Owner{}, pack.Pack{}, err
	}
	i := slices.IndexFunc(planned.apps, func(a app) bool { return a.container.Name == container })
	if i < 0 || !planned.apps[i].pack.HasOwner() {
		return Door{}, pack.Owner{}, pack.Pack{}, fmt.Errorf("croft can't find the app in container %s", container)
	}
	a := planned.apps[i]
	address, err := planned.address(ctx, a)
	return Door{URL: "http://" + address, Host: a.calledBy()}, *a.pack.Run.Owner, a.pack, err
}

const ownerTime = 10 * time.Second

// askDoor makes one call that changes nothing, and follows it nowhere.
func askDoor(ctx context.Context, door Door, path string) (status int, answer any, err error) {
	ctx, cancel := context.WithTimeout(ctx, ownerTime)
	defer cancel()
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, door.URL+path, nil)
	if err != nil {
		return 0, nil, errors.New("the app's address isn't valid")
	}
	req.Host = door.Host
	req.Header.Set("Accept", "application/json")
	if door.Header != "" {
		req.Header.Set(door.Header, door.Value)
	}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, errors.New("the app didn't answer")
	}
	defer func() { _ = res.Body.Close() }()
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer)
	return res.StatusCode, answer, nil
}

// Lookup finds a value in an answer from an app's maker, as the pack says.
func Lookup(answer any, at string) (any, bool) { return lookup(answer, at) }
