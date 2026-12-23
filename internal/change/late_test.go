package change_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

// A slow stack has a fountain that needs long to load, and a keeper that gets a
// folder in its mount. Then the finder's scout is switched on.
type slow struct {
	folder string
	// looks counts the questions to the apps, and ready answers them.
	looks int
	ready func(look int) (bool, error)
	// ran is what Docker did, and noMount makes the folder fail.
	ran     []string
	noMount bool
	keeper  *newcomer
	finder  *newcomer
	points  []change.Point
	forgot  int
	// log is what the runner writes to, and dir its folder.
	log   *history.Log
	dir   string
	limit time.Duration
	// during is called while Croft makes the folder.
	during func()
}

func newSlow(t *testing.T) *slow {
	t.Helper()
	s := &slow{
		folder: filepath.Join(t.TempDir(), "media"), dir: t.TempDir(), limit: time.Minute, ready: func(int) (bool, error) { return true, nil },
		keeper: &newcomer{}, finder: &newcomer{entries: []map[string]any{{"id": 7, "host": "scout", "on": false}}},
	}
	var err error
	if s.log, err = history.Open(t.Context(), s.dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.log.Close() })
	return s
}

func lateSteps() []engine.Step {
	wait := func(container, app, until string) engine.Step {
		return engine.Step{Do: engine.WaitFor, Container: container, Wait: &engine.Wait{App: app, Until: until, Call: "/ready"}}
	}
	return []engine.Step{
		wait("fountain", "Fountain", "load its library"),
		{Do: engine.MakeInMount, Container: "keeper", Image: "keeper:1", InMount: &engine.MountFolder{App: "Fountain", In: "/srv/media/data/streams", Path: "fountain/films", UID: 1, GID: 1}},
		{Do: engine.Add, Container: "keeper", Entry: &engine.Entry{
			App: "Keeper", What: "its library folder", Post: "/clients", Body: json.RawMessage(`{"path":"/data/streams/fountain/films"}`), List: "/clients", Each: ".", Same: []pack.Test{{At: "path", Is: "/data/streams/fountain/films"}},
		}},
		wait("scout", "Scout", "fill its list"),
		{Do: engine.SwitchOn, Container: "finder", Entry: &engine.Entry{App: "Finder", What: "Scout", List: "/clients", Each: ".", Put: "/clients/{id}", On: "on", Same: []pack.Test{{At: "host", Is: "scout"}}}},
	}
}

// plan builds the stack and then does the late steps.
func (s *slow) plan() change.Plan {
	steps, back := newStack(s.folder)
	return change.Build(change.Plan{
		Title: "Build a new stack.", Steps: append(steps[:4:4], lateSteps()...), Back: []engine.Return{{Step: back, From: 4}},
		Undo: "Everything stays.", Done: "Your apps are running.", Undone: "The apps are gone.",
	})
}

