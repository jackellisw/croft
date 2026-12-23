// Command croft looks after the apps in a home media stack.
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/helper"
	"github.com/jackellisw/croft/internal/mounts"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const usage = `Usage:
  croft check [--json] [--fresh] [--read-media] [--keys FILE]
  croft trace [--keys FILE] [--kind film|tv|music|book] TITLE
  croft fix [--keys FILE] [PROBLEM]
  croft update [--no-read] [--keys FILE] [CONTAINER]
  croft undo [--keys FILE]
  croft history
  croft setup CROFT.YAML
  croft compose CROFT.YAML
  croft use [--all | STACK]
  croft password
  croft serve [--port 4747] [--keys FILE]
  croft access on [NAME...]
  croft access off
  croft key [--keys FILE] CONTAINER
  croft mcp [--keys FILE]
  croft version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, out, errOut io.Writer) int {
	// Croft starts itself with a hidden command to touch files that could block.
	if helped, err := helper.Serve(args, out, mounts.Commands, appkey.Commands); err != nil {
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
	case len(args) >= 1 && args[0] == "trace":
		return trace(context.Background(), args[1:], out, errOut)
	case len(args) >= 1 && args[0] == "fix":
		return fix(context.Background(), args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "update":
		return update(context.Background(), args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "undo":
		return undo(context.Background(), args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "history":
		return showHistory(context.Background(), args[1:], out, errOut)
	case len(args) >= 1 && args[0] == "setup":
		return setUp(context.Background(), args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "use":
		return use(context.Background(), args[1:], out, errOut)
	case len(args) >= 1 && args[0] == "compose":
		return compose(args[1:], out, errOut)
	case len(args) >= 1 && args[0] == "password":
		return setPassword(args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "serve":
		return serve(context.Background(), args[1:], out, errOut)
	case len(args) >= 1 && args[0] == "access":
		return setAccess(args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "key":
		return saveKey(args[1:], os.Stdin, out, errOut)
	case len(args) >= 1 && args[0] == "mcp":
		return serveAgent(context.Background(), args[1:], &mcp.StdioTransport{}, errOut)
	}
	_, _ = fmt.Fprint(errOut, usage)
	return 2
}
