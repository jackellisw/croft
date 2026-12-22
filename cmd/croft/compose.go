package main

import (
	"fmt"
	"io"
	"os"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// compose prints the Compose file for what a croft.yaml asks for. It changes
// nothing, and it doesn't talk to Docker.
func compose(args []string, out, errOut io.Writer) int {
	if len(args) != 1 {
		_, _ = fmt.Fprint(errOut, usage)
		return 2
	}
	fail := func(err error) int {
		_, _ = fmt.Fprintf(errOut, "Croft can't write a Compose file from %s.\n%v\n", args[0], err)
		return 2
	}
	data, err := os.ReadFile(args[0]) //nolint:gosec // The user names their own file.
	if err != nil {
		return fail(err)
	}
	known, err := pack.Load(packs.FS)
	if err != nil {
		return fail(err)
	}
	stack, err := setup.Read(data, known)
	if err != nil {
		return fail(err)
	}
	file, err := stack.Compose()
	if err != nil {
		return fail(err)
	}
	if _, err := out.Write(file); err != nil {
		return fail(err)
	}
	for _, note := range stack.Notes() {
		_, _ = fmt.Fprintln(errOut, note)
	}
	return 0
}
