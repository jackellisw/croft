package change_test

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/signin"
)

const password = "a good one"

// A stack answers Croft's looks one after the other, and repeats the last.
type stack struct {
	looks []engine.Report
	ran   []string
	fail  error
	// failAt limits fail to commands that contain it.
	failAt string
	reads  int
	// again makes the plan. Without it, the plan is for the first problem.
	again func(context.Context) (change.Plan, error)
	// run takes the place of docker, and files is where the originals of edited files go.
	run   func(context.Context, ...string) (string, error)
	files string
	open  func(context.Context, string) (engine.Door, error)
	// settle and down are how long Croft waits, if the test cares.
	settle, down time.Duration
	// typed is what a person handed over.
	typed map[string]string
	// during is called while a step runs.
	during func()
	// own is the folder for Croft's keys, and told what Croft said on the way.
	own  signin.Folder
	told []string
}

func (s *stack) look(_ context.Context, reads bool) (engine.Report, error) {
	if reads {
		s.reads++
	}

	r := s.looks[0]
	if len(s.looks) > 1 {
		s.looks = s.looks[1:]
	}
	return r, nil
}

func (s *stack) docker(ctx context.Context, args ...string) (string, error) {
	if s.run != nil {
		return s.run(ctx, args...)
	}
	if s.during != nil {
		s.during()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	line := strings.Join(args, " ")
	s.ran = append(s.ran, line)
	if s.failAt != "" && !strings.Contains(line, s.failAt) {
		return "0", nil
	}
	return "0", s.fail
}

// planFor makes the plan for one problem from the next look.
func (s *stack) planFor(problem string) func(context.Context) (change.Plan, error) {
	return func(ctx context.Context) (change.Plan, error) {
		r, err := s.look(ctx, false)
		for _, p := range change.Plans(r) {
			if p.Problem == problem {
				return p, err
			}
		}
		return change.Plan{}, err
	}
}

func report(results ...engine.Result) engine.Report { return engine.Report{Results: results} }

func ok(id string) engine.Result { return engine.Result{ID: id, Status: pack.OK} }

func starting(id string) engine.Result { return engine.Result{ID: id, Status: pack.Unknown} }

func broken(id string, steps ...engine.Step) engine.Result {
	return engine.Result{ID: id, Status: pack.Broken, Say: id + " is broken.", Fix: &engine.Fix{Say: "Fix " + id + ".", Steps: steps}}
}

var (
	restart = engine.Step{Do: engine.Restart, Container: "films", ID: "1f"}
	start   = engine.Step{Do: engine.Start, Container: "shows", ID: "2e"}
)

// apply approves the plan for the first problem, and carries it out.
func (s *stack) apply(t *testing.T, ctx context.Context) (change.Outcome, history.Entry, error) { //nolint:revive // The test comes first.
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "password.json")
	approvaltest.Save(t, file, password)
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	again := s.again
	if again == nil {
		again = s.planFor(change.Plans(s.looks[0])[0].Problem)
	}
	first := s.looks
	if s.again == nil { // Making the plan again takes a look of its own.
		first = append([]engine.Report{first[0]}, first...)
	}
	plan, err := again(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s.looks = first
	yes, err := approval.Give(file, password, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.files = filepath.Join(dir, "files")
	c := change.Changer{Typed: s.typed, Look: s.look, Docker: s.docker, Open: s.open, Files: s.files, Log: log, Own: s.own, Tell: func(say string) { s.told = append(s.told, say) }, Settle: cmp.Or(s.settle, 50*time.Millisecond), Pause: time.Millisecond, Down: cmp.Or(s.down, time.Hour)}
	out, failed := c.Apply(ctx, plan.ID, again, yes)
	entries, err := log.Entries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		return out, history.Entry{}, failed
	}
	return out, entries[0], failed
}

func TestApply(t *testing.T) {
	problem := report(broken("films/answers", restart, start), ok("shows/answers"))
	ids := func(results []engine.Result) string {
		var list []string
		for _, r := range results {
			list = append(list, r.ID)
		}
		return strings.Join(list, " ")
	}
	tests := []struct {
		name        string
		after       []engine.Report
		fail        error
		ran         []string
		result      history.Result
		worse, next string
		step        int
	}{
		{name: "it works", after: []engine.Report{report(ok("films/answers"), ok("shows/answers"))},
			ran: []string{"restart films", "start shows"}, result: history.Worked, step: 2},
		{name: "the app needs a moment", after: []engine.Report{problem, report(broken("films/plays")), report(starting("films/answers")), report(ok("films/answers"))},
			ran: []string{"restart films", "start shows"}, result: history.Worked, step: 2},
		{name: "it didn't help", after: []engine.Report{problem},
			ran: []string{"restart films", "start shows"}, result: history.NotFixed, step: 2},
		{name: "it broke something else", after: []engine.Report{report(ok("films/answers"), broken("shows/answers"), broken("films/plays"))},
			ran: []string{"restart films", "start shows"}, result: history.Worked, worse: "shows/answers", next: "films/plays", step: 2},
		{name: "a step fails", fail: errors.New("no such container"),
			ran: []string{"restart films"}, result: history.Failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &stack{looks: slices.Concat([]engine.Report{problem}, tt.after), fail: tt.fail}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result != tt.result || ids(out.Worse) != tt.worse || ids(out.Next) != tt.next {
				t.Errorf("got %+v, want %s, worse %q, next %q", out, tt.result, tt.worse, tt.next)
			}
			if !slices.Equal(s.ran, tt.ran) {
				t.Errorf("ran %q, want %q", s.ran, tt.ran)
			}
			if entry.Result != tt.result || entry.Step != tt.step || entry.Say != out.Say || entry.Finished.IsZero() {
				t.Errorf("wrote down %+v", entry)
			}
		})
	}
}

