package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

const probeTimeout = 3 * time.Second

// check returns 0 when it finds no problem, 1 when it finds one, and 2 when it can't check.
func check(args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	asJSON := flags.Bool("json", false, "")
	readMedia := flags.Bool("read-media", false, "")
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	report, err := look(*keysFile, *readMedia)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't check your stack:", err)
		return 2
	}
	if *asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(report)
	} else {
		_, err = io.WriteString(out, describe(report))
	}
	if err != nil {
		return 2
	}
	if len(report.Problems()) > 0 {
		return 1
	}
	return 0
}

func look(keysFile string, readMedia bool) (engine.Report, error) {
	known, err := pack.Load(packs.FS)
	if err != nil {
		return engine.Report{}, err
	}
	keys, err := loadKeys(keysFile)
	if err != nil {
		return engine.Report{}, err
	}
	socket, err := docker.SocketFromEnv()
	if err != nil {
		return engine.Report{}, err
	}
	return engine.Check(context.Background(), engine.Config{
		Packs:      known,
		Docker:     docker.New(socket),
		Keys:       keys,
		ReadMedia:  readMedia,
		HostMounts: mounts.Host,
		Probe: func(ctx context.Context, path string) mounts.State {
			return mounts.Probe(ctx, path, probeTimeout)
		},
		FirstLink: func(ctx context.Context, path string) (mounts.Link, mounts.State) {
			return mounts.FirstLink(ctx, path, probeTimeout)
		},
	})
}

// loadKeys reads the API keys, by container name. With no file named, it uses
// the usual one if it exists.
func loadKeys(file string) (map[string]string, error) {
	optional := file == ""
	if optional {
		dir, err := os.UserConfigDir()
		if err != nil {
			return map[string]string{}, nil //nolint:nilerr // No home folder means no keys file.
		}
		file = filepath.Join(dir, "croft", "keys.json")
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

// describe writes a report in plain English, with the causes first.
func describe(r engine.Report) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }

	blocked := map[string][]string{}
	var unsure []engine.Result
	working := 0
	for _, result := range r.Results {
		switch result.Status {
		case pack.OK:
			working++
		case engine.Blocked:
			blocked[result.BlockedBy] = append(blocked[result.BlockedBy], result.ID)
		case pack.Unknown, pack.Skipped:
			unsure = append(unsure, result)
		case pack.Broken:
		}
	}
	problems := r.Problems()
	line("%s", headline(len(r.Results), len(problems), len(unsure), len(r.NotChecked)))
	for _, p := range problems {
		line("\n%s", p.Say)
		for _, e := range p.Evidence {
			line("  %s", e)
		}
		if waiting := blocked[p.ID]; len(waiting) > 0 {
			line("  Croft can't check these until it's fixed: %s.", strings.Join(waiting, ", "))
		}
	}
	if len(unsure) > 0 {
		line("\nNot checked:")
		for _, u := range unsure {
			line("  %s", u.Say)
		}
	}
	if len(r.NotChecked) > 0 {
		line("\nCroft doesn't know these containers: %s.", strings.Join(r.NotChecked, ", "))
	}
	if working > 0 {
		line("\nChecks that passed: %d.", working)
	}
	return text.String()
}

func headline(results, problems, unsure, strangers int) string {
	switch {
	case problems == 1:
		return "Croft found 1 problem."
	case problems > 1:
		return fmt.Sprintf("Croft found %d problems.", problems)
	case results == 0:
		return "Croft found no apps that it knows."
	case unsure > 0:
		return "Croft found no problems, but it couldn't check everything."
	case strangers > 0:
		return "Everything Croft checked is working."
	default:
		return "Everything is working."
	}
}
