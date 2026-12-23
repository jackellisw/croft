package change

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/engine"
)

// makeFolders makes the folders that aren't there, and gives those to the
// stack's user. It leaves the ones that are there as they are.
func makeFolders(f engine.Folders) error {
	if err := os.MkdirAll(filepath.Dir(f.In), 0o755); err != nil { //nolint:gosec // The apps run as other users.
		return err
	}
	for _, folder := range append([]string{f.In}, f.Paths...) {
		if err := makeFolder(f, folder); err != nil {
			return err
		}
	}
	return nil
}

func makeFolder(f engine.Folders, folder string) error {
	if folder != f.In {
		if !strings.HasPrefix(folder, f.In+"/") {
			return fmt.Errorf("%s isn't inside %s", folder, f.In)
		}
		if err := makeFolder(f, filepath.Dir(folder)); err != nil {
			return err
		}
	}
	mode := os.FileMode(0o755)
	if slices.Contains(f.Private, folder) {
		mode = 0o700
	}
	err := os.Mkdir(folder, mode)
	if errors.Is(err, os.ErrExist) {
		info, err := os.Lstat(folder)
		if err == nil && !info.IsDir() {
			err = fmt.Errorf("%s isn't a folder", folder)
		}
		return err
	}
	if err != nil {
		return err
	}
	return os.Lchown(folder, f.UID, f.GID)
}

// randomText is a placeholder for a new key, such as "{random 32}". One with a
// name, such as "{random 32 apps}", is the same key each time.
var randomText = regexp.MustCompile(`\{random (\d+)( [a-z]+)?\}`)

// withRandom makes up the keys in a text.
func withRandom(text string) string {
	named := map[string]string{}
	return randomText.ReplaceAllStringFunc(text, func(match string) string {
		if has := named[match]; has != "" {
			return has
		}
		found := randomText.FindStringSubmatch(match)
		n, _ := strconv.Atoi(found[1])
		key := make([]byte, (n+1)/2)
		_, _ = rand.Read(key) // It never fails.
		made := hex.EncodeToString(key)[:n]
		if found[2] != "" {
			named[match] = made
		}
		return made
	})
}

// writeFile writes a new file, or replaces the one that Croft wrote before. It
// never writes over anything else.
func writeFile(f engine.File) error {
	if f.Old != "" {
		now, err := os.ReadFile(f.Path)
		switch {
		case err != nil:
			return unchanged{err}
		case string(now) == f.Text:
			return nil
		case !f.Has(string(now), f.Old):
			return unchanged{fmt.Errorf("someone changed %s in the meantime", f.Path)}
		}
		return replace(f, 0o644)
	}
	mode := os.FileMode(0o644)
	text := f.Text
	if f.Settings {
		mode = 0o600 // It can hold a key.
		text = withRandom(text)
	}
	file, err := os.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode) //nolint:gosec // The plan names the file.
	if errors.Is(err, os.ErrExist) {
		if f.Settings {
			return nil // The app has run before.
		}
		return sameFile(f.Path, f.Text)
	}
	if err != nil {
		return err
	}
	if _, err = io.WriteString(file, text); err == nil {
		err = errors.Join(file.Chown(f.UID, f.GID), file.Sync())
	}
	if err = errors.Join(err, file.Close()); err != nil {
		_ = os.Remove(f.Path) // Half a file would look like one that is finished.
	}
	return err
}

// writeTyped writes a file that the user handed over. Only its owner can read it.
func writeTyped(f engine.File, text string) error {
	if text == "" {
		return unchanged{fmt.Errorf("croft doesn't have your %s any more", f.Typed)}
	}
	there, err := os.ReadFile(f.Path)
	switch {
	case err == nil && string(there) == text:
		return nil
	case err == nil && !f.Over:
		return unchanged{fmt.Errorf("there is another file at %s now", f.Path)}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return unchanged{err}
	}
	f.Text = text
	return replace(f, 0o600)
}

// replace puts a new file in the place of one that Croft wrote. If it can't
// write all of it, for example because the disk is full, the old one stays.
func replace(f engine.File, mode os.FileMode) error {
	next, err := os.CreateTemp(filepath.Dir(f.Path), ".croft-*")
	if err != nil {
		return unchanged{err}
	}
	if _, err = next.WriteString(f.Text); err == nil {
		err = errors.Join(next.Chmod(mode), next.Chown(f.UID, f.GID), next.Sync())
	}
	if err = errors.Join(err, next.Close()); err == nil {
		err = os.Rename(next.Name(), f.Path)
	}
	if err != nil {
		_ = os.Remove(next.Name())
		return unchanged{err}
	}
	return nil
}

