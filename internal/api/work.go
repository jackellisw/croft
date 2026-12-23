package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/jackellisw/croft/internal/approval"
)

// A Desk makes plans, and carries out the one that a person approves. This
// package can't change anything itself. See docs/decisions/0019-the-page-can-approve.md.
type Desk interface {
	// Plan says what Croft would do. It changes nothing.
	Plan(ctx context.Context, ask Ask) (Plan, error)
	// Updates lists the apps, and which of them have a newer image.
	Updates(ctx context.Context) ([]Update, error)
	// Choices lists what a new stack can be made of.
	Choices(ctx context.Context) (Choices, error)
	// Scope lists the stacks on this machine, and says which one Croft looks
	// after. Choose picks another.
	Scope(ctx context.Context) (Scope, error)
	Choose(ctx context.Context, name string) error
	// Approve checks the password and starts the plan with this ID. typed answers
	// the Wants of the plan.
	Approve(ctx context.Context, plan, password string, typed map[string]string) error
	// Job is the plan that is running, or the last one that ran. It is nil if
	// there was none since Croft started.
	Job() *Job
	// SetPassword sets the first password, or replaces the current one.
	SetPassword(ctx context.Context, current, next string) error
	// SaveKey keeps a key for the app in a container, if the app takes it.
	SaveKey(ctx context.Context, container, key string) error
}

// The kinds of plan that a person can ask for.
const (
	KindFix     = "fix"
	KindUpdate  = "update"
	KindUndo    = "undo"
	KindSetup   = "setup"
	KindRestart = "restart"
	KindRemove  = "remove"
	// KindPace changes how much of the server the apps use, and KindConnections
	// how many connections they open to a usenet provider.
	KindPace        = "pace"
	KindConnections = "connections"
	// KindSearch makes an app search for one item again.
	KindSearch = "search"
	// KindMove moves apps out of a container that holds several, and KindMoveBack
	// starts that one again.
	KindMove     = "move"
	KindMoveBack = "move-back"
	// KindTry sets up another media server next to the one that is there.
	// KindTryMain makes that one the main one, KindTryBack goes back to the first,
	// and KindTryStop takes it away again.
	KindTry     = "try"
	KindTryMain = "try-main"
	KindTryBack = "try-back"
	KindTryStop = "try-stop"
	// KindOwner does what waited for a person to sign in at an app's maker.
	KindOwner = "owner"
	// KindOpen opens the apps to the home network, with a login from Typed.
	KindOpen = "open"
)

// An Ask names the plan that a person wants to see.
type Ask struct {
	Kind string `json:"kind"`
	// Of is the problem to fix, the container to update, restart or remove, the
	// pace, the address of the usenet provider, the Search of a Journey, or the
	// app to try.
	Of string `json:"of"`
	// Connections is how many the person's plan with that provider allows.
	Connections int `json:"connections"`
	// Reads means that Croft may read part of a film to test playback.
	Reads bool `json:"reads"`
	// Now means that an app goes at once, even if it hasn't finished its downloads.
	Now bool `json:"now"`
	// Wipe means that the settings go too when a person stops trying an app.
	Wipe bool `json:"wipe"`
	// Setup is the stack to build.
	Setup *Wanted `json:"setup"`
	// Typed holds the sign-in for an update, or the login for KindOpen, by a name such as "login.password".
	// It must not get into a log, a plan or an answer.
	Typed map[string]string `json:"typed"`
}

// A Plan is what a person reads before the password.
type Plan struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Of   string `json:"of"`
	// Title is what Croft will do, and Why the reason.
	Title string `json:"title"`
	Why   string `json:"why"`
	Steps []Step `json:"steps"`
	// Stops names the containers that stop for a while.
	Stops []string `json:"stops"`
	Undo  string   `json:"undo"`
	// Back holds the commands that Croft may use to put things back.
	Back []string `json:"back"`
	// CanRead means that the test at the end can also read part of a film.
	CanRead bool `json:"can_read"`
	Reads   bool `json:"reads"`
	// CanFinish means that an app can finish its downloads before it is removed.
	// Finishes means that this plan lets it, so the app stays for now.
	CanFinish bool      `json:"can_finish"`
	Finishes  bool      `json:"finishes"`
	Expires   time.Time `json:"expires"`
	// Review is only for a new stack.
	Review *Review `json:"review,omitempty"`
	// Wants are what the person types together with the password.
	Wants []Want `json:"wants,omitempty"`
	// Granted means that the person approved all of it before, as part of a setup. It
	// needs no password then.
	Granted bool `json:"granted,omitempty"`
}

// A Want is a field that a person fills in to approve a plan. The answer goes
// straight to the apps, and in no plan, log or history.
type Want struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Note   string `json:"note,omitempty"`
	Secret bool   `json:"secret"`
	// Link is where the person gets it, if it isn't something to make up.
	Link string `json:"link,omitempty"`
}

