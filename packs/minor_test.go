package packs_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

// Only a note that a pack names is a small thing. One that Croft doesn't know can
// matter, such as a search site whose paid time runs out, so it has to be on Home.
func TestOnlyNamedNotesAreMinor(t *testing.T) {
	for id, name := range map[string]string{"radarr": "Radarr", "sonarr": "Sonarr", "prowlarr": "Prowlarr"} {
		for source, minor := range map[string]bool{"UpdateCheck": true, "AllowedHostsCheck": true, "IndexerVIPCheck": false, "BrandNewCheck": false} {
			t.Run(id+"/"+source, func(t *testing.T) {
				health, _ := json.Marshal([]m{{"source": source, "type": "warning", "message": "Something to know"}})
				replies := map[string]string{}
				for _, version := range []string{"/api/v1", "/api/v3"} {
					replies[version+"/system/status"] = `{"appName":"` + name + `"}`
					replies[version+"/health"] = string(health)
					replies[version+"/indexer"] = "[" + strings.Replace(goodIndexer, "{", `{"enable":true,`, 1) + "]"
					for _, path := range []string{"/applications", "/indexerproxy", "/rootfolder", "/downloadclient"} {
						replies[version+path] = "[]"
					}
				}
				var found []engine.Result
				for _, r := range check(t, id, replies) {
					if slices.Contains(r.Notes, "Something to know") {
						found = append(found, r)
					}
				}
				if len(found) != 1 || found[0].Minor != minor {
					t.Errorf("got %+v, want it once with minor %v", found, minor)
				}
			})
		}
	}
}
