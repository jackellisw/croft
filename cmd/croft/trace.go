package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// trace returns 0 when nothing stops the film, 1 when something does, and 2 when it can't tell.
func trace(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("trace", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() == 0 {
		flags.Usage()
		return 2
	}
	found, err := follow(ctx, *keysFile, strings.Join(flags.Args(), " ")) // People forget the quotes.
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't follow that film:", err)
		return 2
	}
	if _, err := io.WriteString(out, describeJourney(found)); err != nil {
		return 2
	}
	switch found.Status {
	case pack.OK:
		return 0
	case engine.Stopped:
		return 1
	default:
		return 2
	}
}

func follow(ctx context.Context, keysFile, title string) (engine.Journey, error) {
	const readMedia = false
	cfg, err := configure(keysFile, readMedia)
	if err != nil {
		return engine.Journey{}, err
	}
	return engine.Trace(ctx, cfg, title)
}

func describeJourney(j engine.Journey) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }
	line("%s", j.Say)
	for _, choice := range j.Choices {
		line("  %s", choice)
	}
	if len(j.Steps) == 0 {
		return text.String()
	}
	line("")
	for _, step := range j.Steps {
		word := map[pack.Status]string{pack.Unknown: " (not checked)", engine.Blocked: " (not checked)"}[step.Status]
		line("  %-10s %s%s", step.App, step.Say, word)
		for _, evidence := range step.Evidence {
			line("  %-10s   %s", "", evidence)
		}
		if step.Fix != nil {
			line("  %-10s   %s", "", strings.TrimSpace(step.Fix.Say+" "+step.Fix.Command))
		}
	}
	if j.Cause != nil {
		line("\nTo see more about that problem and how to fix it, run: croft check")
	}
	line("\nCroft didn't play anything. To test whether films play, run: croft check --read-media")
	return text.String()
}
