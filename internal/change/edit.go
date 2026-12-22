package change

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
)

// edit changes one line of a Compose file. It asks Docker Compose what the
// files mean before and after. If anything but the one shared folder is
// different, it puts the file back.
func (c Changer) edit(ctx context.Context, step engine.Step) error {
	e := step.Edit
	if step.Compose == nil || e == nil {
		return unchanged{errors.New("croft doesn't know how to do this step")}
	}
	old, changed, err := c.checkEdit(ctx, step)
	if err != nil {
		return unchanged{err}
	}
	if slices.Equal(old, changed) {
		return nil
	}
	before, err := c.meaning(ctx, step)
	if err != nil {
		return unchanged{err}
	}
	if err := os.MkdirAll(c.Files, 0o700); err != nil {
		return unchanged{err}
	}
	// The name says what is in it, so the same original is kept once.
	kept := filepath.Join(c.Files, e.Before[:12]+"-"+filepath.Base(e.File))
	if err := os.WriteFile(kept, old, 0o600); err != nil { //nolint:gosec // The folder is Croft's own, and the name has no folder in it.
		return unchanged{err}
	}
	// Writing in place keeps the file's owner, its mode and any link to it.
	if err = overwrite(e.File, changed); err == nil {
		var after map[string]any
		if after, err = c.meaning(ctx, step); err == nil {
			err = onlyShare(before, after, e.Service, e.Target)
		}
	}
	if err == nil {
		return nil
	}
	if failed := overwrite(e.File, old); failed != nil {
		return fmt.Errorf("%w. Croft couldn't put the file back either. The original is in %s", err, kept)
	}
	return unchanged{fmt.Errorf("%w. The file is as it was", err)}
}

// checkEdit reads the file and makes the changed one. It makes sure that the
// container runs with what the file says now.
func (c Changer) checkEdit(ctx context.Context, step engine.Step) (old, changed []byte, err error) {
	e := step.Edit
	if old, err = os.ReadFile(e.File); err != nil {
		return nil, nil, err
	}
	if changed, err = e.Apply(old); err != nil || slices.Equal(old, changed) {
		return old, changed, err
	}
	if step.Compose.Hash == "" { // On the way back, it would stand for the file without the edit.
		return old, changed, nil
	}
	said, err := c.Docker(ctx, step.Compose.Args("config", "--hash", e.Service)...)
	if err != nil {
		return nil, nil, err
	}
	if fields := strings.Fields(said); len(fields) != 2 || fields[1] != step.Compose.Hash {
		return nil, nil, fmt.Errorf("the Compose file has other changes for %s that aren't running yet", e.Service)
	}
	return old, changed, nil
}

// overwrite writes in place. It cuts off the end last, so the file keeps its
// room on a full disk, and Croft can still put the old text back.
func overwrite(file string, data []byte) error {
	f, err := os.OpenFile(file, os.O_WRONLY, 0) //nolint:gosec // The approved plan names the file.
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Truncate(int64(len(data)))
	}
	return errors.Join(err, f.Sync(), f.Close())
}

// meaning returns what Docker Compose makes of the files. It can hold
// passwords, so it never leaves this file.
func (c Changer) meaning(ctx context.Context, step engine.Step) (map[string]any, error) {
	said, err := c.Docker(ctx, step.Compose.Args("config", "--format", "json")...)
	if err != nil {
		return nil, err
	}
	var all map[string]any
	if err := json.Unmarshal([]byte(said), &all); err != nil {
		return nil, errors.New("croft doesn't understand what docker compose says about the file")
	}
	return all, nil
}

// onlyShare makes sure that one shared folder of one service is all that differs.
func onlyShare(before, after map[string]any, service, target string) error {
	was, is := takeShare(before, service, target), takeShare(after, service, target)
	switch {
	case was == nil || is == nil:
		return errors.New("croft can't find the shared folder in what docker compose says")
	case was["source"] != is["source"] || was["type"] != is["type"] || !reflect.DeepEqual(before, after):
		return errors.New("the change would also change something else")
	case reflect.DeepEqual(was, is):
		return errors.New("the change makes no difference to docker compose")
	}
	return nil
}

// takeShare removes a shared folder from a service, and returns it.
func takeShare(all map[string]any, service, target string) map[string]any {
	services, _ := all["services"].(map[string]any)
	own, _ := services[service].(map[string]any)
	volumes, _ := own["volumes"].([]any)
	for i, v := range volumes {
		share, _ := v.(map[string]any)
		if at, _ := share["target"].(string); at != "" && path.Clean(at) == target {
			own["volumes"] = slices.Delete(slices.Clone(volumes), i, i+1)
			return share
		}
	}
	return nil
}
