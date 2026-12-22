// Command croft looks after the apps in a home media stack.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/jackellisw/croft/internal/mounts"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `Usage:
  croft check [--json] [--read-media] [--keys FILE]
  croft version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	switch {
	case len(args) == 1 && args[0] == "version":
		_, _ = fmt.Fprintln(out, version)
		return 0
	case len(args) >= 1 && args[0] == "check":
		return check(args[1:], out, errOut)
	case len(args) == 2 && args[0] == mounts.HelperCommand:
		// Croft starts itself with this command. See mounts.Probe.
		if err := mounts.Helper(args[1], out); err != nil {
			return 2
		}
		return 0
	}
	_, _ = fmt.Fprint(errOut, usage)
	return 2
}
