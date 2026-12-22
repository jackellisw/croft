// Command croft looks after the apps in a home media stack.
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/jackellisw/croft/internal/mounts"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `Usage:
  croft check [--json] [--read-media] [--keys FILE]
  croft serve [--port 4747] [--keys FILE]
  croft version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	// Croft starts itself with a hidden command to look at a mount.
	if helped, err := mounts.Helper(args, out); err != nil {
		return 2
	} else if helped {
		return 0
	}
	switch {
	case len(args) == 1 && args[0] == "version":
		_, _ = fmt.Fprintln(out, version)
		return 0
	case len(args) >= 1 && args[0] == "check":
		return check(args[1:], out, errOut)
	case len(args) >= 1 && args[0] == "serve":
		return serve(context.Background(), args[1:], out, errOut)
	}
	_, _ = fmt.Fprint(errOut, usage)
	return 2
}
