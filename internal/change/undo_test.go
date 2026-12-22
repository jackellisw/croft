package change_test

// These come from a review of updates and undo. Each one was a real fault.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
)

type looker func(ctx context.Context, reads bool) (engine.Report, error)

// carry approves a plan and carries it out. It returns the whole history afterwards.
func carry(t *testing.T, ctx context.Context, plan change.Plan, c change.Changer) (change.Outcome, []history.Entry) { //nolint:revive // The test comes first.
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "password.json")
	approvaltest.Save(t, file, password)
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	yes, err := approval.Give(file, password, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.Log, c.Settle, c.Pause, c.Down = log, 50*time.Millisecond, time.Millisecond, time.Hour
	if c.Tell == nil {
		c.Tell = func(string) {}
	}
	out, err := c.Apply(ctx, plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := log.Entries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out, entries
}

func inTurn(reports ...engine.Report) looker {
	return func(context.Context, bool) (engine.Report, error) {
		r := reports[0]
		if len(reports) > 1 {
			reports = reports[1:]
		}
		return r, nil
	}
}

var source = regexp.MustCompile(`source=([^,]+)`)

// files plays the parts of Docker that touch files: it empties and copies real folders, like root would.
func files(t *testing.T, ran *[]string) func(context.Context, ...string) (string, error) {
	return func(_ context.Context, args ...string) (string, error) {
		line := strings.Join(args, " ")
		*ran = append(*ran, line)
		var at []string
		for _, m := range source.FindAllStringSubmatch(line, -1) {
			at = append(at, m[1])
		}
		read := func(dir string) []os.DirEntry {
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			_ = os.Chmod(dir, 0o700) //nolint:gosec // Root can read any folder.
			list, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			_ = os.Chmod(dir, info.Mode())
			return list
		}
		switch {
		case strings.Contains(line, "--entrypoint find"):
			for _, f := range read(at[0]) {
				_ = os.RemoveAll(filepath.Join(at[0], f.Name()))
			}
		case strings.Contains(line, "--entrypoint cp"):
			for _, f := range read(at[0]) {
				data, _ := os.ReadFile(filepath.Join(at[0], f.Name())) //nolint:gosec // The test chose the folder.
				_ = os.WriteFile(filepath.Join(at[1], f.Name()), data, 0o600)
			}
		}
		return "0", nil
	}
}

func written(t *testing.T, id, undoes int64, p change.Plan, r history.Result) history.Entry {
	t.Helper()
	p.Undoes = undoes
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return history.Entry{ID: id, Plan: data, Result: r, Step: len(p.Steps), Started: time.Now().Add(-time.Hour)}
}

// Two updates, then "croft undo" twice. The second update deleted
// the first copy, but Croft can't look into that folder, takes that for a yes,
// empties the live folder and copies nothing back. Then it says "Undone."
func TestUndoTwiceDeletesTheData(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can look into every folder")
	}
	live, first, second := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(live, "films.db"), []byte("everything"), 0o600); err != nil {
		t.Fatal(err)
	}
	// cp -a gave the copy the mode and the owner of the app's folder. Then the
	// second update's Forget step deleted what was in it, but not the folder.
	if err := os.Chmod(first, 0o300); err != nil { //nolint:gosec // It stands for another user's 0700.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(first, 0o700) }) //nolint:gosec // So that it can be deleted.

	one, two := updateOf(live, first), updateOf(live, second)
	forget := engine.Step{Do: engine.Forget, Image: "sha256:old", From: engine.Folder{Path: second}, To: engine.Folder{Path: first}}
	two.Steps = slices.Insert(two.Steps, 4, forget)
	for i := range two.Back {
		if two.Back[i].From == 5 {
			two.Back[i].From = 6
		}
	}
	undo, err := change.TakeBack([]history.Entry{
		written(t, 3, 2, change.Plan{}, history.Worked), // The first "croft undo".
		written(t, 2, 0, change.Update(two, false), history.Worked),
		written(t, 1, 0, change.Update(one, false), history.Worked),
	}, time.Now())
	if err != nil {
		return // Refusing is right.
	}
	if err := undo.Ready(); err != nil {
		return // So is this.
	}
	var ran []string
	out, _ := carry(t, t.Context(), undo, change.Changer{Look: inTurn(report(ok("films/answers"))), Docker: files(t, &ran)})
	if _, err := os.Stat(filepath.Join(live, "films.db")); err != nil {
		t.Errorf("the app's data is gone, and there is no copy. Croft says %q (%s)", out.Say, out.Result)
	}
}

