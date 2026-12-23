package packs_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

const whisparrImage = "ghcr.io/hotio/whisparr:v2"

func whisparr(over map[string]string) map[string]string {
	a := map[string]string{
		"/api/v3/system/status": `{"appName":"Whisparr","version":"2.3.0.455"}`, "/api/v3/health": "[]",
		"/api/v3/rootfolder":     `[{"id":1,"path":"/data/library/adult","accessible":true}]`,
		"/api/v3/downloadclient": whisparrClient("sabnzbd", 1, true),
		"/api/v3/indexer":        `[{"id":1,"name":"Good","enableRss":true,"implementation":"Other"}]`,
	}
	maps.Copy(a, over)
	return a
}

func whisparrSays(source, severity, message string) map[string]string {
	return map[string]string{"/api/v3/health": fmt.Sprintf(`[{"source":%q,"type":%q,"message":%q}]`, source, severity, message)}
}

func whisparrClient(host string, port int, enable bool) string {
	return fmt.Sprintf(`[{"id":1,"name":"SABnzbd","enable":%t,"implementation":"Sabnzbd","fields":[{"name":"host","value":%q},{"name":"port","value":%d},{"name":"apiKey","value":"********"}]}]`, enable, host, port)
}

// Each fault that Whisparr knows about lands in one check, with its cause.
func TestWhisparrFaults(t *testing.T) {
	for _, tt := range []struct {
		name  string
		over  map[string]string
		id    string
		want  pack.Status
		say   string
		notes []string
	}{
		{"all is well", nil, "own-warnings", pack.OK, "Whisparr reports no problems.", nil},
		{"another app answers", map[string]string{"/api/v3/system/status": `{"appName":"Sonarr"}`}, "answers", pack.Broken, "Whisparr isn't answering.", nil},
		{"no client", map[string]string{"/api/v3/downloadclient": "[]"}, "has-clients", pack.Broken, "Whisparr has no download client.", nil},
		{"a client that is switched off", map[string]string{"/api/v3/downloadclient": whisparrClient("sabnzbd", 1, false)}, "has-clients", pack.Broken, "Whisparr has no download client switched on.", nil},
		{"no indexers", map[string]string{"/api/v3/indexer": "[]"}, "has-indexers", pack.Broken, "Whisparr has no indexers.", nil},
		{"indexers that are switched off", map[string]string{"/api/v3/indexer": `[{"id":1,"enableRss":false}]`}, "has-indexers", pack.Broken, "Whisparr has no indexer that it checks for new releases.", nil},
		{"no folder", map[string]string{"/api/v3/rootfolder": "[]"}, "root-folders", pack.Broken, "Whisparr has no library folder.", nil},
		{"a folder is gone", map[string]string{"/api/v3/rootfolder": `[{"path":"/data/library/adult","accessible":false}]`}, "root-folders", pack.Broken, "Whisparr can't open its library folder /data/library/adult.", nil},
		{"every indexer fails", whisparrSays("IndexerStatusCheck", "error", "All indexers are unavailable due to failures"), "indexers", pack.Broken, "Whisparr says: All indexers are unavailable due to failures", nil},
		{"one indexer fails", whisparrSays("IndexerStatusCheck", "warning", "Indexers unavailable due to failures: Good"), "indexers", pack.OK, "Whisparr has a warning about its indexers.", []string{"Indexers unavailable due to failures: Good"}},
		{"it can't find the downloads", whisparrSays("RemotePathMappingCheck", "error", "The folder doesn't exist"), "own-warnings", pack.Broken, "Whisparr says: The folder doesn't exist", nil},
		{"there is an update", whisparrSays("UpdateCheck", "warning", "New update is available"), "other-warnings", pack.OK, "Whisparr has a warning, but it still works.", []string{"New update is available"}},
		{"an answer without its list", map[string]string{"/api/v3/health": `{"new":"form"}`}, "own-warnings", pack.Unknown, "", nil},
		{"an indexer without its switch", map[string]string{"/api/v3/indexer": `[{"id":1}]`}, "has-indexers", pack.Unknown, "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			results := check(t, "whisparr", whisparr(tt.over))
			got := results[slices.IndexFunc(results, func(r engine.Result) bool { return r.ID == "app/"+tt.id })]
			expect(t, got, tt.want, tt.say)
			if !slices.Equal(got.Notes, tt.notes) {
				t.Errorf("its notes are %q, want %q", got.Notes, tt.notes)
			}
		})
	}
}

func TestWhisparrClients(t *testing.T) {
	const wrongKey = "Unable to communicate with SABnzbd. API Key Incorrect"
	for i, tt := range []struct {
		name, host string
		up         bool
		health     map[string]string
		link       string
		reaches    pack.Status
		says       string
		status     pack.Status
	}{
		{"all is well", "sabnzbd", true, nil, "@sabnzbd", pack.OK, "Whisparr can use its download clients.", pack.OK},
		{"a client that refuses it", "sabnzbd", true, whisparrSays("DownloadClientCheck", "error", wrongKey), "@sabnzbd", pack.OK, "Whisparr says: " + wrongKey, pack.Broken},
		{"the client stopped", "sabnzbd", false, whisparrSays("DownloadClientCheck", "error", "Unable to communicate with SABnzbd."), "@sabnzbd", engine.Blocked, "", engine.Blocked},
		{"the address it starts with", "localhost", true, nil, "", pack.Broken, "", engine.Blocked},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.40.%d.%d", i+1, app) }
			sp := fake(t, at(1), 0, false, answers("", map[string]string{"/api": `{"version":"5.2.0"}`}))
			over := map[string]string{"/api/v3/downloadclient": whisparrClient(tt.host, sp, true)}
			maps.Copy(over, tt.health)
			wp := fake(t, at(2), 0, false, answers("w", whisparr(over)))
			sab := box("sabnzbd", sabImage, "media", at(1))
			sab["State"] = m{"Running": tt.up}
			found := world{ports: map[string]int{"sabnzbd": sp, "whisparr": wp}, files: map[string]string{"whisparr": "w"}, boxes: []m{
				sab, box("whisparr", whisparrImage, "media", at(2)),
			}}.look(t)
			expect(t, found["whisparr/reaches-download-client"+tt.link], tt.reaches, "")
			expect(t, found["whisparr/download-clients"], tt.status, tt.says)
		})
	}
}