// sameFile returns an error if there is a file at path with another text.
func sameFile(path, text string) error {
	there, err := os.ReadFile(path) //nolint:gosec // The plan names the file.
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if string(there) != text {
		return fmt.Errorf("there is another file at %s already", path)
	}
	return nil
}

// entry adds an entry to an app, or removes one. A new app needs a while before
// it answers, and some test the other app first. So Croft tries until the time
// is up. It looks before each try, so the entry can't end up there twice.
func (c Changer) entry(ctx context.Context, step engine.Step) error {
	err := c.until(ctx, func() error { return c.entryOnce(ctx, step) })
	if err == nil {
		return nil
	}
	if _, no := errors.AsType[refused](err); no {
		return err
	}
	if _, there := errors.AsType[already](err); there {
		return err
	}
	if once, sent := errors.AsType[tried](err); sent {
		return once.error
	}
	return asked(step, err)
}

// until tries something until it works, the time is up, or another try can't
// help. The same login again would only get the same answer, for example.
func (c Changer) until(ctx context.Context, try func() error) error {
	var last error
	for {
		err := try()
		if err == nil {
			return nil
		}
		if _, no := errors.AsType[refused](err); no {
			return err
		}
		if _, there := errors.AsType[already](err); there {
			return err
		}
		if _, sent := errors.AsType[tried](err); sent {
			return err
		}
		if last != nil && ctx.Err() != nil {
			return last // It says more than that the time is up.
		}
		last = err
		select {
		case <-ctx.Done():
			return err
		case <-time.After(c.Pause):
		}
	}
}

// refused is an error about an account that a person typed. The rest of the
// stack works without it, so it is no reason to stop.
type refused struct{ error }

// tried is an error of a call that Croft makes only once, because it makes the
// app search.
type tried struct{ error }

// asked returns err as a refusal if the step is about such an account.
func asked(step engine.Step, err error) error {
	if step.Entry.Asked || step.Entry.Extra || step.Entry.Says != "" || len(step.Entry.Needs) > 0 {
		return refused{fmt.Errorf("croft couldn't add %s to %s: %w", step.Entry.What, step.Entry.App, err)}
	}
	return err
}

// try tests an account before Croft adds it.
func (c Changer) try(ctx context.Context, client http.Client, door engine.Door, app string, e engine.Entry, answer any) error {
	body, err := e.Fill(e.Try.Body, c.Typed, answer)
	if err != nil {
		return refused{err}
	}
	res, err := send(ctx, client, door, http.MethodPost, app+e.Try.Post, body, e.Try.Form)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return c.no(e, res, door)
	}
	var said any
	if err := json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&said); err != nil {
		return fmt.Errorf("croft doesn't understand the answer from %s", e.App)
	}
	switch why, bad := e.Try.Fault(said); {
	case bad && why != "":
		return refused{fmt.Errorf("%s didn't accept %s, and said %s", e.App, e.What, quote(why, c.keys(e, door)...))}
	case bad:
		return refused{fmt.Errorf("%s didn't accept %s, and didn't say why", e.App, e.What)}
	}
	return nil
}

// look finds out what an app needs to know about the other one, and fills it in.
func (c Changer) look(ctx context.Context, client http.Client, door engine.Door, app string, e engine.Entry, body []byte, key string) ([]byte, error) {
	asking, err := e.Asking(key)
	if err != nil {
		return nil, err
	}
	res, err := send(ctx, client, door, http.MethodPost, app+e.Look.Post, asking, false)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if !good(res.StatusCode) {
		return nil, fmt.Errorf("%s answered with HTTP status %d%s", e.App, res.StatusCode, complaint(res.Body, append(c.keys(e, door), key)...))
	}
	var said any
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large ID must not turn into 1e+06.
	if err := numbers.Decode(&said); err != nil {
		return nil, fmt.Errorf("croft doesn't understand the answer from %s", e.App)
	}
	item, err := e.Pick(said)
	if err != nil {
		return nil, err
	}
	return e.With(body, item)
}

// no says that an app didn't accept an entry. A busy app, or one whose settings
// changed in the meantime, can accept it later.
func (c Changer) no(e engine.Entry, res *http.Response, door engine.Door, more ...string) error {
	said := complaint(res.Body, append(c.keys(e, door), more...)...)
	if e.Asked && res.StatusCode >= 400 && res.StatusCode < 500 && res.StatusCode != http.StatusConflict {
		return refused{fmt.Errorf("%s didn't accept %s, and answered with HTTP status %d%s", e.App, e.What, res.StatusCode, said)}
	}
	return fmt.Errorf("%s didn't accept it, and answered with HTTP status %d%s", e.App, res.StatusCode, said)
}

