package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jackellisw/croft/internal/agent"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// serveAgent answers an AI agent over standard input and output until it leaves.
func serveAgent(ctx context.Context, args []string, transport mcp.Transport, errOut io.Writer) int {
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		flags.Usage()
		return 2
	}
	server := agent.New(func(ctx context.Context) (engine.Report, error) {
		const readMedia = false // An agent can't agree to a cost for the user.
		return look(ctx, *keysFile, readMedia)
	}, func(ctx context.Context, container string, lines int) ([]string, error) {
		cfg, err := configure(*keysFile, false)
		if err != nil {
			return nil, err
		}
		return engine.Logs(ctx, cfg, container, lines)
	}, func(ctx context.Context, kind pack.Kind, title string) (engine.Journey, error) {
		return follow(ctx, *keysFile, kind, title)
	}, version)
	if err := server.Run(ctx, transport); err != nil && !errors.Is(err, io.EOF) {
		_, _ = fmt.Fprintln(errOut, "Croft stopped answering the agent:", err)
		return 1
	}
	return 0
}
