package change_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/approval"
	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/change"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// Croft gives an app only the file that the pack names, and never in the place of
// one that is there. The rest of the stack works without it.
func TestFetch(t *testing.T) {
	const right = "an empty library"
	sum := sha256.Sum256([]byte(right))
	for _, tt := range []struct {
		name, there, sends string
		status             int
		// has is what the file holds afterwards.
		has, left string
	}{
		{name: "a new stack", sends: right, has: right},
		{name: "somebody's own", there: "their books", sends: right, has: "their books"},
		{name: "another file", sends: "something else", left: "it isn't the file that Croft knows"},
		{name: "it is gone", status: http.StatusNotFound, left: "the site answered with HTTP status 404"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			asked := 0
			site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				asked++
				if tt.status != 0 {
					w.WriteHeader(tt.status)
				}
				_, _ = w.Write([]byte(tt.sends))
			}))
			defer site.Close()
			dir := t.TempDir()
			path := filepath.Join(dir, "metadata.db")
			if tt.there != "" {
				if err := os.WriteFile(path, []byte(tt.there), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			plan := change.Build(change.Plan{Title: "Build a new stack.", Done: "Your apps are running.", Steps: []engine.Step{{Do: engine.WriteFile, Container: "croft-books", File: &engine.File{
				Path: path, What: "an empty library", From: site.URL + "/metadata.db", SHA256: hex.EncodeToString(sum[:]), UID: os.Getuid(), GID: os.Getgid(),
			}}}})
			file := filepath.Join(t.TempDir(), "password.json")
			approvaltest.Save(t, file, "a good one")
			yes, err := approval.Give(file, "a good one", plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			log, err := history.Open(t.Context(), t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = log.Close() }()
			out, err := change.Changer{
				Look: func(context.Context, bool) (engine.Report, error) { return engine.Report{}, nil },
				Web:  site.Client(), Tell: func(string) {}, Log: log, Settle: time.Second, Pause: time.Millisecond, Down: time.Hour,
			}.Apply(t.Context(), plan.ID, func(context.Context) (change.Plan, error) { return plan, nil }, yes)
			if err != nil || out.Result != history.Worked {
				t.Fatalf("got %+v, %v", out, err)
			}
			if left := strings.Join(out.Left, "\n"); (left == "") != (tt.left == "") || !strings.Contains(left, tt.left) {
				t.Errorf("Croft says %q, want %q", left, tt.left)
			}
			has, _ := os.ReadFile(path) //nolint:gosec // The test made this folder.
			if string(has) != tt.has {
				t.Errorf("the file holds %q, want %q", has, tt.has)
			}
			if (asked == 0) != (tt.there != "") {
				t.Errorf("Croft asked the site %d times", asked)
			}
		})
	}
}
