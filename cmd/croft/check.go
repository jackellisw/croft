package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	hardware "github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/pages"
	"github.com/jackellisw/croft/packs"
)

const (
	probeTimeout = 3 * time.Second
	// A film from a provider takes longer to answer than a folder.
	readTimeout = 20 * time.Second
)

// check returns 0 when it finds no problem, 1 when it finds one, and 2 when it can't check.
func check(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	asJSON := flags.Bool("json", false, "")
	readMedia := flags.Bool("read-media", false, "")
	fresh := flags.Bool("fresh", false, "")
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	if *fresh {
		if err := recheck(context.Background(), *keysFile, errOut); err != nil {
			_, _ = fmt.Fprintln(errOut, "Croft couldn't check your stack:", err)
			return 2
		}
	}
	report, err := look(context.Background(), *keysFile, *readMedia)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't check your stack:", err)
		return 2
	}
	picture := overview.Build(report, time.Now())
	if *asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(struct {
			Overview overview.Overview `json:"overview"`
			engine.Report
		}{picture, report})
	} else {
		_, err = io.WriteString(out, describe(picture))
	}
	if err != nil {
		return 2
	}
	if picture.Status == pack.Broken {
		return 1
	}
	return 0
}

// recheck makes the apps look at themselves again, all at the same time.
func recheck(ctx context.Context, keysFile string, errOut io.Writer) error {
	cfg, err := configure(keysFile, false)
	if err != nil {
		return err
	}
	list, err := engine.Rechecks(ctx, cfg)
	if err != nil {
		return err
	}
	failed := make([]error, len(list))
	open := func(ctx context.Context, container string) (engine.Door, error) {
		return engine.Open(ctx, cfg, container)
	}
	var all sync.WaitGroup
	for i, r := range list {
		all.Go(func() { failed[i] = change.Recheck(ctx, open, r, time.Second) })
	}
	all.Wait()
	for i, err := range failed {
		if err != nil {
			_, _ = fmt.Fprintf(errOut, "%s didn't check itself again, so what it says about itself can be old: %v.\n", list[i].App, err)
		}
	}
	return nil
}

// look checks the stack that Croft looks after.
func look(ctx context.Context, keysFile string, readMedia bool) (engine.Report, error) {
	cfg, err := configure(keysFile, readMedia)
	if err != nil {
		return engine.Report{}, err
	}
	report, err := engine.Check(ctx, cfg)
	if err == nil {
		if err := rememberPlays(ctx, report.Plays); err != nil {
			log.Print("croft couldn't remember what plays: ", err)
		}
	}
	return report, err
}

// The kinds of things that Croft remembers, and how many of each.
const (
	seenPlays, mostPlays = "plays", 24
	seenSpeed, mostSpeed = "speed", 20
	seenPlans, mostPlans = "connections", 20
)

// rememberPlays keeps the last film of each device. Croft sees only what plays
// while it checks, so without this the page would nearly always be empty.
func rememberPlays(ctx context.Context, plays []engine.Play) error {
	if len(plays) == 0 {
		return nil
	}
	dir, err := stateDir()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, p := range plays {
		if err := history.See(ctx, dir, seenPlays, p.Container+"/"+p.Device, pages.Played{Play: p, At: now}, mostPlays); err != nil {
			return err
		}
	}
	return nil
}