// Between the plan and the yes, somebody else can change the stack.
func TestApplyRefusesAnOldPlan(t *testing.T) {
	recreated := restart
	recreated.ID = "another"
	for name, now := range map[string]engine.Report{
		"the problem has gone":         report(ok("films/answers")),
		"the container is another one": report(broken("films/answers", recreated)),
		"there is more to do":          report(broken("films/answers", start, restart)),
	} {
		t.Run(name, func(t *testing.T) {
			s := &stack{}
			s.looks = []engine.Report{report(broken("films/answers", restart))}
			plan := change.Plans(s.looks[0])[0]
			file := filepath.Join(t.TempDir(), "password.json")
			approvaltest.Save(t, file, password)
			yes, err := approval.Give(file, password, plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			s.looks = []engine.Report{now}
			_, err = change.Changer{Look: s.look, Docker: s.docker}.Apply(t.Context(), plan.ID, s.planFor("films/answers"), yes)
			if !errors.Is(err, change.ErrChanged) || s.ran != nil {
				t.Errorf("got %v and ran %q. Want ErrChanged and nothing run", err, s.ran)
			}
		})
	}
}

func TestApplyNeedsAYes(t *testing.T) {
	s := &stack{looks: []engine.Report{report(broken("films/answers", restart))}}
	plan := change.Plans(s.looks[0])[0]
	for _, forged := range []*approval.Approval{nil, {}} {
		if _, err := (change.Changer{Look: s.look, Docker: s.docker}).Apply(t.Context(), plan.ID, s.planFor("films/answers"), forged); err == nil || s.ran != nil {
			t.Errorf("got %v and ran %q without a yes", err, s.ran)
		}
	}
}

// Ctrl+C during a step lets the step finish, and writes down where Croft stopped.
func TestApplyStoppedHalfway(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	s := &stack{looks: []engine.Report{report(broken("films/answers", restart, start))}, during: stop}
	out, entry, err := s.apply(t, ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"restart films"}; !slices.Equal(s.ran, want) {
		t.Errorf("ran %q, want %q", s.ran, want)
	}
	if out.Result != history.Failed || entry.Result != history.Failed || entry.Step != 1 {
		t.Errorf("got %+v and wrote down %+v", out, entry)
	}
}

// Looking must stay unable to change anything, so only the command itself may
// use this package. See docs/decisions/0007-one-place-for-changes.md.
func TestLookingCannotChange(t *testing.T) {
	const module = "github.com/jackellisw/croft/"
	for _, looks := range []string{"internal/engine", "internal/docker", "internal/overview", "internal/api", "internal/pages", "internal/agent", "internal/mounts", "internal/appkey", "internal/handoff", "internal/hide"} {
		out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", module+looks).Output() //nolint:gosec // The list is above.
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(strings.Fields(string(out)), module+"internal/change") {
			t.Errorf("%s can reach the package that makes changes", looks)
		}
	}
}

// An app that is still starting hasn't been checked, so Croft must not say that it's fixed yet.
func TestApplyWaitsForAnAppToStart(t *testing.T) {
	s := &stack{looks: []engine.Report{report(broken("films/running", start)),
		report(ok("films/running"), starting("films/answers")), report(ok("films/running"), ok("films/answers"), ok("films/plays"))}}
	out, _, err := s.apply(t, t.Context())
	if err != nil || out.Result != history.Worked {
		t.Fatalf("got %+v, %v", out, err)
	}
	if len(s.looks[0].Results) != 3 {
		t.Error("Croft stopped looking while the app was still starting")
	}
}

// An app that loads its library again after an update isn't broken by it.
func TestUpdateOfAnAppThatLoads(t *testing.T) {
	works := report(ok("films/running"), ok("films/library"), ok("films/mount"))
	loading := report(ok("films/running"),
		engine.Result{ID: "films/library", Status: pack.Unknown, Loading: true, Say: "Films is still loading."},
		engine.Result{ID: "films/mount", Status: engine.Blocked, BlockedBy: "films/library"})
	s := &stack{looks: []engine.Report{works, loading}, settle: time.Hour}
	s.again = func(context.Context) (change.Plan, error) {
		return change.Update(updateOf(t.TempDir(), t.TempDir()+"/1/1"), false), nil
	}
	first, err := s.again(t.Context())
	s.again = func(context.Context) (change.Plan, error) { return first, err }
	out, _, err := s.apply(t, t.Context())
	if err != nil || out.Result != history.Worked || len(out.Unsure) != 1 || out.Unsure[0].Say != "Films is still loading." {
		t.Errorf("got %+v, %v", out, err)
	}
}

// updateOf is a small update of films. Its copy goes to a folder of its own.
func updateOf(data, copies string) engine.Update {
	compose := &docker.Compose{Project: "media", Service: "films", Dir: "/srv", Files: []string{"/srv/compose.yaml"}}
	services := []string{"films"}
	from, kept := engine.Folder{Path: data}, engine.Folder{Path: copies}
	return engine.Update{
		Container: "films", App: "Films", Newest: "sha256:new", Affects: []string{"films"}, Copies: []string{copies},
		Steps: []engine.Step{
			{Do: engine.Pull, Image: "example.org/films@sha256:new"},
			{Do: engine.Measure, Image: "sha256:old", From: from, To: kept},
			{Do: engine.ComposeStop, Compose: compose, Services: services},
			{Do: engine.Copy, Image: "sha256:old", From: from, To: kept},
			{Do: engine.ComposeUp, Compose: compose, Services: services},
		},
		Back: []engine.Return{
			{From: 5, Step: engine.Step{Do: engine.Empty, Image: "sha256:old", From: kept, To: from}},
			{From: 5, Step: engine.Step{Do: engine.Copy, Image: "sha256:old", From: kept, To: from}},
			{From: 5, Step: engine.Step{Do: engine.Tag, Image: "sha256:old", Ref: "example.org/films:1"}},
			{From: 3, Until: 5, Step: engine.Step{Do: engine.ComposeStart, Compose: compose, Services: services}},
		},
	}
}

// The app puts a link in place of its data while it runs. An undo must not empty
// the folder that the link leads to.
func TestDataTurnsIntoALink(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, copies := filepath.Join(top, "data"), filepath.Join(top, "copies", "1")
	if err := errors.Join(os.Mkdir(data, 0o700), os.MkdirAll(copies, 0o700), os.WriteFile(filepath.Join(copies, "films.db"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	u := updateOf(data, copies)
	for i := range u.Steps {
		u.Steps[i].From.Exact = u.Steps[i].From.Path == data
	}
	for i := range u.Back {
		u.Back[i].To.Exact = u.Back[i].To.Path == data
	}
	s := &stack{looks: []engine.Report{report(ok("films/answers")), report(broken("films/answers"))}}
	s.during = func() {
		if len(s.ran) == 4 { // The new version starts now.
			if err := errors.Join(os.Remove(data), os.Symlink(top, data)); err != nil {
				t.Error(err)
			}
		}
	}
	s.again = func(context.Context) (change.Plan, error) { return change.Update(u, false), nil }
	out, _, err := s.apply(t, t.Context())
	if err != nil || out.Result != history.Failed || !strings.Contains(out.Say, "is a link now") {
		t.Errorf("got %+v, %v", out, err)
	}
	for _, line := range s.ran {
		if strings.Contains(line, "--entrypoint find") {
			t.Errorf("Croft emptied a folder: %s", line)
		}
	}
}

func TestUpdate(t *testing.T) {
	works := report(ok("films/answers"), ok("shows/answers"))
	down := report(broken("films/answers"), ok("shows/answers"))
	all := []string{"pull", "du", "stop", "cp", "up"}
	tests := []struct {
		name  string
		after []engine.Report
		// failAt is part of the command that fails, and copied says whether the copy has anything in it.
		failAt string
		copied bool
		ran    []string
		result history.Result
		say    string
	}{
		{name: "it works", after: []engine.Report{works}, copied: true, ran: all, result: history.Worked, say: "Updated."},
		{name: "the app needs a moment", after: []engine.Report{down, works}, copied: true, ran: all, result: history.Worked},
		{name: "the new version is broken", after: []engine.Report{down}, copied: true,
			ran: slices.Concat(all, []string{"find", "cp", "tag"}), result: history.Undone, say: "films/answers is broken"},
		{name: "the download fails", after: []engine.Report{works}, failAt: "pull", ran: all[:1], result: history.Failed, say: "Step 1 of 5"},
		{name: "the copy fails, so the old version starts again", after: []engine.Report{works}, failAt: "--entrypoint cp",
			ran: []string{"pull", "du", "stop", "cp", "start"}, result: history.Undone, say: "Step 4 of 5"},
		{name: "there is nothing to put back, so nothing is deleted", after: []engine.Report{down}, copied: false,
			ran: all, result: history.Failed, say: "there is no copy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			copies := filepath.Join(t.TempDir(), "1", "1")
			s := &stack{looks: slices.Concat([]engine.Report{works}, tt.after), failAt: tt.failAt}
			if tt.failAt != "" {
				s.fail = errors.New("no")
			}
			if tt.copied {
				if err := errors.Join(os.MkdirAll(copies, 0o700), os.WriteFile(filepath.Join(copies, "films.db"), nil, 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			u := updateOf(t.TempDir(), copies)
			s.again = func(context.Context) (change.Plan, error) { return change.Update(u, true), nil }
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var ran []string
			for _, line := range s.ran {
				words := strings.Fields(line)
				for _, known := range []string{"pull", "du", "stop", "cp", "up", "find", "tag", "start"} {
					if words[0] == known || words[0] == "compose" && slices.Contains(words, known) || words[0] == "run" && strings.Contains(line, "--entrypoint "+known+" ") {
						ran = append(ran, known)
						break
					}
				}
			}
			if !slices.Equal(ran, tt.ran) {
				t.Errorf("ran %q, want %q", ran, tt.ran)
			}
			if out.Result != tt.result || !strings.Contains(out.Say, tt.say) || entry.Result != tt.result {
				t.Errorf("got %+v, want %s and %q", out, tt.result, tt.say)
			}
			if want := map[bool]int{true: 2, false: 1}[tt.result == history.Worked || tt.result == history.Undone && tt.after[0].Problems() == nil]; s.reads != want {
				t.Errorf("read films %d times, want %d", s.reads, want)
			}
		})
	}
}

// A registry that is busy says when to come back. One that wants an account doesn't.
func TestBusyRegistry(t *testing.T) {
	const busy = `docker said "toomanyrequests: retry-after: 699.222µs, allowed: 44000/minute"`
	const limit = `docker said "toomanyrequests: You have reached your unauthenticated pull rate limit."`
	tests := []struct {
		name  string
		say   string
		times int // The registry refuses this often.
		pulls int
		works bool
	}{
		{name: "it is busy for a moment", say: busy, times: 3, pulls: 4, works: true},
		{name: "it stays busy", say: busy, times: 100, pulls: 6},
		{name: "it wants an account", say: limit, times: 100, pulls: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pulls := 0
			s := &stack{looks: []engine.Report{report(ok("films/answers"))}}
			s.run = func(_ context.Context, args ...string) (string, error) {
				if args[0] != "pull" {
					return "0", nil
				}
				if pulls++; pulls <= tt.times {
					return "", errors.New(tt.say)
				}
				return "", nil
			}
			u := updateOf(t.TempDir(), filepath.Join(t.TempDir(), "1", "1"))
			s.again = func(context.Context) (change.Plan, error) { return change.Update(u, false), nil }
			out, _, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if pulls != tt.pulls || (out.Result == history.Worked) != tt.works {
				t.Errorf("Croft tried %d times, want %d: %+v", pulls, tt.pulls, out)
			}
			if !tt.works && !strings.Contains(out.Say, "toomanyrequests") {
				t.Errorf("Croft doesn't say why: %s", out.Say)
			}
		})
	}
}

// Docker sends a sign-in that it has for a registry with every download from there.
// If that one is too old, the registry refuses even an image that is for everybody.
func TestStaleSignIn(t *testing.T) {
	const denied = `docker said "Error response from daemon: error from registry: denied"`
	for _, tt := range []struct {
		name    string
		without error // What the registry says to somebody who isn't signed in.
		works   bool
	}{
		{name: "the image is for everybody", works: true},
		{name: "it isn't", without: errors.New(`docker said "unauthorized"`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &stack{looks: []engine.Report{report(ok("films/answers"))}, own: signin.Folder(t.TempDir())}
			var folder string
			s.run = func(_ context.Context, args ...string) (string, error) {
				switch args[0] {
				case "pull":
					return "", errors.New(denied)
				case "--config":
					folder = args[1]
					text, err := os.ReadFile(filepath.Join(folder, "config.json")) //nolint:gosec // The test made it.
					if err != nil || strings.TrimSpace(string(text)) != "{\n  \"auths\": {}\n}" || args[2] != "pull" {
						t.Errorf("docker got %q, and the settings are %s, %v", args, text, err)
					}
					return "", tt.without
				}
				return "0", nil
			}
			u := updateOf(t.TempDir(), filepath.Join(t.TempDir(), "1", "1"))
			s.again = func(context.Context) (change.Plan, error) { return change.Update(u, false), nil }
			out, _, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if (out.Result == history.Worked) != tt.works || !tt.works && !strings.Contains(out.Say, "denied") {
				t.Errorf("got %+v", out)
			}
			if _, err := os.Stat(folder); folder == "" || !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Croft tried without the sign-in: %t, and the settings for that are still there: %v", folder != "", err)
			}
			if told := strings.Join(s.told, "\n"); strings.Contains(told, "docker logout") != tt.works {
				t.Errorf("Croft says %s", told)
			}
		})
	}
}

func TestTakeBack(t *testing.T) {
	now := time.Date(2026, 12, 22, 5, 0, 0, 0, time.UTC)
	entry := func(id int64, p change.Plan, r history.Result, step int) history.Entry {
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return history.Entry{ID: id, Plan: data, Result: r, Step: step, Started: now.Add(-3 * time.Hour)}
	}
	up := change.Update(updateOf("/srv/films", "/copies/1"), false)
	fixed, _ := change.For(broken("films/answers", restart))
	tests := []struct {
		name    string
		entries []history.Entry
		undoes  int64
		steps   int
	}{
		{name: "nothing happened yet"},
		{name: "only a fix", entries: []history.Entry{entry(1, fixed, history.Worked, 1)}},
		{name: "an update", entries: []history.Entry{entry(2, fixed, history.Worked, 1), entry(1, up, history.Worked, 5)}, undoes: 1, steps: 3},
		{name: "an update that Croft undid already", entries: []history.Entry{entry(1, up, history.Undone, 5)}},
		{name: "an update that was undone later", entries: []history.Entry{entry(2, change.Plan{Undoes: 1}, history.Worked, 3), entry(1, up, history.Worked, 5)}},
		{name: "an update whose undo Croft couldn't check", entries: []history.Entry{entry(2, change.Plan{Undoes: 1}, history.NotFixed, 0), entry(1, up, history.Worked, 5)}},
		{name: "an update whose undo was cut off at the last check", entries: []history.Entry{entry(2, change.Plan{Undoes: 1, Steps: fixed.Steps}, history.Running, 1), entry(1, up, history.Worked, 5)}},
		{name: "an update whose undo was cut off before that", entries: []history.Entry{entry(2, change.Plan{Undoes: 1, Steps: fixed.Steps}, history.Running, 0), entry(1, up, history.Worked, 5)}, undoes: 1, steps: 3},
		{name: "cut off while it copied", entries: []history.Entry{entry(1, up, history.Running, 3)}, undoes: 1, steps: 1},
		{name: "cut off while the new version started", entries: []history.Entry{entry(1, up, history.Running, 4)}, undoes: 1, steps: 3},
		{name: "cut off before anything stopped", entries: []history.Entry{entry(1, up, history.Running, 0)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := change.TakeBack(tt.entries, now)
			if (err == nil) != (tt.undoes != 0) || p.Undoes != tt.undoes || len(p.Steps) != tt.steps {
				t.Errorf("got %+v, %v. Want %d steps that undo %d", p, err, tt.steps, tt.undoes)
			}
			if tt.steps == 3 && !strings.Contains(p.Undo, "about 3 hours old") {
				t.Errorf("it doesn't say how old the copy is: %s", p.Undo)
			}
		})
	}
}

// "Fixed." needs an answer that says so. No answer isn't one.
func TestFixedNeedsProof(t *testing.T) {
	before := report(ok("source/running"), broken("source/mount", restart))
	for name, after := range map[string]engine.Report{
		"the restart killed the app": report(broken("source/running"), engine.Result{ID: "source/mount", Status: engine.Blocked, BlockedBy: "source/running"}),
		"Croft can't tell any more":  report(ok("source/running"), engine.Result{ID: "source/mount", Status: pack.Unknown}),
		"the app is loading":         report(ok("source/running"), engine.Result{ID: "source/library", Status: pack.Unknown, Loading: true}, engine.Result{ID: "source/mount", Status: engine.Blocked, BlockedBy: "source/library"}),
		"the container has gone":     report(),
	} {
		t.Run(name, func(t *testing.T) {
			s := &stack{looks: []engine.Report{before, after}}
			out, entry, err := s.apply(t, t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if out.Result == history.Worked || out.Say == "Fixed." || entry.Result == history.Worked {
				t.Errorf("Croft says %q (%s) and wrote down %q, worse: %d", out.Say, out.Result, entry.Say, len(out.Worse))
			}
		})
	}
}

// The mount is still down. The same fault only has another ID now.
func TestStartedButStillNoMount(t *testing.T) {
	before := report(broken("source/running", start), engine.Result{ID: "source/mount", Status: engine.Blocked, BlockedBy: "source/running"})
	after := report(ok("source/running"), broken("source/mount"))
	s := &stack{looks: []engine.Report{before, after}}
	out, _, err := s.apply(t, t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if out.Result == history.Worked && len(out.Worse) == 0 {
		t.Error("a mount that is still down counts as fixed")
	}
}

// An error from Apply means "Croft did nothing", and croft fix prints
// "Croft didn't change anything". Here the disk fills up during a step.
func TestHistoryFailsAfterAStep(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "password.json")
	approvaltest.Save(t, file, password)
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s := &stack{looks: []engine.Report{report(broken("films/answers", restart))}}
	s.during = func() { _ = log.Close() } // Stands for any failed write.
	plan := change.Plans(s.looks[0])[0]
	yes, err := approval.Give(file, password, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := change.Changer{Look: s.look, Docker: s.docker, Log: log, Tell: func(string) {}}.Apply(t.Context(), plan.ID, s.planFor("films/answers"), yes)
	if err != nil && len(s.ran) > 0 {
		t.Errorf("Croft ran %q, then said it did nothing: %v (lost outcome: %q)", s.ran, err, out.Say)
	}
}

// One look can fail for a moment, for example when another container disappears
// between Docker's list and its details (docker.go returns that 404 as an error).
func TestOneFailedLook(t *testing.T) {
	problem := report(broken("films/answers", restart))
	s := &stack{looks: []engine.Report{problem, problem, report(ok("films/answers"))}}
	dir := t.TempDir()
	file := filepath.Join(dir, "password.json")
	approvaltest.Save(t, file, password)
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	plan := change.Plans(problem)[0]
	yes, err := approval.Give(file, password, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	look := func(context.Context, bool) (engine.Report, error) {
		if n++; n == 2 { // The first look is from before the change.
			return engine.Report{}, errors.New("docker answered 404 Not Found to /containers/1f/json")
		}
		if n > 2 {
			return report(ok("films/answers")), nil
		}
		return problem, nil
	}
	out, err := change.Changer{Look: look, Docker: s.docker, Log: log, Tell: func(string) {}, Settle: time.Second, Pause: time.Millisecond, Down: time.Hour}.Apply(t.Context(), plan.ID, s.planFor("films/answers"), yes)
	if err != nil || out.Result != history.Worked {
		t.Errorf("one failed look ended it after %d looks: %+v %v", n, out, err)
	}
}

// In a terminal, Ctrl+C goes to every process in the foreground group, so it
// reaches docker too. The step must still finish.
func TestCtrlCReachesDocker(t *testing.T) {
	if dir := os.Getenv("CROFT_TEST_DIR"); dir != "" { // This is the copy that plays Croft.
		_, stop := signal.NotifyContext(context.Background(), syscall.SIGINT)
		defer stop()
		_, err := change.CLI("/nonexistent/docker.sock")(context.WithoutCancel(t.Context()), "restart", "films")
		text := "ok"
		if err != nil {
			text = err.Error()
		}
		_ = os.WriteFile(filepath.Join(dir, "result"), []byte(text), 0o600) //nolint:gosec // The test chose the folder.
		return
	}
	dir := t.TempDir()
	script := "#!/bin/sh\necho x > " + dir + "/started\nsleep 1\necho x > " + dir + "/finished\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run", "^TestCtrlCReachesDocker$") //nolint:gosec,noctx // It runs this same test.
	cmd.Env = append(os.Environ(), "CROFT_TEST_DIR="+dir, "PATH="+dir+":"+os.Getenv("PATH"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Like a job in a shell.
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if _, err := os.Stat(dir + "/started"); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	_ = cmd.Wait()
	result, _ := os.ReadFile(dir + "/result") //nolint:gosec // The test chose the folder.
	_, err := os.Stat(dir + "/finished")
	if err != nil || strings.TrimSpace(string(result)) != "ok" {
		t.Errorf("docker finished: %v. The step returned %q", err == nil, result)
	}
}

// The time limit stops docker, but not something docker started.
func TestStepTimeLimit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\nsleep 4\necho late\n"), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := change.CLI("/nonexistent/docker.sock")(ctx, "restart", "films")
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("a limit of 0.2s took %s, and says %v", took.Round(time.Second/10), err)
	}
}
