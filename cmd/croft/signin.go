package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/signin"
)

// ownFolder is where Croft keeps its keys.
func ownFolder() (signin.Folder, error) {
	file, err := usualKeysFile()
	return signin.Folder(filepath.Dir(file)), err
}

// signIns says how Docker can get images that aren't public.
func signIns() (engine.SignIns, error) {
	folder, err := ownFolder()
	return engine.SignIns{Folder: folder, InDocker: signin.InDocker, Look: func(ctx context.Context, image string, in engine.SignIn, typed signin.Login) (docker.Remote, error) {
		return lookUp(ctx, folder, image, in, typed)
	}}, err
}

// lookUp asks a registry which image a tag stands for, with the sign-in that the
// plan would use.
func lookUp(ctx context.Context, own signin.Folder, image string, in engine.SignIn, typed signin.Login) (found docker.Remote, err error) {
	settings := ""
	switch in.Way {
	case engine.ByCroft:
		settings = in.Folder
	case engine.ByHand:
		folder, remove, err := own.Once(typed)
		if err != nil {
			return docker.Remote{}, err
		}
		defer func() { _ = remove() }() // The next one sweeps up what is left.
		settings = folder
	}
	return docker.Private(ctx, settings, image)
}

// askAll asks a person to type accounts in a terminal. The names in the answer
// are such as "login.password".
func askAll(in *os.File, out io.Writer, questions []pack.Question) (map[string]string, error) {
	if !term.IsTerminal(int(in.Fd())) {
		return nil, errors.New("a person has to type that. Run the command in a terminal")
	}
	typed := map[string]string{}
	for _, q := range questions {
		skip := ""
		if q.Optional {
			skip = " To skip it, press Enter."
		}
		_, _ = fmt.Fprintf(out, "%s\n%s%s\n", q.Name, q.Say, skip)
		for _, f := range q.Fields {
			value, err := askField(in, out, f)
			if err != nil {
				return nil, err
			}
			if value != "" {
				typed[string(q.Ask)+"."+f.ID] = value
			}
		}
		_, _ = fmt.Fprintln(out)
	}
	return typed, nil
}

func askField(in *os.File, out io.Writer, f pack.Field) (string, error) {
	if f.Note != "" {
		_, _ = fmt.Fprintf(out, "  %s\n", f.Note)
	}
	if len(f.Options) == 1 && f.Optional {
		_, _ = fmt.Fprintf(out, "  %s? Type yes, or press Enter for no: ", f.Name)
		value, err := typeLine(in)
		if strings.EqualFold(value, f.Options[0].Name) {
			return f.Options[0].ID, err
		}
		return "", err
	}
	for i, o := range f.Options {
		_, _ = fmt.Fprintf(out, "  %d. %s\n", i+1, o.Name)
	}
	if f.Secret {
		return ask(in, out, "  "+f.Name+": ")
	}
	_, _ = fmt.Fprintf(out, "  %s: ", f.Name)
	value, err := typeLine(in)
	if n, wrong := strconv.Atoi(value); wrong == nil && n > 0 && n <= len(f.Options) {
		return f.Options[n-1].ID, err
	}
	if i := slices.IndexFunc(f.Options, func(o pack.Option) bool { return strings.EqualFold(o.Name, value) }); i >= 0 {
		return f.Options[i].ID, err
	}
	return value, err
}

// typeLine reads a line that others may see. Ctrl+C ends the question.
func typeLine(in *os.File) (string, error) {
	stopped := make(chan os.Signal, 1)
	signal.Notify(stopped, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stopped)
	type line struct {
		text string
		err  error
	}
	typed := make(chan line, 1)
	go func() {
		var text []byte
		for one := make([]byte, 1); ; { // What comes after the line is the answer to the next question.
			n, err := in.Read(one)
			if n > 0 && one[0] != '\n' {
				text = append(text, one[0])
				continue
			}
			typed <- line{strings.TrimSpace(string(text)), err}
			return
		}
	}()
	select {
	case l := <-typed:
		return l.text, l.err
	case <-stopped:
		return "", errStopped
	}
}
