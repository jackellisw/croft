package packs_test

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/handoff"
	"github.com/jackellisw/croft/internal/hide"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// What the maker of a media server gives a person, and what the server makes of it.
const (
	goodCode   = "claim-abcdefgh_1234"
	serversKey = "made-up-key-of-the-server"
	atHome     = "http://192.168.1.20:32400"
)

// A plexStack is a new stack with Plex. It follows the pack's sources, and what the
// real apps answered on 23 December 2026. Nobody has run Croft against those.
type plexStack struct {
	*freshStack
	// owner is empty until somebody claims the server.
	owner    string
	prefs    map[string]string
	sections []m
	// The request manager: whose key it has, and which server.
	byKey, at string
	sees      []m
	dir       string
	yes       *approval.Approval
	stack     setup.Stack
	whole     change.Plan
	// apps are in the stack, with this quality, and login is what the person typed
	// for the first plan.
	apps, quality string
	login         func() map[string]string
	// home is a stack in a real folder, in which every app answers. See one_login_order_test.go.
	home *household
}

func newPlexStack(t *testing.T, n int) *plexStack {
	t.Helper()
	s := &plexStack{freshStack: emptyFresh(), prefs: map[string]string{"customConnections": "", "GenerateChapterThumbBehavior": "scheduled", "FriendlyName": ""}, dir: t.TempDir(), apps: plexApps, login: func() map[string]string { return map[string]string{} }}
	s.tokens = []string{serversKey} // The film and series managers ask with this one.
	s.start(t, n, []pretendApp{
		{"plex", "ghcr.io/linuxserver/plex", s.plex},
		{"seerr", "ghcr.io/seerr-team/seerr", s.requests},
		{"radarr", "ghcr.io/linuxserver/radarr", s.tells2("radarr")},
		{"sonarr", "ghcr.io/linuxserver/sonarr", s.tells2("sonarr")},
	})
	return s
}

// tells2 is a film or series manager that calls the key by another name for Plex.
func (s *plexStack) tells2(id string) func(http.ResponseWriter, *http.Request, m) {
	manager := s.manager(id)
	return func(w http.ResponseWriter, r *http.Request, body m) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "notification") {
			if s.owner == "" || field(body, "authToken") != serversKey || field(body, "host") != "plex" || field(body, "port") != "32400" {
				reply(w, 400, []m{{"errorMessage": "Unable to connect to Plex Server"}})
				return
			}
			body["fields"] = append(body["fields"].([]any), m{"name": "apiKey", "value": serversKey})
		}
		manager(w, r, body)
	}
}

