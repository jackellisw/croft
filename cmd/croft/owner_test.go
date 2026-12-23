package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/owner"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// An ownedHome is a machine with a stack that waits for somebody to sign in, and a
// pretend maker of the app that it waits for.
type ownedHome struct {
	owners
	app    pack.Pack
	state  string
	signed bool

	mu           sync.Mutex
	calls, hosts []string
	// is and not answer the call that shows whether somebody has it.
	owned bool
}

func ownedAt(t *testing.T) *ownedHome {
	t.Helper()
	h := &ownedHome{state: home(t)}
	known, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	h.app = known[slices.IndexFunc(known, pack.Pack.HasOwner)]
	h.keysFile = filepath.Join(t.TempDir(), "keys.json")
	if err := os.WriteFile(h.keysFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := t.TempDir() + "/media"
	stack, err := setup.Read(fmt.Appendf(nil, "format: 1\nfolder: %s\nuser: \"%d:%d\"\ntimezone: Etc/UTC\napps: [%s]\n", folder, os.Getuid(), os.Getgid(), h.app.ID), known)
	if err != nil {
		t.Fatal(err)
	}
	stack.At(atHome())
	work, err := stack.Work(nil, setup.Now{Containers: map[string]bool{}, Used: func(string) bool { return false }})
	if err != nil {
		t.Fatal(err)
	}
	plan := change.Build(change.Plan{Title: work.Title, Steps: work.Steps})
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, step := range plan.Steps {
		if step.File != nil {
			if err := os.WriteFile(step.File.Path, []byte(step.File.Text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	server := httptest.NewServer(http.HandlerFunc(h.serveApp))
	t.Cleanup(server.Close)
	onMachine(t, there{name: stack.Container(h.app), image: h.app.Run.Image, project: setup.Project, folder: folder, running: true, port: server.Listener.Addr().(*net.TCPAddr).Port, inside: h.app.Run.Ports[h.app.API.Port]})
	h.wrote(t, plan, 0)

	maker := httptest.NewTLSServer(http.HandlerFunc(h.serveMaker))
	t.Cleanup(maker.Close)
	h.visits = &owner.Desk{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // The pretend maker made its own certificate.
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			h.mu.Lock()
			h.hosts = append(h.hosts, address)
			h.mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, maker.Listener.Addr().String())
		},
	}}
	return h
}

// wrote puts a plan into the history that stopped after so many of its steps.
func (h *ownedHome) wrote(t *testing.T, plan change.Plan, done int) {
	t.Helper()
	dir, err := stateDir()
	if err != nil {
		t.Fatal(err)
	}
	log, err := history.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	id, err := log.Begin(t.Context(), plan.Title, plan)
	if err != nil {
		t.Fatal(err)
	}
	if done > 0 {
		if err := log.Did(t.Context(), id, done); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.End(t.Context(), id, history.Unfinished, "Your apps are running."); err != nil {
		t.Fatal(err)
	}
}

func (h *ownedHome) serveApp(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, r.Method+" "+r.URL.Path)
	if r.URL.Path == h.app.Calls[h.app.Run.Owner.List].Get {
		_, _ = fmt.Fprintf(w, `{"MediaContainer": {"claimed": %t}}`, h.owned)
		return
	}
	w.WriteHeader(http.StatusUnauthorized)
}

func (h *ownedHome) serveMaker(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	how := h.app.Run.Owner
	at := "https://" + r.Host + r.URL.Path
	switch {
	case at == how.Ask.Post:
		_, _ = io.WriteString(w, `{"id": 77, "code": "a-pin"}`)
	case at == strings.ReplaceAll(how.Look.Get, "{id}", "77") && !h.signed:
		_, _ = io.WriteString(w, `{"authToken": null}`)
	case at == strings.ReplaceAll(how.Look.Get, "{id}", "77"):
		_, _ = io.WriteString(w, `{"authToken": "a-token-of-sam"}`)
	case at == how.Trade.Get && r.Header.Get(how.Trade.Header) == "a-token-of-sam":
		_, _ = io.WriteString(w, `{"token": "claim-abcdefgh_1234"}`)
	default:
		w.WriteHeader(http.StatusTeapot)
	}
}

func (h *ownedHome) set(change func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	change()
}

func TestSignInFromThePage(t *testing.T) {
	h := ownedAt(t)
	found, err := h.Owner(t.Context())
	if err != nil || found == nil {
		t.Fatalf("got %v, %v", found, err)
	}
	if found.Name != h.app.Name || found.Signed || found.Button == "" || found.Code.Link == "" || len(found.Parts) < 2 || !strings.HasPrefix(found.Parts[0], "Make the new ") {
		t.Errorf("the page shows %+v", found)
	}
	if len(h.hosts) != 0 {
		t.Errorf("Croft called %q before anybody signs in", h.hosts)
	}

	visit, err := h.OpenOwner(t.Context())
	if err != nil || visit.State != "waiting" || !strings.HasPrefix(visit.Page, "https://") || !strings.Contains(visit.Page, "a-pin") {
		t.Fatalf("got %+v, %v", visit, err)
	}
	work, err := planOwner(t.Context(), h.keysFile, h.visits)
	if err != nil {
		t.Fatal(err)
	}
	if work.Plan.Steps[0].Do != engine.ClaimApp || len(work.Parts) != len(work.Plan.Steps) {
		t.Errorf("the plan is %+v", work.Plan)
	}
	for _, typed := range []map[string]string{nil, {"visit": visit.Visit}, {"visit": "another"}, {engine.OwnerCode: "something"}} {
		if got, err := work.Answers(typed); err == nil {
			t.Errorf("with %v, Croft has %v", typed, got)
		}
	}
	h.set(func() { h.signed = true })
	if visit, err = h.AskOwner(t.Context(), visit.Visit); err != nil || visit.State != "done" {
		t.Fatalf("got %+v, %v", visit, err)
	}
	got, err := work.Answers(map[string]string{"visit": visit.Visit})
	if err != nil || got[engine.OwnerCode] != "claim-abcdefgh_1234" {
		t.Errorf("got %v, %v", got, err)
	}
	work.Drop()
	if got, err := work.Answers(map[string]string{"visit": visit.Visit}); err == nil {
		t.Errorf("Croft still has %v", got)
	}
	if got, err := work.Answers(map[string]string{engine.OwnerCode: " claim-abcdefgh_1234\n"}); err != nil || got[engine.OwnerCode] != "claim-abcdefgh_1234" {
		t.Errorf("with a copied code: %v, %v", got, err)
	}
	for _, call := range h.calls {
		if !strings.HasPrefix(call, "GET ") {
			t.Errorf("Croft did %s without a yes", call)
		}
	}
}

func TestSignInToSomebodyElsesApp(t *testing.T) {
	h := ownedAt(t)
	h.owned, h.signed = true, true
	visit, err := h.OpenOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if visit, err = h.AskOwner(t.Context(), visit.Visit); err != nil || visit.State != "other" {
		t.Errorf("got %+v, %v", visit, err)
	}
}

// After a crash, the person needn't sign in again if the app is theirs already.
func TestSignedInBefore(t *testing.T) {
	h := ownedAt(t)
	work, err := planOwner(t.Context(), h.keysFile, h.visits)
	if err != nil {
		t.Fatal(err)
	}
	h.wrote(t, work.Plan, 1)
	found, err := h.Owner(t.Context())
	if err != nil || found == nil || !found.Signed {
		t.Fatalf("got %+v, %v", found, err)
	}
	if work, err = planOwner(t.Context(), h.keysFile, h.visits); err != nil {
		t.Fatal(err)
	}
	if got, err := work.Answers(nil); err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestNobodyHasToSignIn(t *testing.T) {
	home(t)
	onMachine(t)
	o := owners{visits: &owner.Desk{}}
	if found, err := o.Owner(t.Context()); found != nil || err != nil {
		t.Errorf("got %+v, %v", found, err)
	}
	if _, err := o.OpenOwner(t.Context()); !errors.Is(err, nobodyWaits) {
		t.Errorf("got %v", err)
	}
	if list, err := o.Connected(t.Context()); err != nil || len(list) != 0 {
		t.Errorf("got %v, %v", list, err)
	}
	if _, err := planOwner(t.Context(), "", o.visits); !errors.Is(err, nobodyWaits) {
		t.Errorf("got %v", err)
	}
	var _ api.Owners = o
}
