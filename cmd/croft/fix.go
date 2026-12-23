package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/desk"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
)

// stops are the signals that ask Croft to stop. It gets SIGHUP when its
// terminal goes away, for example when an SSH connection drops. Croft then
// finishes its step and puts things back.
var stops = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}

// fix shows what Croft would do about a problem, asks for the password, and
// does it. It returns 0 if the problem is gone or there was none, 1 if it is
// still there, and 2 if Croft did nothing.
func fix(ctx context.Context, args []string, in *os.File, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("fix", flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { _, _ = fmt.Fprint(errOut, usage) }
	keysFile := flags.String("keys", "", "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 1 {
		flags.Usage()
		return 2
	}
	ctx, stop := signal.NotifyContext(ctx, stops...)
	defer stop()
	report, err := look(ctx, *keysFile, false)
	if err != nil {
		_, _ = fmt.Fprintln(errOut, "Croft couldn't check your stack:", err)
		return 2
	}
	plan, say, ok := choose(report, flags.Arg(0))
	if !ok {
		_, _ = fmt.Fprint(out, say)
		if len(report.Problems()) == 0 {
			return 0
		}
		return 2
	}
	again := func(ctx context.Context) (change.Plan, error) {
		report, err := look(ctx, *keysFile, false)
		if err != nil {
			return change.Plan{}, err
		}
		plan, _, _ := choose(report, plan.Problem)
		return plan, nil
	}
	return carryOut(ctx, desk.Work{Plan: plan, Again: again}, *keysFile, in, out, errOut)
}

// carryOut shows a plan, asks for the password, and does it. At the end it says
// what is left for the person to do.
func carryOut(ctx context.Context, work desk.Work, keysFile string, in *os.File, out, errOut io.Writer) int {
	// If whatever reads Croft's output goes away, Croft still has to finish. This
	// makes a write fail instead of ending Croft.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	_, _ = fmt.Fprint(out, describePlan(work.Plan))
	finish := work.Finish
	reach := func(p change.Point) {
		if p.Missed && p.Say != "" {
			finish = append(slices.Clone(finish), p.Say)
		}
		if p.Stage != change.Waiting {
			return
		}
		list(out, "You can do this in the meantime:", finish)
		finish = nil
		_, _ = fmt.Fprintln(out, "\nTo stop here, press Ctrl+C. Your apps keep running.")
	}
	outcome, err := func() (change.Outcome, error) {
		yes, err := askYes(in, out, work.Plan.ID)
		if err != nil {
			return change.Outcome{}, err
		}
		return apply(ctx, keysFile, work, yes, func(step string) { _, _ = fmt.Fprintln(out, step) }, reach)
	}()
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft didn't change anything: %v.\n", err)
		return 2
	}
	_, _ = fmt.Fprint(out, describeOutcome(outcome))
	if outcome.Result == history.Unfinished {
		list(out, toDo, slices.Concat(desk.Rest(work, outcome), finish))
	}
	if outcome.Result != history.Worked || len(outcome.Worse) > 0 {
		return 1
	}
	list(out, toDo, finish)
	return 0
}

const toDo = "This is left for you to do:"

// list writes lines below a title, if there are any.
func list(out io.Writer, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	_, _ = fmt.Fprintf(out, "\n%s\n", title)
	for _, say := range lines {
		_, _ = fmt.Fprintln(out, "  "+say)
	}
}

// apply carries out an approved plan on this machine.
func apply(ctx context.Context, keysFile string, work desk.Work, yes *approval.Approval, tell func(string), reach func(change.Point)) (change.Outcome, error) {
	log, err := openHistory(ctx)
	if err != nil {
		return change.Outcome{}, err
	}
	defer func() { _ = log.Close() }()
	c, err := newChanger(ctx, keysFile, work.Plan, log)
	if err != nil {
		return change.Outcome{}, err
	}
	c.Tell, c.Reach, c.Typed, c.Forget = tell, reach, work.Typed, work.Drop
	return c.Apply(ctx, work.Plan.ID, work.Again, yes)
}

