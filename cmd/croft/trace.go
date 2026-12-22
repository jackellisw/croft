package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// trace returns 0 when nothing stops the film or series, 1 when something does, and 2 when it can't tell.
func trace(ctx context.Context, args []string, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("trace", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	keysFile := flags.String("keys", "", "")
	kind := flags.String("kind", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() == 0 || *kind != "" && !slices.Contains(pack.Kinds, pack.Kind(*kind)) {
		flags.Usage()
		return 2
	}
	found, err := follow(ctx, *keysFile, pack.Kind(*kind), strings.Join(flags.Args(), " ")) // People forget the quotes.
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't follow that title:", err)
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

func follow(ctx context.Context, keysFile string, kind pack.Kind, title string) (engine.Journey, error) {
	const readMedia = false
	cfg, err := configure(keysFile, readMedia)
	if err != nil {
		return engine.Journey{}, err
	}
	return engine.Trace(ctx, cfg, kind, title)
}

func describeJourney(j engine.Journey) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }
	line("%s", j.Say)
	for _, choice := range j.Choices {
		line("  %-5s  %s", choice.Kind, choice.Title)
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
	if j.Parts != nil && len(j.Parts.Missing) > 0 {
		describeMissing(line, *j.Parts)
	}
	if j.Cause != nil {
		line("\nTo see more about that problem and how to fix it, run: croft check")
	}
	line("\nCroft didn't play anything. To test whether your files play, run: croft check --read-media")
	return text.String()
}

func describeMissing(line func(string, ...any), parts engine.Tally) {
	line("\nStill missing:")
	for _, p := range parts.Missing {
		line("  %s: %s", p.Name, p.Say)
	}
	if more := parts.Wanted - parts.Here - len(parts.Missing); more > 0 {
		line("  and %d more", more)
	}
}
