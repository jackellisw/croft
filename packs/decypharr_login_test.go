package packs_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
)

// Decypharr's page asks for a key, which nobody should have to look up in a file.
// The login goes next to the key, because the other apps use that.
func TestDecypharrTakesTheLogin(t *testing.T) {
	t.Parallel()
	const account, apps = "made-up-debrid-token", "radarr, sonarr, prowlarr, decypharr, jellyfin"
	for i, tt := range []struct {
		name, has, want string
		deaf            bool
		typed           bool
	}{
		{"a new one", "", ownerName, false, true},
		{"somebody made one", "alex", "alex", false, true},
		{"it keeps none", "", "", true, true},
		{"no login typed", "", "", false, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newFresh(t, 84+i)
			name, sent := tt.has, 0
			s.world.files["croft-decypharr"] = "decypharr-key"
			s.startAt(t, 84+i, 11, []pretendApp{{"decypharr", "ghcr.io/sirrobot01/decypharr", func(w http.ResponseWriter, r *http.Request, body m) {
				if r.Header.Get("Authorization") != "Bearer decypharr-key" {
					reply(w, 401, nil)
					return
				}
				switch r.Method + " " + r.URL.Path {
				case "GET /api/config":
					said := m{"debrids": []m{{"api_key": account}}, "api_token": "decypharr-key", "auth_token_only": name == ""} //nolint:gosec // They are made up.
					if name != "" {
						said["auth_username"] = name
					}
					reply(w, 200, said)
				case "POST /api/update-auth":
					if sent++; body["password"] != ownerPassword || body["confirm_password"] != ownerPassword || body["token_only"] != false {
						t.Error("Decypharr would have another login, or none")
					}
					if !tt.deaf {
						name = fmt.Sprint(body["username"])
					}
					reply(w, 200, m{"message": "Authentication settings updated successfully"})
				default:
					t.Errorf("Croft did %s %s in Decypharr", r.Method, r.URL.Path)
					reply(w, 404, nil)
				}
			}}})
			typed := map[string]string{"debrid-account.service": "torbox", "debrid-account.token": account}
			if tt.typed {
				typed["login.name"], typed["login.password"] = ownerName, ownerPassword
			}
			_, work := s.work(t, apps, typed, nil)
			for _, step := range work.Steps {
				if step.Do == engine.OpenUp && strings.Contains(fmt.Sprintf("%+v", step.Opening), "decypharr") {
					t.Error("Croft would open Decypharr to the network, and its files ask nobody for anything")
				}
			}
			if left := strings.Join(work.Finish, "\n"); strings.Contains(left, "asks for a key") == tt.typed {
				t.Errorf("left to do: %s", left)
			}
			for range 2 {
				out := s.carry(t, work, typed)
				if out.Result != history.Worked || (len(out.Left) > 0) != tt.deaf {
					t.Fatalf("got %+v", out)
				}
				if strings.Contains(fmt.Sprint(out, s.told), account) {
					t.Error("Croft shows the key of the debrid service")
				}
			}
			if name != tt.want || !tt.deaf && sent > 1 {
				t.Errorf("Decypharr has the login %q after %d calls", name, sent)
			}
		})
	}
}