func (s *plexStack) plex(w http.ResponseWriter, r *http.Request, _ m) {
	if r.Header.Get("Accept") != "application/json" {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><MediaContainer size="0"/>`))
		return
	}
	call := r.Method + " " + r.URL.Path
	if call == "GET /identity" {
		reply(w, 200, m{"MediaContainer": m{"claimed": s.owner != "", "machineIdentifier": "x"}})
		return
	}
	if token := r.Header.Get("X-Plex-Token"); s.owner != "" && token != serversKey && token != "token-of-"+s.owner {
		reply(w, 401, nil)
		return
	}
	q := r.URL.Query()
	switch call {
	case "POST /myplex/claim":
		if q.Get("token") != goodCode {
			reply(w, 400, nil)
			return
		}
		s.claimBy("sam")
		reply(w, 200, nil)
	case "GET /library/sections/all":
		if len(s.sections) == 0 {
			reply(w, 200, m{"MediaContainer": m{"size": 0}})
			return
		}
		reply(w, 200, m{"MediaContainer": m{"size": len(s.sections), "Directory": s.sections}})
	case "POST /library/sections":
		s.sections = append(s.sections, m{"key": strconv.Itoa(len(s.sections) + 1), "title": q.Get("name"), "type": map[string]string{"1": "movie", "2": "show"}[q.Get("type")], "Location": []m{{"path": q.Get("location")}}})
		reply(w, 201, nil)
	case "GET /:/prefs":
		var list []m
		for id, value := range s.prefs {
			list = append(list, m{"id": id, "value": value})
		}
		reply(w, 200, m{"MediaContainer": m{"Setting": list}})
	case "PUT /:/prefs":
		for name := range q {
			s.prefs[name] = q.Get(name)
		}
		reply(w, 200, nil)
	default:
		reply(w, 404, nil)
	}
}

func (s *plexStack) claimBy(who string) {
	s.owner = who
	s.world.files["croft-plex"] = serversKey
}

func (s *plexStack) requests(w http.ResponseWriter, r *http.Request, body m) {
	call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1")
	if call == "POST /auth/plex" {
		if body["authToken"] != serversKey {
			reply(w, 500, m{"message": "Unable to authenticate."})
			return
		}
		s.byKey, s.freshStack.owner = serversKey, "sam"
		reply(w, 200, m{"id": 1})
		return
	}
	library, isLibrary := strings.CutPrefix(call, "PUT /settings/plex/library/")
	if !isLibrary && !strings.Contains(call, "/settings/plex") {
		s.seerr(w, r, body)
		return
	}
	if r.Header.Get("X-Api-Key") != "seerr-key" || s.byKey == "" {
		reply(w, 403, nil)
		return
	}
	switch {
	case isLibrary:
		for _, l := range s.sees {
			if l["id"] == library {
				l["enabled"] = body["enabled"]
			}
		}
		reply(w, 200, m{})
	case call == "GET /settings/plex":
		reply(w, 200, m{"ip": s.at, "libraries": append([]m{}, s.sees...)})
	case call == "POST /settings/plex":
		s.at = fmt.Sprint(body["ip"], ":", body["port"])
		reply(w, 200, m{})
	case call == "POST /settings/plex/library/sync":
		for _, l := range s.sections {
			if !slices.ContainsFunc(s.sees, func(k m) bool { return k["id"] == l["key"] }) {
				s.sees = append(s.sees, m{"id": l["key"], "name": l["title"], "type": l["type"], "enabled": false})
			}
		}
		reply(w, 200, s.sees)
	default:
		reply(w, 404, nil)
	}
}

const plexApps = "seerr, sonarr, radarr, prowlarr, sabnzbd, plex"

// plan is the way to the stack. With signedIn, it is what comes after the sign-in.
func (s *plexStack) plan(t *testing.T, signedIn bool) change.Plan {
	t.Helper()
	stack, err := zurgStack(t, s.apps)
	if s.home != nil {
		stack, err = s.home.wants(t, s.apps)
	}
	if err != nil {
		t.Fatal(err)
	}
	stack = stack.Choosing(s.quality)
	if err := stack.Take(s.login(), nil); err != nil {
		t.Fatal(err)
	}
	stack.At([]string{"192.168.1.20"})
	now := setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return false }, Read: func(string) ([]byte, error) { return nil, nil }, Has: func(string) bool { return true }}
	var old *setup.Stack
	if signedIn {
		all, err := packs.All()
		if err != nil {
			t.Fatal(err)
		}
		stack, err = setup.Written([]byte(s.compose(t)), all)
		if err != nil {
			t.Fatal(err)
		}
		was := stack
		old, now.Unfinished = &was, true
		for _, name := range stack.Containers() {
			now.Containers[name] = true
		}
		stack.At([]string{"192.168.1.20"})
		stack.SignedIn()
	}
	work, err := stack.Work(old, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, left := range work.Finish {
		if strings.Contains(left, "Plex") || strings.Contains(left, "Seerr") {
			t.Errorf("Croft leaves this to the person: %q", left)
		}
	}
	s.stack = stack
	return change.Build(change.Plan{Title: work.Title, Done: work.Done, Steps: work.Steps})
}

func (s *plexStack) compose(t *testing.T) string {
	t.Helper()
	if s.home != nil {
		return s.home.compose(t)
	}
	for _, step := range s.whole.Steps {
		if step.File != nil && strings.HasSuffix(step.File.Path, "compose.yaml") {
			return step.File.Text
		}
	}
	t.Fatal("the plan has no Compose file")
	return ""
}

// carry does a plan. Docker is only pretend, and so are the apps that aren't there.
func (s *plexStack) carry(t *testing.T, plan change.Plan, yes *approval.Approval, typed map[string]string) change.Outcome {
	t.Helper()
	log, err := history.Open(t.Context(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	s.calls, s.told, s.points = nil, nil, nil
	out, err := change.Changer{
		Look:   func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
		Docker: func(_ context.Context, args ...string) (string, error) { return "", s.home.docker(t, args) },
		Open: func(ctx context.Context, container string) (engine.Door, error) {
			return engine.Open(ctx, s.look, container)
		},
		Keep:  func(container, key string) error { s.world.keys[container] = key; return nil },
		Ours:  func(container string) bool { return change.Claimed(s.history(t), container) },
		Ready: func(context.Context, string) (bool, error) { return true, nil }, Forget: func() { clear(typed) },
		Reach: func(p change.Point) { s.points = append(s.points, p) }, Tell: func(say string) { s.told = append(s.told, say) },
		Typed: typed, Log: log, Settle: 300 * time.Millisecond, Pause: time.Millisecond, Down: time.Hour, Longest: time.Minute, Between: time.Millisecond,
	}.Apply(t.Context(), plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
	if err != nil {
		t.Fatal(err)
	}
	s.quiet(t, s.dir, setup.Work{Steps: plan.Steps}, out)
	if len(typed) != 0 {
		t.Errorf("Croft still has %v", typed)
	}
	return out
}

func (s *plexStack) history(t *testing.T) []history.Entry {
	t.Helper()
	entries, _, err := history.Read(t.Context(), s.dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

// only leaves out the steps that a test can't do.
func (s *plexStack) only(plan change.Plan) change.Plan {
	if s.home != nil {
		return plan
	}
	plan.Steps = slices.DeleteFunc(slices.Clone(plan.Steps), func(step engine.Step) bool {
		return step.Claim == nil && (step.Entry == nil || !s.has(step.Container) || step.Entry.KeyOf != "" && !s.has(step.Entry.KeyOf))
	})
	return change.Build(change.Plan{Title: plan.Title, Done: plan.Done, Steps: plan.Steps})
}

// build sets the stack up to the point where it waits for the sign-in.
func (s *plexStack) build(t *testing.T) {
	t.Helper()
	s.whole = s.plan(t, false)
	plan := s.only(s.whole)
	file := filepath.Join(s.dir, "password.json")
	approvaltest.Save(t, file, "a good one")
	yes, err := approval.Give(file, "a good one", plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := s.carry(t, plan, yes, s.login())
	if out.Result != history.Unfinished || out.Broke || out.Rest[0].Claim == nil || !strings.Contains(out.Say, "until you sign in to Plex") {
		t.Fatalf("before the sign-in: %+v", out)
	}
	// History needs the whole plan, because the Compose file tells whose it is.
	s.whole, s.yes = change.Plan{ID: plan.ID, Steps: s.whole.Steps}, yes
}

// signIn goes on after the person signed in.
func (s *plexStack) signIn(t *testing.T, typed map[string]string) change.Outcome {
	t.Helper()
	part := s.only(s.plan(t, true))
	yes, ok := change.Rest(s.whole, part, s.yes)
	if !ok {
		t.Fatalf("the person didn't approve all of %+v", part.Steps)
	}
	return s.carry(t, part, yes, typed)
}

func (s *plexStack) ready(t *testing.T) {
	t.Helper()
	if len(s.sections) != 2 || s.sections[0]["Location"].([]m)[0]["path"] != "/data/library/films" || s.sections[1]["Location"].([]m)[0]["path"] != "/data/library/tv" {
		t.Errorf("Plex has the libraries %v", s.sections)
	}
	if s.prefs["customConnections"] != atHome || s.prefs["GenerateChapterThumbBehavior"] != "never" {
		t.Errorf("Plex has the settings %v", s.prefs)
	}
	if s.byKey != serversKey || s.at != "plex:32400" || !s.initialized || len(s.sees) != 2 || s.sees[0]["enabled"] != true || s.sees[1]["enabled"] != true {
		t.Errorf("Seerr goes to %s, is set up %t, and looks at %v", s.at, s.initialized, s.sees)
	}
	for _, id := range []string{"radarr", "sonarr"} {
		if len(s.managers[id]) != 1 || len(s.tells[id]) != 1 {
			t.Errorf("Seerr has %v, and %s tells %v", s.managers[id], id, s.tells[id])
		}
	}
}

func TestSignInToPlex(t *testing.T) {
	t.Parallel()
	s := newPlexStack(t, 201)
	s.build(t)
	if s.owner != "" || len(s.sections) != 0 || s.byKey != "" {
		t.Fatal("Croft didn't wait for the sign-in")
	}
	for _, call := range s.calls {
		if strings.HasPrefix(call, "plex ") && call != "plex GET /identity" {
			t.Errorf("Croft did %s before the sign-in", call)
		}
	}
	if out := s.signIn(t, map[string]string{engine.OwnerCode: goodCode}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("got %+v", out)
	}
	s.ready(t)
	parts := slices.Compact(s.stack.OwnerParts(s.plan(t, true).Steps))
	if want := []string{
		"Make the new Plex yours", "Add Films and Shows", "Connect Sonarr and Radarr to Plex", "Set up Seerr with Plex, Sonarr and Radarr", "Tell your TV where Plex is",
	}; !slices.Equal(parts, want) {
		t.Errorf("the page shows %q", parts)
	}

	// The same again finds everything there.
	if out := s.signIn(t, map[string]string{}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("the second time: %+v", out)
	}
	for _, call := range s.calls {
		if !strings.Contains(call, " GET ") && call != "seerr POST /api/v1/auth/plex" {
			t.Errorf("Croft did %s again", call)
		}
	}
}

func TestSignInToPlexGoesWrong(t *testing.T) {
	t.Parallel()
	code := func() map[string]string { return map[string]string{engine.OwnerCode: goodCode} }
	for i, tt := range []struct {
		name   string
		before func(s *plexStack)
		typed  map[string]string
		// left is what Croft says, and owner whose server it is then.
		left, owner string
	}{
		{"the code is too old", func(*plexStack) {}, map[string]string{engine.OwnerCode: "claim-too_old_1234"}, "It works for only 4 minutes", ""},
		{"somebody was faster", func(s *plexStack) { s.claimBy("alex") }, code(), "Plex belongs to somebody already, so Croft left it alone.", "alex"},
		{"it lets nobody in", func(s *plexStack) { s.answer["POST /myplex/claim"] = 401 }, code(), "Plex didn't let Croft in", ""},
		{"it can't reach its maker", func(s *plexStack) { s.answer["POST /myplex/claim"] = 500 }, code(), "It works for only 4 minutes", ""},
		{"it doesn't answer", func(s *plexStack) { s.answer["GET /identity"] = 503 }, code(), "Plex answered with HTTP status 503", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newPlexStack(t, 202+i)
			s.build(t)
			s.mu.Lock()
			tt.before(s)
			s.mu.Unlock()
			out := s.signIn(t, tt.typed)
			if out.Result != history.Unfinished || len(out.Left) != 1 || !strings.Contains(out.Left[0], tt.left) || out.Rest[0].Claim == nil {
				t.Fatalf("got %+v", out)
			}
			if tt.name == "the code is too old" && out.Left[0] != s.stack.App("plex").Run.Takes.Late {
				t.Errorf("the page can't tell that the code was too old: %q", out.Left)
			}
			s.handsOver(t, out)
			if s.owner != tt.owner || len(s.sections) != 0 || s.byKey != "" || s.prefs["customConnections"] != "" || len(s.tells["radarr"]) != 0 {
				t.Errorf("Croft went on without the sign-in: %+v", s.calls)
			}
			if s.owner != "" {
				return
			}
			// The next sign-in does all of it.
			s.mu.Lock()
			clear(s.answer)
			s.mu.Unlock()
			if out := s.signIn(t, code()); out.Result != history.Worked || len(out.Left) != 0 {
				t.Fatalf("the second time: %+v", out)
			}
			s.ready(t)
		})
	}
}

// handsOver fails if the text for a person's own agent has a secret of the sign-in in
// it, also when the server wrote that to its log.
func (s *plexStack) handsOver(t *testing.T, out change.Outcome) {
	t.Helper()
	const token = "xK3_mAdE-9uP2wQ7Lz5T" //nolint:gosec // It is made up.
	job := api.Job{Kind: api.KindOwner, Title: "Finish the setup", Unfinished: true, Say: out.Say, More: out.Left, Finish: engine.Instructions(out.Rest)}
	for _, step := range out.Rest {
		job.Steps = append(job.Steps, api.Step{Say: step.Say(), Command: step.Command(), State: api.Failed})
	}
	report := engine.Report{Apps: []engine.App{{Container: "croft-plex", Pack: "plex", Name: "Plex"}}}
	c, err := handoff.OfJob(job, &report, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.Hide = hide.New([]string{serversKey}, nil)
	c.Facts = &engine.Facts{Hide: c.Hide, Apps: []engine.Fact{{Container: "croft-plex", Image: "ghcr.io/linuxserver/plex", State: "running", Log: []string{
		"error: POST /myplex/claim?token=" + goodCode, "error: " + goodCode + " was refused", "error: signed in with " + token, "error: X-Plex-Token: " + token, "error: the key is " + serversKey,
	}}}}
	text := c.Text()
	for _, secret := range []string{goodCode, token, serversKey} {
		if strings.Contains(text, secret) {
			t.Errorf("the text for an agent has %s", secret)
		}
	}
	if !strings.Contains(text, out.Left[0]) || !strings.Contains(text, "was refused") {
		t.Errorf("the text doesn't say what went wrong:\n%s", text)
	}
}

// Whatever call fails, Croft says so, and the next try does the rest.
func TestPlexStepsGoWrong(t *testing.T) {
	t.Parallel()
	for i, call := range []string{
		"POST /library/sections", "PUT /:/prefs", "GET /:/prefs", "POST /api/v3/notification", "POST /api/v1/auth/plex", "POST /api/v1/settings/plex",
		"POST /api/v1/settings/initialize", "POST /api/v1/settings/plex/library/sync", "PUT /api/v1/settings/plex/library/1", "POST /api/v1/settings/radarr",
	} {
		t.Run(call, func(t *testing.T) {
			t.Parallel()
			s := newPlexStack(t, 210+i)
			s.build(t)
			s.mu.Lock()
			s.answer[call] = 500
			s.mu.Unlock()
			out := s.signIn(t, map[string]string{engine.OwnerCode: goodCode})
			if len(out.Left) == 0 {
				t.Fatalf("Croft didn't say that %s failed: %+v", call, out)
			}
			s.mu.Lock()
			clear(s.answer)
			s.mu.Unlock()
			again := map[string]string{}
			if call == "GET /:/prefs" {
				// Croft couldn't prove that the claim worked, so the person signs in again.
				again[engine.OwnerIsMe] = "yes"
			}
			if out := s.signIn(t, again); out.Result != history.Worked || len(out.Left) != 0 {
				t.Fatalf("the second time: %+v", out)
			}
			s.ready(t)
		})
	}
}

// Croft can stop at any moment. The server has its owner then, and nobody has to
// sign in again.
func TestPlexCutOff(t *testing.T) {
	t.Parallel()
	s := newPlexStack(t, 221)
	s.build(t)
	s.mu.Lock()
	s.claimBy("sam")
	s.mu.Unlock()
	// Croft stopped between the claim and its note. The person proves that it is theirs.
	if out := s.signIn(t, map[string]string{engine.OwnerIsMe: "yes"}); out.Result != history.Worked || len(out.Left) != 0 {
		t.Fatalf("got %+v", out)
	}
	s.ready(t)
}

// A plan can't pass for a part of another one.
func TestPlexPlanIsPartOfTheFirst(t *testing.T) {
	t.Parallel()
	s := newPlexStack(t, 222)
	s.build(t)
	part := s.plan(t, true)
	part.Steps = slices.Clone(part.Steps)
	other := *part.Steps[len(part.Steps)-1].Entry
	other.Query = map[string]string{"customConnections": "http://203.0.113.9:32400"}
	part.Steps[len(part.Steps)-1].Entry = &other
	if _, ok := change.Rest(s.whole, part, s.yes); ok {
		t.Error("Croft would tell the TV another address than the person approved")
	}
	if _, ok := change.Rest(s.whole, s.plan(t, true), nil); ok {
		if yes, _ := change.Rest(s.whole, s.plan(t, true), nil); yes.Use(part.ID) == nil {
			t.Error("Croft needs no yes at all")
		}
	}
}