// The way back needs a folder that Croft's own user can't reach, such as one
// below /root. Docker can. Croft empties it, and then can't start the copy.
func TestCopyBackIntoAFolderCroftCannotReach(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can reach every folder")
	}
	locked, kept := filepath.Join(t.TempDir(), "root"), t.TempDir()
	live := filepath.Join(locked, "films")
	if err := errors.Join(os.MkdirAll(live, 0o700), os.WriteFile(filepath.Join(kept, "films.db"), nil, 0o600), os.Chmod(locked, 0)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) }) //nolint:gosec // So that it can be deleted.
	s := &stack{}
	works, down := report(ok("films/answers")), report(broken("films/answers"))
	out, _ := carry(t, t.Context(), change.Update(updateOf(live, kept), false), change.Changer{Look: inTurn(works, down), Docker: s.docker})
	last := s.ran[len(s.ran)-1]
	if strings.Contains(last, "--entrypoint find") {
		t.Errorf("Croft emptied the app's data and stopped there. It says (%s):\n%s", out.Result, out.Say)
	}
}

// A person presses Ctrl+C while Croft checks an update, or the checks fail.
// The update is in place and the copy is whole, but "croft undo" can't find it.
func TestUpdateThatWasNotCheckedCannotBeUndone(t *testing.T) {
	works, down := report(ok("films/answers")), report(broken("films/answers"))
	for _, name := range []string{"Ctrl+C during the check", "the checks fail"} {
		t.Run(name, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			looks := 0
			look := func(ctx context.Context, _ bool) (engine.Report, error) {
				if looks++; looks == 1 {
					return works, nil
				}
				if name != "the checks fail" {
					if looks == 3 { // Croft has seen by now that the app is down.
						stop()
					}
					return down, ctx.Err() // engine.Check does this too.
				}
				return engine.Report{}, errors.New("docker answered 500")
			}
			s := &stack{}
			out, entries := carry(t, ctx, change.Update(updateOf(t.TempDir(), t.TempDir()), false), change.Changer{Look: look, Docker: s.docker})
			if out.Result == history.Undone {
				return // Going back by itself would be fine as well.
			}
			if _, err := change.TakeBack(entries, time.Now()); err != nil {
				t.Errorf("the new version runs, unchecked. Croft says %q, and then croft undo says %q", out.Say, err)
			}
		})
	}
}

// The plan says "To go back, run: croft undo". That isn't true if the change didn't help.
func TestSettingThatDidNotHelpCannotBeUndone(t *testing.T) {
	step := engine.Step{Do: engine.Set, Container: "asker", Setting: &engine.Setting{App: "Asker", Entry: "Fetcher", Field: "port", From: "9", To: "80"}}
	plan, _ := change.For(broken("asker/reaches@fetcher", step))
	entry := written(t, 1, 0, plan, history.NotFixed)
	if _, err := change.TakeBack([]history.Entry{entry}, time.Now()); err != nil {
		t.Errorf("the plan says %q, but croft undo says %q", plan.Undo, err)
	}
}

// Croft says "put back how it was" even if it could never look.
func TestPutBackWithoutLooking(t *testing.T) {
	kept := t.TempDir()
	if err := os.WriteFile(filepath.Join(kept, "films.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, look := range map[string]func(n int) (engine.Report, error){
		"every look fails": func(n int) (engine.Report, error) {
			if n == 1 {
				return report(ok("films/answers")), nil
			}
			return engine.Report{}, errors.New("docker answered 500")
		},
		"the app is still down": func(n int) (engine.Report, error) {
			if n == 1 {
				return report(ok("films/answers")), nil
			}
			return report(broken("films/answers")), nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			n := 0
			s := &stack{failAt: " up ", fail: errors.New("port is already allocated")}
			ups := 0
			run := func(ctx context.Context, args ...string) (string, error) {
				if slices.Contains(args, "up") {
					if ups++; ups > 1 {
						return "", nil // Only the new version fails to start.
					}
				}
				return s.docker(ctx, args...)
			}
			out, entries := carry(t, t.Context(), change.Update(updateOf(t.TempDir(), kept), false), change.Changer{Docker: run,
				Look: func(context.Context, bool) (engine.Report, error) { n++; return look(n) }})
			if strings.HasSuffix(entries[0].Say, "Croft put back how it was.") {
				t.Errorf("the history says %q (%s). Worse: %d", entries[0].Say, out.Result, len(out.Worse))
			}
		})
	}
}