// newChanger connects a plan to this machine.
func newChanger(ctx context.Context, keysFile string, plan change.Plan, log *history.Log) (change.Changer, error) {
	dir, err := stateDir()
	if err != nil {
		return change.Changer{}, err
	}
	socket, err := docker.SocketFromEnv()
	if err != nil {
		return change.Changer{}, err
	}
	own, err := ownFolder()
	if err != nil {
		return change.Changer{}, err
	}
	connect, err := staysIn(ctx, keysFile, plan)
	if err != nil {
		return change.Changer{}, err
	}
	return change.Changer{
		Look: func(ctx context.Context, reads bool) (engine.Report, error) {
			cfg, err := connect(reads)
			if err != nil {
				return engine.Report{}, err
			}
			return engine.Check(ctx, cfg)
		},
		Plays: func(ctx context.Context, container string) error {
			cfg, err := connect(false)
			if err != nil {
				return err
			}
			return engine.PlaysFilm(ctx, cfg, container)
		},
		Open: func(ctx context.Context, container string) (engine.Door, error) {
			cfg, err := connect(false)
			if err != nil {
				return engine.Door{}, err
			}
			return engine.Open(ctx, cfg, container)
		},
		Ready: func(ctx context.Context, container string) (bool, error) {
			cfg, err := connect(false)
			if err != nil {
				return false, err
			}
			return engine.Ready(ctx, cfg, container)
		},
		Keep:    func(container, key string) error { return addKey(keysFile, container, key) },
		Ours:    func(container string) bool { return claimed(ctx, container) },
		Longest: engine.LongestWait, Between: engine.BetweenLooks,
		Docker: change.CLI(socket), Log: log, Files: filepath.Join(dir, "files"), Settle: 3 * time.Minute, Pause: 2 * time.Second, Down: 30 * time.Second,
		Tell: func(string) {}, Own: own,
	}, nil
}

// staysIn returns a configure that stays with the stack that a plan is for. The
// first containers of a stack come while the plan runs, and the last ones go. In
// between, Croft must not turn to another stack.
func staysIn(ctx context.Context, keysFile string, plan change.Plan) (func(readMedia bool) (engine.Config, error), error) {
	scope := scopeOf(setup.Project)
	if !plan.New {
		cfg, err := configure(keysFile, false)
		if err != nil {
			return nil, err
		}
		if scope, err = cfg.Docker.Scope(ctx); err != nil {
			return nil, err
		}
	}
	return func(readMedia bool) (engine.Config, error) {
		cfg, err := configure(keysFile, readMedia)
		if err != nil {
			return engine.Config{}, err
		}
		cfg.Docker = cfg.Docker.Only(scope)
		return cfg, nil
	}, nil
}

// choose picks the plan for one problem. If it can't, it says why.
func choose(report engine.Report, problem string) (plan change.Plan, say string, ok bool) {
	problems, plans := report.Problems(), change.Plans(report)
	if problem != "" {
		i := slices.IndexFunc(plans, func(p change.Plan) bool { return p.Problem == problem })
		if i >= 0 {
			return plans[i], "", true
		}
		problems = slices.DeleteFunc(problems, func(r engine.Result) bool { return r.ID != problem })
		plans = nil
		if len(problems) == 0 {
			return change.Plan{}, fmt.Sprintf("Croft found no problem called %q. To see what is wrong, run: croft check\n", problem), false
		}
	}
	if len(plans) == 1 {
		return plans[0], "", true
	}
	var text strings.Builder
	switch {
	case len(problems) == 0:
		return change.Plan{}, "Croft found nothing to fix.\n", false
	case len(plans) > 1:
		_, _ = fmt.Fprint(&text, "Croft can fix more than one problem. Choose one:\n")
		for _, p := range plans {
			_, _ = fmt.Fprintf(&text, "\n%s\n  croft fix %s\n", p.Title, p.Problem)
		}
	default:
		_, _ = fmt.Fprint(&text, "Croft can't fix this by itself.\n")
		for _, r := range problems {
			_, _ = fmt.Fprintf(&text, "\n%s\n", r.Say)
			if r.Fix != nil {
				_, _ = fmt.Fprintf(&text, "  %s\n", strings.TrimSpace(r.Fix.Say+" "+r.Fix.Command))
			}
		}
	}
	return change.Plan{}, text.String(), false
}

func describePlan(p change.Plan) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }
	line("%s\n\nCroft will do this:", p.Title)
	for i, step := range p.Steps {
		line("\n%d. %s\n   %s", i+1, step.Say(), step.Command())
	}
	if len(p.Affects) > 0 {
		line("\nThis stops %s for a while.", strings.Join(p.Affects, " and "))
	}
	if len(p.Ports) > 0 {
		line("\nThis is where the apps answer on this machine:")
		for _, port := range p.Ports {
			line("   %s", port)
		}
	}
	if p.Say != "" && (p.App != "" || p.New) {
		line("\n%s", p.Say)
	}
	if p.Reads {
		line("\nBefore and after, Croft reads about 1 MB of a film from each source, to see whether it plays. Your provider can charge for that. To leave it out, add --no-read.")
	}
	line("\n%s", p.Undo)
	if len(p.Back) > 0 {
		line("\nThese are the steps back. Croft takes only the ones it needs.\n")
		for _, step := range p.Back {
			line("   %s", step.Command())
		}
	}
	line("")
	return text.String()
}

