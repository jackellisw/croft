package desk_test

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/history"
)

// A step that didn't work isn't done, and the person hears what to do about it,
// both during the wait and at the end.
func TestAMissedStep(t *testing.T) {
	const first, second = "Open Player to make your account.", "Open Asker."
	synctest.Test(t, func(t *testing.T) {
		r, _, loaded := slowRoom(t)
		waits := r.goes
		r.goes = func(ctx context.Context, reach func(change.Point)) (change.Outcome, error) {
			reach(change.Point{Stage: change.Doing, Step: 0})
			reach(change.Point{Stage: change.Doing, Step: 0, Say: first, Missed: true})
			reach(change.Point{Stage: change.Checking, Soon: true})
			reach(change.Point{Stage: change.Waiting, Step: 1})
			select {
			case <-ctx.Done():
				return waits(ctx, reach)
			case <-loaded:
			}
			reach(change.Point{Stage: change.Doing, Step: 2})
			reach(change.Point{Stage: change.Doing, Step: 2, Say: second, Missed: true})
			reach(change.Point{Stage: change.Checking})
			return change.Outcome{Result: history.Worked, Say: "Your apps are running.", Left: []string{"Player has another login already."}}, nil
		}
		r.setUp(t)
		synctest.Wait()
		if job := r.Job(); job.Steps[0].State != "todo" || job.Steps[1].State != "done" || !slices.Equal(job.Finish, []string{first, "Make an account."}) {
			t.Errorf("while Croft waits, the job is %+v", job)
		}
		close(loaded)
		r.Wait()
		job := r.Job()
		if !job.Worked || !slices.Equal(job.Finish, []string{first, second, "Make an account."}) || !slices.Equal(job.More, []string{"Player has another login already."}) {
			t.Errorf("at the end, the job is %+v", job)
		}
		if got := states(job); len(got) != 5 || got[0][:4] != "todo" || got[2][:4] != "done" || got[3][:4] != "todo" || got[4][:4] != "done" {
			t.Errorf("the steps are %q", got)
		}

		// The next job starts without any of it.
		r.goes = func(context.Context, func(change.Point)) (change.Outcome, error) {
			return change.Outcome{Result: history.Worked, Say: "Fixed."}, nil
		}
		if err := r.Approve(t.Context(), r.ask(t).ID, password, nil); err != nil {
			t.Fatal(err)
		}
		r.Wait()
		if job := r.Job(); len(job.Finish) != 0 {
			t.Errorf("the next job leaves %q", job.Finish)
		}
	})
}