// People undo an update because the app is broken. If it is still broken
// afterwards, Croft says "is as it was before the update" and nothing else.
func TestUndoOfABrokenApp(t *testing.T) {
	kept := t.TempDir()
	if err := os.WriteFile(filepath.Join(kept, "films.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	undo, err := change.TakeBack([]history.Entry{written(t, 1, 0, change.Update(updateOf(t.TempDir(), kept), false), history.Worked)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	down := broken("films/running")
	down.Container = "films"
	looks := 0
	s := &stack{}
	out, _ := carry(t, t.Context(), undo, change.Changer{Docker: s.docker, Look: func(context.Context, bool) (engine.Report, error) {
		looks++
		return report(down), nil
	}})
	if out.Result == history.Worked && len(out.Worse)+len(out.Next)+len(out.Unsure) == 0 {
		t.Errorf("the app is still down. After %d look, Croft says only %q", looks-1, out.Say)
	}
}

// An app often has a problem that an undo can't solve, such as a missing indexer.
// Croft waited the full three minutes for that to go away.
func TestUndoWithAnOldProblem(t *testing.T) {
	kept := t.TempDir()
	if err := os.WriteFile(filepath.Join(kept, "films.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	undo, err := change.TakeBack([]history.Entry{written(t, 1, 0, change.Update(updateOf(t.TempDir(), kept), false), history.Worked)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old := broken("films/has-sources")
	old.Container = "films"
	now := report(ok("films/running"), old)
	s := &stack{looks: []engine.Report{now}, settle: 20 * time.Second, down: 20 * time.Millisecond, again: func(context.Context) (change.Plan, error) { return undo, nil }}
	started := time.Now()
	out, _, err := s.apply(t, t.Context()) // Checking the password takes seconds with -race.
	if took := time.Since(started); err != nil || took > 10*time.Second || len(out.Next) != 1 {
		t.Errorf("after %s, Croft says %q with %d other problems: %v", took, out.Say, len(out.Next), err)
	}
}

// "docker image prune --all" deletes the old image, whatever its name is.
// Croft notices only after it has stopped the app.
func TestUndoWithoutTheOldImage(t *testing.T) {
	kept := t.TempDir()
	if err := os.WriteFile(filepath.Join(kept, "films.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	u := updateOf(t.TempDir(), kept)
	stop := engine.Step{Do: engine.ComposeStop, Compose: u.Steps[2].Compose, Services: []string{"films"}} // As in PlanUpdate.
	u.Back = append([]engine.Return{{From: 5, Step: stop}}, u.Back...)
	undo, err := change.TakeBack([]history.Entry{written(t, 1, 0, change.Update(u, false), history.Worked)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := undo.Ready(); err != nil {
		return
	}
	s := &stack{failAt: "sha256:old", fail: errors.New("docker said \"No such image: sha256:old\"")}
	s.looks = []engine.Report{report(ok("films/running"))}
	s.again = func(context.Context) (change.Plan, error) { return undo, nil }
	if _, _, err := s.apply(t, t.Context()); err == nil || !strings.Contains(err.Error(), "isn't on this machine any more") {
		t.Errorf("got %v, want Croft to say that the image is gone", err)
	}
	if slices.ContainsFunc(s.ran, func(line string) bool { return strings.Contains(line, " stop films") }) {
		t.Errorf("a working app was stopped: %q", s.ran)
	}
}

// The app refuses a new port, so nothing changed. Croft still takes the way
// back, which can't work, and says that it left things half done.
func TestRefusedPort(t *testing.T) {
	const wrong = "asker/reaches@fetcher"
	step := engine.Step{Do: engine.Set, Container: "asker", ID: "1f", Setting: &engine.Setting{
		App: "Asker", Entry: "Fetcher", Read: "/clients", Each: ".", Save: "/clients/{id}", Which: "3", Field: "port", At: "port", From: "9", To: "80",
	}}
	app := &asker{entry: `{"id":3,"port":9}`, refuses: `{"message":"no"}`}
	server := httptest.NewServer(app)
	defer server.Close()
	plan, _ := change.For(broken(wrong, step))
	out, _ := carry(t, t.Context(), plan, change.Changer{Look: inTurn(report(broken(wrong, step))),
		Open: func(context.Context, string) (engine.Door, error) {
			return engine.Door{URL: server.URL, Header: "X-Key", Value: "own-key"}, nil
		}})
	if strings.Contains(out.Say, "couldn't put everything back") {
		t.Errorf("the setting never changed, but Croft says:\n%s", out.Say)
	}
}

// Someone corrects the port by hand just before Croft does. Croft rightly
// stops, but then "puts back" a value that it never changed.
func TestUndoesSomeoneElsesChange(t *testing.T) {
	const wrong = "asker/reaches@fetcher"
	step := engine.Step{Do: engine.Set, Container: "asker", ID: "1f", Setting: &engine.Setting{
		App: "Asker", Entry: "Fetcher", Read: "/clients", Each: ".", Save: "/clients/{id}", Which: "3", Field: "port", At: "port", From: "9", To: "80",
	}}
	entry := `[{"id":3,"port":80}]` // Already right.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			body, _ := io.ReadAll(r.Body)
			entry = "[" + string(body) + "]"
			return
		}
		_, _ = io.WriteString(w, entry)
	}))
	defer server.Close()
	plan, _ := change.For(broken(wrong, step))
	out, _ := carry(t, t.Context(), plan, change.Changer{Look: inTurn(report(broken(wrong, step)), report(ok(wrong))),
		Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil }})
	if entry != `[{"id":3,"port":80}]` {
		t.Errorf("Croft changed the right port back to the wrong one: %s. It says %q", entry, out.Say)
	}
}

// The plan promises to read a film before and after. If anything else is wrong
// or still starting, Croft skips the second read and doesn't mention it.
func TestFilmNotReadAfterwards(t *testing.T) {
	film := engine.Result{ID: "films/plays", Status: pack.Unknown, NeedsYes: true}
	reads := 0
	look := func(_ context.Context, read bool) (engine.Report, error) {
		if read {
			reads++
			return report(ok("films/plays")), nil
		}
		return report(film, broken("other/answers")), nil
	}
	s := &stack{}
	out, _ := carry(t, t.Context(), change.Update(updateOf(t.TempDir(), t.TempDir()), true), change.Changer{Look: look, Docker: s.docker})
	said := out.Say
	for _, r := range slices.Concat(out.Unsure, out.Worse) {
		said += " " + r.ID
	}
	if reads == 1 && !strings.Contains(said, "films/plays") {
		t.Errorf("a film played before. Croft didn't try it again, and says only %q (%s)", said, out.Result)
	}
}

// Compose writes its warnings first. Croft keeps 300 characters, so a person never sees the reason.
func TestReasonIsCutOff(t *testing.T) {
	dir := t.TempDir()
	const script = `#!/bin/sh
echo 'time="2026-12-22T05:00:00Z" level=warning msg="/home/someone/docker/media/docker-compose.yml: the attribute ` + "`version`" + ` is obsolete, it will be ignored, please remove it to avoid potential confusion"' >&2
echo ' Container films  Recreate
 Container films  Recreated
 Container films  Starting' >&2
echo 'Error response from daemon: Bind for 0.0.0.0:7878 failed: port is already allocated' >&2
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	_, err := change.CLI("/nonexistent/docker.sock")(t.Context(), "compose", "up")
	if err == nil || !strings.Contains(err.Error(), "already allocated") {
		t.Errorf("the reason is missing: %v", err)
	}
}

// Croft can't look into a copy that belongs to another user, so it asks Docker
// before it empties anything.
func TestCopyThatOnlyDockerCanSee(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can look into every folder")
	}
	kept := t.TempDir()
	if err := os.Chmod(kept, 0o300); err != nil { //nolint:gosec // It stands for another user's 0700.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(kept, 0o700) }) //nolint:gosec // So that it can be deleted.
	undo, err := change.TakeBack([]history.Entry{written(t, 1, 0, change.Update(updateOf(t.TempDir(), kept), false), history.Worked)}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, found := range map[string]string{"it is empty": "", "it has something in it": "/croft/films.db\n"} {
		t.Run(name, func(t *testing.T) {
			emptied := false
			out, _ := carry(t, t.Context(), undo, change.Changer{Look: inTurn(report(ok("films/answers"))), Docker: func(_ context.Context, args ...string) (string, error) {
				emptied = emptied || slices.Contains(args, "-delete")
				if slices.Contains(args, "-quit") {
					return found, nil
				}
				return "", nil
			}})
			if emptied != (found != "") || (out.Result == history.Worked) != (found != "") {
				t.Errorf("emptied: %v. Croft says %q (%s)", emptied, out.Say, out.Result)
			}
		})
	}
}
