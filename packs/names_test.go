package packs_test

import (
	"fmt"
	"net"
	"net/http"
	"slices"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// only answers a call to one of these names, and gives every other one status.
// Sources: ConfigureHostFilteringOptions.cs in Sonarr, check_hostname in SABnzbd.
func only(names []string, status int, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if !slices.Contains(names, host) {
			w.WriteHeader(status)
			return
		}
		next(w, r)
	}
}

// Sonarr, Radarr and Prowlarr can be told to answer only to some names. The
// address that Croft calls is rarely one of them.
func TestAllowedHosts(t *testing.T) {
	const wrongName = "Radarr doesn't answer to the name that Seerr uses."
	tests := []struct {
		name, calls string
		allowed     []string
		status      pack.Status
		say         string
	}{
		{"Seerr's name is on the list", "radarr", []string{"localhost", "radarr"}, pack.OK, "Seerr can reach Radarr."},
		{"Seerr's name isn't on the list", "radarr", []string{"localhost", "films.example.test"}, pack.Broken, wrongName},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rp := fake(t, "127.7.4.1", 0, false, only(tt.allowed, http.StatusBadRequest, answers("r", arr("Radarr", nil))))
			list := fmt.Sprintf(`[{"name":"Films","hostname":%q,"port":%d,"apiKey":"r"}]`, tt.calls, rp)
			sp := fake(t, "127.7.4.2", 0, false, answers("s", seerr(list)))
			w := world{ports: map[string]int{"radarr": rp, "seerr": sp}, boxes: []m{
				box("radarr", radarrImage, "media", "127.7.4.1", "RADARR__AUTH__APIKEY=r"), box("seerr", seerrImage, "media", "127.7.4.2", "API_KEY=s"),
			}}
			found := w.look(t)
			expect(t, found["radarr/answers"], pack.OK, "Radarr answers.")
			got := found["seerr/reaches-film-manager@radarr"]
			expect(t, got, tt.status, tt.say)
			if fix := "Add " + tt.calls + " to Allowed Hosts in Radarr's settings, under General. Then restart Radarr."; tt.status == pack.Broken && (got.Fix == nil || got.Fix.Say != fix) {
				t.Errorf("the advice is %+v, want %q", got.Fix, fix)
			}

			// A change goes through the same door.
			door, err := engine.Open(t.Context(), w.config(t), "radarr")
			if want := fmt.Sprintf("localhost:%d", rp); err != nil || door.Host != want {
				t.Errorf("Croft would call Radarr %q to change it (%v), want %q", door.Host, err, want)
			}
		})
	}
}

// SABnzbd accepts Croft's address, but not every name.
func TestSABnzbdWhitelist(t *testing.T) {
	for allowed, want := range map[string]pack.Status{"sab": pack.OK, "a1b2c3": pack.Broken} {
		sp := fake(t, "127.7.4.3", 0, false, only([]string{"127.7.4.3", allowed}, http.StatusForbidden, answers("", map[string]string{"/api": `{"version":"5.2.0"}`})))
		rp := fake(t, "127.7.4.4", 0, false, answers("r", arr("Radarr", client("sab", sp))))
		found := world{ports: map[string]int{"radarr": rp, "sabnzbd": sp}, boxes: []m{
			box("radarr", radarrImage, "media", "127.7.4.4", "RADARR__AUTH__APIKEY=r"), box("sab", sabImage, "media", "127.7.4.3"),
		}}.look(t)
		expect(t, found["sab/answers"], pack.OK, "SABnzbd answers.")
		expect(t, found["radarr/reaches-download-client@sab"], want, "")
	}
}