// configure connects the engine to this machine, and to one stack on it.
func configure(keysFile string, readMedia bool) (engine.Config, error) {
	known, err := packs.All()
	if err != nil {
		return engine.Config{}, err
	}
	services, err := packs.Known()
	if err != nil {
		return engine.Config{}, err
	}
	keys, err := loadKeys(keysFile)
	if err != nil {
		return engine.Config{}, err
	}
	client, err := here(known)
	if err != nil {
		return engine.Config{}, err
	}
	private, err := signIns()
	if err != nil {
		return engine.Config{}, err
	}
	return engine.Config{
		SignIns:         private,
		Packs:           known,
		Known:           services,
		Docker:          client,
		Keys:            keys,
		ReadMedia:       readMedia,
		Main:            mainServer,
		HostMounts:      mounts.Host,
		Addresses:       addresses(),
		ContainerMounts: mounts.Of,
		SameUsers:       mounts.SameUsers,
		Owner: func(ctx context.Context, path string) (mounts.Owner, mounts.State) {
			return mounts.OwnerOf(ctx, path, probeTimeout)
		},
		Space: func(ctx context.Context, path string) (mounts.Space, mounts.State) {
			return mounts.SpaceOf(ctx, path, probeTimeout)
		},
		ReadPart: func(ctx context.Context, path string, offset, length int64) (mounts.Part, mounts.State) {
			return mounts.ReadPart(ctx, path, offset, length, readTimeout)
		},
		Received: hardware.Received,
		Dial: func(ctx context.Context, address string) error {
			connection, err := (&net.Dialer{Timeout: probeTimeout}).DialContext(ctx, "tcp", address)
			if err != nil {
				return err
			}
			return connection.Close()
		},
		Probe: func(ctx context.Context, path string) mounts.State {
			return mounts.Probe(ctx, path, probeTimeout)
		},
		FirstLink: func(ctx context.Context, path string) (mounts.Link, mounts.State) {
			return mounts.FirstLink(ctx, path, probeTimeout)
		},
		ComposeFile: func(path string) ([]byte, error) {
			if state := mounts.Probe(context.Background(), filepath.Dir(path), probeTimeout); state != mounts.Live {
				return nil, fmt.Errorf("the folder is %s", state)
			}
			return os.ReadFile(path) //nolint:gosec // Docker says that this is one of the user's Compose files.
		},
		ReadKey: func(ctx context.Context, root, file string, source pack.KeySource) (string, appkey.State) {
			return appkey.Read(ctx, root, file, source, probeTimeout)
		},
		Seek: func(ctx context.Context, root string, as []string, wants []appkey.Want) ([]appkey.Place, bool) {
			return appkey.Seek(ctx, root, as, wants, probeTimeout)
		},
	}, nil
}

// addresses returns this machine's own addresses. Without them, Croft can't
// follow a link that uses one, and says so.
func addresses() []net.IP {
	found, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	var ips []net.IP
	for _, a := range found {
		if n, ok := a.(*net.IPNet); ok {
			ips = append(ips, n.IP)
		}
	}
	return ips
}

// loadKeys reads the API keys, by container name. With no file named, it uses
// the usual one if it exists.
func loadKeys(file string) (map[string]string, error) {
	optional := file == ""
	if optional {
		usual, err := usualKeysFile()
		if err != nil {
			return map[string]string{}, nil //nolint:nilerr // No home folder means no keys file.
		}
		file = usual
	}
	info, err := os.Stat(file)
	if optional && errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("other users can open %s. Run: chmod 600 %s", file, file)
	}
	data, err := os.ReadFile(file) //nolint:gosec // The user chose this file.
	if err != nil {
		return nil, err
	}
	var keys map[string]string
	if err := json.Unmarshal(data, &keys); err != nil {
		// The error itself could quote part of a key.
		return nil, fmt.Errorf(`%s must look like {"container name": "key"}`, file)
	}
	return keys, nil
}

// describe writes an overview in plain English.
func describe(o overview.Overview) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }

	line("%s", strings.Join(o.Headline, " "))
	if o.Note != "" {
		line("%s", o.Note)
	}
	var details []overview.Detail
	for _, source := range o.Sources {
		line("\n%s: %s", source.Name, strings.ToLower(source.Summary))
		for _, step := range source.Steps {
			word := ""
			if step.Word != "" {
				word = " (" + step.Word + ")"
			}
			line("  %-8s %s%s", step.Name, strings.Join(step.Apps, ", "), word)
			for _, d := range step.Details {
				// Sources share apps, so the same detail can come up twice.
				if step.Status == pack.OK {
					d.Text = "" // It lists everything that works, which hides the warnings.
				}
				seen := slices.ContainsFunc(details, func(e overview.Detail) bool {
					return e.Title == d.Title && e.Text == d.Text && slices.Equal(e.Notes, d.Notes)
				})
				if (step.Status != pack.OK || len(d.Notes) > 0) && !seen {
					details = append(details, d)
				}
			}
		}
	}
	for _, d := range details {
		title := d.Title
		if d.Stopped != nil {
			title += " at " + d.Stopped.Local().Format("15:04 on 2 January")
		}
		line("\n%s", title)
		if d.Text != "" {
			line("  %s", d.Text)
		}
		for _, note := range d.Notes {
			line("  %s", note)
		}
		for _, e := range d.Evidence {
			line("  %s", e)
		}
		if d.Fix != nil {
			line("  %s", strings.TrimSpace(d.Fix.Say+" "+d.Fix.Command))
			if len(d.Fix.Steps) > 0 {
				line("  Croft can do this for you: croft fix")
			}
		}
		if d.Test {
			line("  To test it, run: croft check --read-media")
		}
	}
	if len(o.NotChecked) > 0 {
		line("\nCroft doesn't know these containers, so it didn't check them: %s.", strings.Join(o.NotChecked, ", "))
	}
	return text.String()
}
