// Command croft looks after the apps in a home media stack.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && args[0] == "version" {
		_, _ = fmt.Fprintln(out, version)
		return 0
	}
	_, _ = fmt.Fprintln(errOut, "Usage: croft version")
	return 2
}