// keys lists what must never be in a message.
func (c Changer) keys(e engine.Entry, door engine.Door) []string {
	keys := []string{door.Key, door.Value, door.Code}
	for _, name := range e.Secrets() {
		keys = append(keys, c.Typed[name])
	}
	return keys
}

func (c Changer) entryOnce(ctx context.Context, step engine.Step) error {
	e := *step.Entry
	ctx, cancel := context.WithTimeout(ctx, settingTime)
	defer cancel()
	transport := &http.Transport{} // Without a proxy: the app is on this machine.
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, CheckRedirect: engine.SameApp}

	door, err := c.Open(ctx, step.Container)
	if err != nil {
		return err
	}
	if e.Login != nil {
		return c.login(ctx, client, door, step)
	}
	key := ""
	var body []byte
	if (step.Do == engine.Add || e.KnowsKey()) && e.KeyOf != "" {
		other, err := c.Open(ctx, e.KeyOf)
		if err != nil {
			return err
		}
		key = other.Key
	}
	if e, err = e.Knowing(key); err != nil {
		return err
	}
	if step.Do == engine.Add {
		if body, err = e.Request(key); err != nil {
			return err
		}
	}
	answer, app, err := list(ctx, client, door, e)
	if err != nil {
		return err
	}
	find := e.Find
	if step.Do == engine.Remove {
		find = e.FindOurs
	}
	there, err := find(answer)
	if err != nil {
		return err
	}
	method, address, form := e.Method(), e.Address(), e.Form
	switch step.Do {
	case engine.Remove:
		if there == nil {
			c.Tell(e.Missing())
			return nil
		}
		var gone engine.Drop
		if gone, err = e.Gone(answer, there); err == nil {
			method, address, body, form = gone.Method, gone.Path, gone.Body, gone.Form
		}
	case engine.Move:
		if moved, err := e.Moved(answer); err != nil || moved {
			return err
		}
		if there == nil {
			// Somebody removed it or gave it another address. Neither is a reason to stop.
			c.Tell(e.Missing())
			return nil
		}
		method = http.MethodPut
		address, body, err = e.Change(there)
	case engine.Hold, engine.Release:
		if there == nil {
			there, err = e.FindNamed(answer)
		}
		if there == nil || err != nil {
			return err // Without an entry, it gets no downloads at all.
		}
		if step.Do == engine.Hold {
			if err := c.entryOnce(ctx, engine.Step{Do: engine.Add, Container: step.Container, Entry: &e.Hold.Entry}); err != nil {
				return err
			}
		}
		tags, _, err := list(ctx, client, door, e.Hold.Entry)
		if err != nil {
			return err
		}
		tag, err := e.Hold.Find(tags)
		if err != nil || tag == nil && step.Do == engine.Release {
			return err // Nothing has a tag that isn't there.
		}
		method = http.MethodPut
		if address, body, err = e.Tagged(there, tag, step.Do == engine.Hold); err != nil || address == "" {
			return err
		}
	case engine.SwitchOn:
		if there == nil {
			c.Tell(e.Missing())
			return nil
		}
		method = http.MethodPut
		if address, body, err = e.SwitchedOn(there); err != nil || address == "" {
			return err
		}
	default:
		if there != nil && e.On != "" {
			return c.switched(ctx, client, door, e)
		}
		if there != nil && !e.Anew {
			return nil // It is there already.
		}
		if address, err = e.About(answer); err != nil {
			return refused{err}
		}
		if body, err = e.Fill(body, c.Typed, answer); err != nil {
			return refused{err}
		}
		if e.Try != nil {
			if err := c.try(ctx, client, door, app, e, answer); err != nil {
				return err
			}
		}
		if other, err := e.FindNamed(answer); err != nil {
			return err
		} else if (e.Again || e.One) && other != nil {
			c.Tell(fmt.Sprintf("%s has another address for %s. Croft leaves it as it is.", e.App, e.What))
			return nil // The app would refuse a second one with that name.
		}
		if chose, err := e.Chose(answer); err != nil || chose {
			if chose {
				c.Tell(fmt.Sprintf("Somebody set up %s without %s already. Croft leaves it as it is.", e.App, e.What))
			}
			return err
		}
		if e.Look != nil {
			body, err = c.look(ctx, client, door, app, e, body, key)
		}
	}
	if err != nil {
		return err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if step.Do == engine.Add {
		in := visit{c: c, client: client, app: app, e: e, key: key, hide: append(c.keys(e, door), key)}
		for _, r := range e.Before {
			if err := in.must(ctx, door, r); err != nil {
				return err
			}
		}
	}
	made, err := send(ctx, client, door, method, app+address, body, form)
	if err == nil {
		defer func() { _ = made.Body.Close() }()
		if made.StatusCode < 200 || made.StatusCode > 299 {
			err = c.no(e, made, door, key)
		}
	}
	if step.Do == engine.Add && e.Says != "" {
		if err == nil {
			err = c.agreed(e, made, door, key)
		}
		if err != nil {
			return errors.Join(err, takeBack(ctx, client, door, app, e))
		}
	}
	if err != nil && step.Do == engine.SwitchOn {
		return tried{err}
	}
	if err != nil && len(e.Of) > 0 {
		return refused{fmt.Errorf("croft couldn't add %s to %s: %w", e.What, e.App, err)}
	}
	if err != nil {
		return err
	}
	if step.Do != engine.Add {
		return nil
	}
	if e.On != "" {
		return c.switched(ctx, client, door, e)
	}
	return c.kept(ctx, client, door, e, made, key)
}