// A Step is one line of a plan, or of a plan that runs.
type Step struct {
	Say     string `json:"say"`
	Command string `json:"command"`
	// Effect warns about the step, such as "Can't be undone".
	Effect string `json:"effect"`
	State  State  `json:"state"`
	// Part is the line that a person reads for this step and the ones around it
	// with the same Part. It is empty if the step is a line of its own.
	Part string `json:"part,omitempty"`
	// Waits marks a step that only waits for a new app. That can take hours.
	Waits bool `json:"waits,omitempty"`
}

// A State says how far a step is.
type State string

// The states of a step.
const (
	Todo   State = "todo"
	Now    State = "now"
	Done   State = "done"
	Failed State = "failed"
	// PutBack marks a step that took something back.
	PutBack State = "put back"
)

// A Job is a plan that runs or ran.
type Job struct {
	Plan    string    `json:"plan"`
	Kind    string    `json:"kind"`
	Of      string    `json:"of"`
	Title   string    `json:"title"`
	Started time.Time `json:"started"`
	Running bool      `json:"running"`
	// Waiting means that the apps of a new stack run, and that Croft waits for one
	// of them before it does the rest. Another plan can be approved, and ends that.
	Waiting bool `json:"waiting"`
	// Worked is true if the plan did what it was for.
	Worked bool `json:"worked"`
	// Unfinished means that the apps run, and that Finish has steps that Croft
	// didn't get to.
	Unfinished bool `json:"unfinished"`
	// CanUndo means that it worked, and that Croft can take it back.
	CanUndo bool   `json:"can_undo"`
	Steps   []Step `json:"steps"`
	// Say is one or two sentences about how it went, and More what else a person should know.
	Say  string   `json:"say"`
	More []string `json:"more"`
	// Finish lists what is left for the person to do in a new stack.
	Finish []string `json:"finish"`
}

// An Update says whether an app has a newer image.
type Update struct {
	Container string `json:"container"`
	App       string `json:"app"`
	Newer     bool   `json:"newer"`
	// From is the version that runs, and To the newer one. They are empty if nothing names them.
	From string `json:"from"`
	To   string `json:"to"`
	// Why says why Croft can't update it. It is empty if there is just nothing newer.
	Why string `json:"why"`
	// SignIn is what to type before Croft can look for a newer image, if that is
	// the reason. The answers go in Typed.
	SignIn *Account `json:"sign_in,omitempty"`
}

// A Refusal is a reason that the person has to read. Any other error is a fault.
type Refusal string

func (r Refusal) Error() string { return string(r) }

// ErrWrongPassword is the one refusal that the page shows next to the password.
var ErrWrongPassword = errors.New("wrong password")

// AboutPassword turns what internal/approval says about a password into an answer for the page.
func AboutPassword(err error) error {
	switch {
	case errors.Is(err, approval.ErrWrong):
		return ErrWrongPassword
	case errors.Is(err, approval.ErrTooOften):
		return Refusal("That was wrong too often. Wait half a minute, then try again.")
	}
	return err
}

// work adds the calls about changes.
func work(mux *http.ServeMux, desk Desk) {
	choices(mux, desk)
	scope(mux, desk)
	mux.HandleFunc("POST /api/plan", func(w http.ResponseWriter, r *http.Request) {
		var ask Ask
		if read(w, r, &ask) {
			plan, err := desk.Plan(r.Context(), ask)
			answer(w, plan, err)
		}
	})
	mux.HandleFunc("POST /api/updates", func(w http.ResponseWriter, r *http.Request) {
		list, err := desk.Updates(r.Context())
		answer(w, list, err)
	})
	mux.HandleFunc("POST /api/approve", func(w http.ResponseWriter, r *http.Request) {
		var yes struct {
			Plan, Password string
			Typed          map[string]string
		}
		if read(w, r, &yes) {
			err := desk.Approve(r.Context(), yes.Plan, yes.Password, yes.Typed)
			answer(w, desk.Job(), err)
		}
	})
	mux.HandleFunc("POST /api/password", func(w http.ResponseWriter, r *http.Request) {
		var change struct{ Current, Next string }
		if read(w, r, &change) {
			answer(w, nil, desk.SetPassword(r.Context(), change.Current, change.Next))
		}
	})
	mux.HandleFunc("POST /api/key", func(w http.ResponseWriter, r *http.Request) {
		var given struct{ App, Key string }
		if read(w, r, &given) {
			answer(w, nil, desk.SaveKey(r.Context(), given.App, given.Key))
		}
	})
	mux.HandleFunc("GET /api/job", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, http.StatusOK, desk.Job())
	})
}

func read(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(into); err != nil {
		reply(w, http.StatusBadRequest, map[string]string{"error": "Croft didn't understand the request."})
		return false
	}
	return true
}

func answer(w http.ResponseWriter, body any, err error) {
	var no Refusal
	switch {
	case err == nil:
		reply(w, http.StatusOK, body)
	case errors.Is(err, ErrWrongPassword):
		reply(w, http.StatusForbidden, map[string]string{"error": "That isn't the Croft password. Nothing has changed."})
	case errors.As(err, &no):
		reply(w, http.StatusConflict, map[string]string{"error": string(no)})
	default:
		log.Print("croft couldn't answer: ", err)
		reply(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
	}
}