func (s *slow) run(t *testing.T, ctx context.Context, plan change.Plan) (change.Outcome, history.Entry) { //nolint:revive // The test comes first.
	t.Helper()
	open := map[string]string{}
	for name, app := range map[string]*newcomer{"keeper": s.keeper, "finder": s.finder} {
		server := httptest.NewServer(app)
		t.Cleanup(server.Close)
		open[name] = server.URL
	}
	password := filepath.Join(t.TempDir(), "password.json")
	approvaltest.Save(t, password, "a good one")
	yes, err := approval.Give(password, "a good one", plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	out, err := change.Changer{
		Look: inTurn(report()), Log: s.log, Tell: func(string) {}, Reach: func(p change.Point) { s.points = append(s.points, p) },
		Open: func(_ context.Context, container string) (engine.Door, error) {
			return engine.Door{URL: open[container]}, nil
		},
		Docker: func(_ context.Context, args ...string) (string, error) {
			line := strings.Join(args, " ")
			s.ran = append(s.ran, line)
			if s.during != nil && strings.Contains(line, "mkdir") {
				s.during()
			}
			if s.noMount && strings.Contains(line, "mkdir") {
				return "", errors.New(`docker said "nothing is mounted there"`)
			}
			return "", nil
		},
		Ready:  func(context.Context, string) (bool, error) { s.looks++; return s.ready(s.looks) },
		Forget: func() { s.forgot++ },
		Settle: 50 * time.Millisecond, Pause: time.Millisecond, Down: time.Hour, Longest: s.limit, Between: time.Millisecond,
	}.Apply(ctx, plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := s.log.Entries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return out, entries[len(entries)-1]
}

// down reports whether Croft took the stack away.
func (s *slow) down() bool {
	return slices.ContainsFunc(s.ran, func(line string) bool { return strings.HasSuffix(line, " down") })
}

func (s *slow) made() int {
	n := 0
	for _, line := range s.ran {
		if strings.Contains(line, "mkdir") {
			n++
		}
	}
	return n
}

func TestWaitThenWork(t *testing.T) {
	s := newSlow(t)
	s.ready = func(look int) (bool, error) {
		entries, err := s.log.Entries(t.Context())
		// If Croft were cut off now, nobody may read that all is done.
		if err != nil || entries[0].Result != history.Unfinished || entries[0].Say != "Your apps are running. The last steps wait for Fountain." || s.forgot != 1 {
			t.Errorf("while Croft waits, it says %+v, and forgot %d times: %v", entries, s.forgot, err)
		}
		if look < 4 && (s.made() > 0 || len(s.keeper.entries) > 0) {
			t.Error("Croft did a step before the app was ready")
		}
		if look == 2 {
			return false, errors.New("docker is busy")
		}
		return look >= 4, nil
	}
	out, entry := s.run(t, t.Context(), s.plan())
	if out.Result != history.Worked || out.Say != "Your apps are running." || len(out.Rest) != 0 {
		t.Errorf("got %+v", out)
	}
	if s.looks != 5 || s.made() != 1 || len(s.keeper.entries) != 1 || s.finder.entries[0]["on"] != true || s.finder.puts != 1 {
		t.Errorf("after %d looks, Croft made %d folders, the keeper has %v and the finder %v", s.looks, s.made(), s.keeper.entries, s.finder.entries)
	}
	if entry.Result != history.Worked || entry.Step != 9 || entry.Finished.IsZero() {
		t.Errorf("wrote down %+v", entry)
	}
	want := []change.Point{
		{Stage: change.Doing, Step: 0}, {Stage: change.Doing, Step: 1}, {Stage: change.Doing, Step: 2}, {Stage: change.Doing, Step: 3}, {Stage: change.Checking, Soon: true},
		{Stage: change.Waiting, Step: 4}, {Stage: change.Doing, Step: 5}, {Stage: change.Doing, Step: 6}, {Stage: change.Waiting, Step: 7}, {Stage: change.Doing, Step: 8}, {Stage: change.Checking},
	}
	if !slices.Equal(s.points, want) {
		t.Errorf("Croft reached %+v", s.points)
	}
}

// Whatever ends the wait, the apps keep running, and the rest is still to be done.
func TestTheRestIsLeft(t *testing.T) {
	never := func(int) (bool, error) { return false, nil }
	for name, tt := range map[string]struct {
		spoil func(s *slow, cancel context.CancelCauseFunc)
		says  string
		step  int
		broke bool
	}{
		"it takes too long": {func(s *slow, _ context.CancelCauseFunc) { s.ready, s.limit = never, 20*time.Millisecond }, "Your apps are running. Fountain wasn't ready after 20ms.", 4, false},
		"another plan": {func(s *slow, cancel context.CancelCauseFunc) {
			s.ready = func(look int) (bool, error) {
				if look == 3 {
					cancel(change.ErrAnother)
				}
				return false, nil
			}
		}, "Your apps are running. Croft stopped waiting, because you approved something else.", 4, false},
		"another plan just as it is ready": {func(s *slow, cancel context.CancelCauseFunc) {
			s.ready = func(int) (bool, error) { cancel(change.ErrAnother); return true, nil }
		}, "Your apps are running. Croft stopped waiting, because you approved something else.", 4, false},
		"a person stops Croft during a late step": {func(s *slow, cancel context.CancelCauseFunc) { s.during = func() { cancel(nil) } },
			"Your apps are running. You stopped Croft before the last steps.", 6, false},
		"a person stops Croft": {func(s *slow, cancel context.CancelCauseFunc) {
			s.ready = func(int) (bool, error) { cancel(nil); return false, ctxDone }
		}, "Your apps are running. You stopped Croft before the last steps.", 4, false},
		"the mount isn't there": {func(s *slow, _ context.CancelCauseFunc) { s.noMount = true },
			`Your apps are running. Step 6 of 9 didn't work. docker said "nothing is mounted there".`, 5, true},
		"the app refuses the folder": {func(s *slow, _ context.CancelCauseFunc) { s.keeper.refuse = true },
			`Your apps are running. Step 7 of 9 didn't work. Keeper didn't accept it, and answered with HTTP status 400 and "fetcher-key is no good".`, 6, true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSlow(t)
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			tt.spoil(s, cancel)
			plan := s.plan()
			out, entry := s.run(t, ctx, plan)
			if out.Result != history.Unfinished || out.Say != tt.says || out.Broke != tt.broke || len(out.Rest) != len(plan.Steps)-tt.step {
				t.Errorf("got %s, %q, broke %t, and %d steps are left", out.Result, out.Say, out.Broke, len(out.Rest))
			}
			if entry.Result != history.Unfinished || entry.Say != out.Say || entry.Step != tt.step {
				t.Errorf("wrote down %+v", entry)
			}
			if s.down() {
				t.Error("Croft took the stack away")
			}
			// The whole stack still goes with one undo.
			undo, err := change.TakeBack([]history.Entry{entry}, time.Now())
			if err != nil || len(undo.Steps) != 1 || undo.Steps[0].Do != engine.ComposeDown {
				t.Errorf("undo would do %+v, %v", undo.Steps, err)
			}
			if !change.Unfinished([]history.Entry{entry}, s.folder+"/compose.yaml") || change.Unfinished([]history.Entry{entry}, "/srv/other/compose.yaml") {
				t.Error("the next setup doesn't know that this one isn't done")
			}
		})
	}
}

var ctxDone = context.Canceled

// While Croft waits in one place, a person can use it in another.
func TestAnotherCroftDuringTheWait(t *testing.T) {
	for name, during := range map[string]func(t *testing.T, other *history.Log){
		"it is done":    func(t *testing.T, other *history.Log) { t.Helper(); _ = other.Close() },
		"it is at work": func(*testing.T, *history.Log) {},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSlow(t)
			s.ready = func(look int) (bool, error) {
				if look == 2 {
					other, err := history.Open(t.Context(), s.dir)
					if err != nil {
						t.Fatalf("another Croft can't change anything: %v", err)
					}
					t.Cleanup(func() { _ = other.Close() })
					if _, err := other.Begin(t.Context(), "Take it back.", change.Plan{Undoes: 1, New: true}); err != nil {
						t.Fatal(err)
					}
					during(t, other)
				}
				return look >= 2, nil
			}
			out, _ := s.run(t, t.Context(), s.plan())
			if out.Result != history.Unfinished || s.made() > 0 || !strings.Contains(out.Say, "you approved something else") {
				t.Errorf("got %+v, and made %d folders", out, s.made())
			}
		})
	}
}