// agreed reads in the answer whether a call worked.
func (c Changer) agreed(e engine.Entry, made *http.Response, door engine.Door, key string) error {
	said, err := io.ReadAll(io.LimitReader(made.Body, maxAnswer))
	if err != nil {
		return err
	}
	if works, err := regexp.Match(e.Says, said); works || err != nil {
		return err
	}
	return fmt.Errorf("%s didn't accept it, and said %s", e.App, quote(string(said), append(c.keys(e, door), key)...))
}

// takeBack undoes a call that didn't work, also when the time is up. The app may
// still hold what it got, and that would look right the next time.
func takeBack(ctx context.Context, client http.Client, door engine.Door, app string, e engine.Entry) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settingTime)
	defer cancel()
	res, err := send(ctx, client, door, e.Drop.Method, app+e.Drop.Path, e.Drop.Body, e.Drop.Form)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// kept makes sure that an app has what it accepted. Some apps answer
// a call that did nothing as if it worked, and say so only in words. One that
// takes a web form drops a field that it doesn't know.
func (c Changer) kept(ctx context.Context, client http.Client, door engine.Door, e engine.Entry, made *http.Response, more ...string) error {
	said := complaint(made.Body, append(c.keys(e, door), more...)...)
	client.CheckRedirect = engine.SameApp
	answer, app, err := list(ctx, client, door, e)
	if err != nil {
		return err
	}
	there, err := e.Find(answer)
	if err == nil && there == nil {
		err = refused{fmt.Errorf("%s answered%s, but it doesn't have %s now", e.App, said, e.What)}
	}
	if err != nil || e.Then == "" {
		return err
	}
	return c.after(ctx, client, door, app, e, there)
}

// after makes the call that an entry needs once it is there. A second try of the
// whole step would find the entry and stop, so this one tries by itself.
func (c Changer) after(ctx context.Context, client http.Client, door engine.Door, app string, e engine.Entry, there any) error {
	path, err := e.After(there)
	if err != nil {
		return err
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	err = c.until(ctx, func() error {
		res, err := send(ctx, client, door, http.MethodPost, app+path, nil, false)
		if err != nil {
			return err
		}
		defer func() { _ = res.Body.Close() }()
		if !good(res.StatusCode) {
			return fmt.Errorf("%s answered with HTTP status %d%s", e.App, res.StatusCode, complaint(res.Body, c.keys(e, door)...))
		}
		return nil
	})
	if err != nil {
		err = already{fmt.Errorf("%s has %s, but hasn't looked through it yet: %w", e.App, e.What, err)}
	}
	return err
}

// list asks an app for its entries. It also returns the app's address.
func list(ctx context.Context, client http.Client, door engine.Door, e engine.Entry) (answer any, app string, err error) {
	res, err := send(ctx, client, door, http.MethodGet, door.URL+e.List, nil, false)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = res.Body.Close() }()
	if e.Blank && res.StatusCode == http.StatusNoContent {
		return nil, base(res, e.List), nil
	}
	if len(e.Needs) > 0 && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden) {
		return nil, "", refused{fmt.Errorf("croft couldn't add %s to %s, because %s doesn't let it in", e.What, e.App, e.App)} // It has no login, or another one.
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s answered with HTTP status %d", e.App, res.StatusCode)
	}
	if e.Text {
		text, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
		return string(text), base(res, e.List), err
	}
	numbers := json.NewDecoder(io.LimitReader(res.Body, maxAnswer))
	numbers.UseNumber() // A large ID must not turn into 1e+06.
	if err := numbers.Decode(&answer); err != nil {
		return nil, "", fmt.Errorf("croft doesn't understand the answer from %s", e.App)
	}
	return answer, base(res, e.List), nil
}