func describeOutcome(o change.Outcome) string {
	var text strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&text, format+"\n", args...) }
	line("%s", o.Say)
	for _, say := range o.Left {
		line("%s", say)
	}
	for _, r := range o.Worse {
		line("This worked before and doesn't now. %s", r.Say)
	}
	for _, r := range o.Unsure {
		line("This worked before, and Croft can't tell whether it still does. %s", r.Say)
	}
	for _, r := range o.Untold {
		line("Croft can't tell whether this works yet. %s", r.Say)
	}
	for _, r := range o.Next {
		line("There is another problem. %s", r.Say)
	}
	if o.Result != history.Worked || len(o.Worse)+len(o.Next)+len(o.Unsure)+len(o.Untold) > 0 {
		line("For the details, run: croft check")
	}
	return text.String()
}

// askYes asks for the Croft password, which approves one plan.
func askYes(in *os.File, out io.Writer, plan string) (*approval.Approval, error) {
	if !term.IsTerminal(int(in.Fd())) {
		return nil, errors.New("a person has to approve this. Run the command in a terminal")
	}
	file, err := passwordFile()
	if err != nil {
		return nil, err
	}
	if set, err := approval.Exists(file); err != nil {
		return nil, err
	} else if !set {
		return nil, approval.ErrNoPassword
	}
	for try := 1; ; try++ {
		password, err := ask(in, out, "To go ahead, type your Croft password: ")
		if err != nil {
			return nil, err
		}
		if password == "" {
			return nil, errors.New("you didn't approve it")
		}
		yes, err := approval.Give(file, password, plan)
		if errors.Is(err, approval.ErrWrong) && try < 3 {
			_, _ = fmt.Fprintln(out, "That isn't it. Try again, or press Enter to stop.")
			continue
		}
		return yes, err
	}
}

func ask(in *os.File, out io.Writer, question string) (string, error) {
	_, _ = fmt.Fprint(out, question)
	answer, err := readSecret(in)
	_, _ = fmt.Fprintln(out)
	return answer, err
}

// setPassword sets the password that approves changes, or replaces it.
func setPassword(args []string, in *os.File, out, errOut io.Writer) int {
	if len(args) > 0 {
		_, _ = fmt.Fprint(errOut, usage)
		return 2
	}
	if err := func() error {
		if !term.IsTerminal(int(in.Fd())) {
			return errors.New("a person has to type it. Run the command in a terminal")
		}
		file, err := passwordFile()
		if err != nil {
			return err
		}
		set, err := approval.Exists(file)
		if err != nil {
			return err
		}
		current := ""
		if set {
			if current, err = ask(in, out, "Your current Croft password: "); err != nil {
				return err
			}
		} else {
			_, _ = fmt.Fprintf(out, "Croft asks for this password before it changes anything. Don't give it to an AI agent.\nIt needs at least %d characters.\n", approval.Shortest)
		}
		next, err := ask(in, out, "New password: ")
		if err != nil {
			return err
		}
		again, err := ask(in, out, "The same again: ")
		if err != nil {
			return err
		}
		if next != again {
			return errors.New("the two weren't the same")
		}
		return approval.Set(file, current, next)
	}(); err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft didn't save a password: %v.\n", err)
		return 2
	}
	_, _ = fmt.Fprintln(out, "Saved.")
	return 0
}

// showHistory lists what Croft changed, with the newest first.
func showHistory(ctx context.Context, args []string, out, errOut io.Writer) int {
	if len(args) > 0 {
		_, _ = fmt.Fprint(errOut, usage)
		return 2
	}
	entries, err := readHistory(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "Croft can't read its history: %v.\n", err)
		return 2
	}
	_, _ = fmt.Fprint(out, describeHistory(entries))
	return 0
}

func openHistory(ctx context.Context) (*history.Log, error) {
	dir, err := stateDir()
	if err != nil {
		return nil, err
	}
	return history.Open(ctx, dir)
}

func readHistory(ctx context.Context) ([]history.Entry, error) {
	log, err := openHistory(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = log.Close() }()
	return log.Entries(ctx)
}

func describeHistory(entries []history.Entry) string {
	if len(entries) == 0 {
		return "Croft hasn't changed anything yet.\n"
	}
	var text strings.Builder
	for _, e := range entries {
		say := e.Say
		if e.Result == history.Running { // Nothing else has the history open, so this one can't be.
			say = fmt.Sprintf("Croft was cut off after step %d. To see how things are now, run: croft check. If it was an update, croft undo puts it back.", e.Step)
		}
		_, _ = fmt.Fprintf(&text, "%s  %s\n  %s\n", e.Started.Local().Format("2 January 2006, 15:04"), e.Title, say)
	}
	return text.String()
}

func passwordFile() (string, error) {
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "croft", "password.json"), err
}

// stateDir is where Croft keeps its history.
func stateDir() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "croft"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "croft"), err
}