// Someone who only reads the history has it for a moment. That approves nothing.
func TestReadingDuringTheWait(t *testing.T) {
	s := newSlow(t)
	var reader *history.Log
	s.ready = func(look int) (bool, error) {
		var err error
		switch look {
		case 1:
			if reader, err = history.Open(t.Context(), s.dir); err != nil {
				t.Fatal(err)
			}
		case 2:
			if err = reader.Close(); err != nil {
				t.Fatal(err)
			}
		}
		return true, nil
	}
	if out, _ := s.run(t, t.Context(), s.plan()); out.Result != history.Worked || s.made() != 1 {
		t.Errorf("got %+v, and made %d folders", out, s.made())
	}
}

// An app can search before it saves the entry, so a second try is a second search.
func TestSwitchOnTriesOnce(t *testing.T) {
	s := newSlow(t)
	puts := 0
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut {
			puts++
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.finder.ServeHTTP(w, r)
	})
	server := httptest.NewServer(app)
	t.Cleanup(server.Close)
	plan := change.Build(change.Plan{Title: "Finish it.", Done: "Your apps are running.", Steps: lateSteps()[3:]})
	out, entries := carry(t, t.Context(), plan, change.Changer{
		Look: inTurn(report()), Ready: func(context.Context, string) (bool, error) { return true, nil }, Longest: time.Minute, Between: time.Millisecond,
		Open: func(context.Context, string) (engine.Door, error) { return engine.Door{URL: server.URL}, nil },
	})
	if puts != 1 || !out.Broke || len(out.Rest) != 1 || out.Say != "Your apps are running. Step 2 of 2 didn't work. Finder didn't accept it, and answered with HTTP status 400." {
		t.Errorf("after %d tries: %+v", puts, out)
	}
	// It went on with an earlier setup, and only that one can be undone.
	if change.Unfinished(entries, "/srv/media/compose.yaml") {
		t.Error("nothing says which stack this was")
	}
}

// Going on with a setup leaves one change to undo, and not two.
func TestUndoAfterGoingOn(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(folder+"/compose.yaml", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &slow{folder: folder}
	first, rest := s.plan(), change.Build(change.Plan{Title: "Finish it.", Steps: lateSteps()})
	entries := []history.Entry{written(t, 2, 0, rest, history.Unfinished), written(t, 1, 0, first, history.Unfinished)}
	if !change.Unfinished(entries, folder+"/compose.yaml") {
		t.Error("the setup isn't done")
	}
	entries[0].Result = history.Worked
	if change.Unfinished(entries, folder+"/compose.yaml") {
		t.Error("the setup is done")
	}
	undo, err := change.TakeBack(entries, time.Now())
	if err != nil || undo.Undoes != 1 || len(undo.Steps) != 1 {
		t.Errorf("undo would do %+v, %v", undo, err)
	}
	if change.Unfinished(append([]history.Entry{written(t, 3, 1, undo, history.Worked)}, entries...), folder+"/compose.yaml") {
		t.Error("the stack is gone")
	}
}
