package packs_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

const stremthruImage = "muniftanjim/stremthru:latest"

// onlyThese answers only these calls. A scraper that is asked to search goes to the
// internet, and to the person's debrid account, so Croft must never ask.
func onlyThese(t *testing.T, a map[string]string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a[r.URL.Path] == "" || r.Method != http.MethodGet || r.URL.RawQuery != "" {
			t.Errorf("Croft sent %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(a[r.URL.Path]))
	}
}

func stremthru(count int) map[string]string {
	return map[string]string{
		"/v0/health":         `{"data":{"status":"ok"}}`,
		"/v0/torrents/stats": fmt.Sprintf(`{"data":{"total_count":%d,"count_by_source":{"dmm":%d},"streams":{"total_count":0,"count_by_source":{}}}}`, count, count),
	}
}

// torznab is one of Prowlarr's indexers, as it returns them.
func torznab(name, url, path string, on bool) string {
	return fmt.Sprintf(`{"name":%q,"enable":%t,"implementation":"Torznab","configContract":"TorznabSettings","fields":[
		{"name":"baseUrl","value":%q},{"name":"apiPath","value":%q},{"name":"apiKey","value":"********"},{"name":"torrentBaseSettings.appMinimumSeeders","value":0}]}`, name, on, url, path)
}

const (
	otherSite     = `{"name":"Other","enable":true,"implementation":"Cardigann","configContract":"CardigannSettings","fields":[{"name":"baseUrl","value":"https://site.example"}]}`
	indexerFailed = `{"source":"IndexerStatusCheck","type":"error","message":"All indexers are unavailable due to failures"}`
)

func searching(indexers, health string) map[string]string {
	return map[string]string{
		"/api/v1/system/status": `{"appName":"Prowlarr"}`, "/api/v1/indexer": "[" + indexers + "]", "/api/v1/health": "[" + health + "]",
		"/api/v1/applications": "[]", "/api/v1/indexerproxy": "[]",
	}
}

// problemsIn lists the problems, by ID.
func problemsIn(found map[string]engine.Result) string {
	var all []string
	for id, r := range found {
		if r.Status == pack.Broken {
			all = append(all, id+": "+r.Say)
		}
	}
	slices.Sort(all)
	return strings.Join(all, " ")
}

func TestStremThru(t *testing.T) {
	const has = "stremthru/has-releases"
	broken := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }
	}
	for i, tt := range []struct {
		name            string
		app             http.HandlerFunc
		answers, status pack.Status
		say             string
	}{
		{"it works", onlyThese(t, stremthru(1200000)), pack.OK, pack.OK, "StremThru has releases to search."},
		// A new one. This is no fault, and it isn't fine either.
		{"its list is still empty", onlyThese(t, stremthru(0)), pack.OK, pack.Unknown, "StremThru had no releases when it last counted them. A new one fills its list first, and it counts again only after six hours."},
		// This is what it says while an update moves its data, and if somebody switched off its torrents.
		{"it doesn't say how many", onlyThese(t, map[string]string{"/v0/health": stremthru(0)["/v0/health"], "/v0/torrents/stats": `{"error":{"code":"SERVICE_UNAVAILABLE"}}`}), pack.OK, pack.Unknown, ""},
		{"it has a fault", broken(http.StatusInternalServerError), pack.Broken, engine.Blocked, ""},
		{"another app is there", broken(http.StatusNotFound), pack.Unknown, "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.14.1.%d", i+1)
			port := fake(t, ip, 0, false, tt.app)
			// It can listen on one address only, and the port comes after it.
			found := world{ports: map[string]int{"stremthru": 1}, boxes: []m{box("stremthru", stremthruImage, "media", ip, fmt.Sprintf("STREMTHRU_LISTEN_ADDR=0.0.0.0:%d", port))}}.look(t)
			expect(t, found["stremthru/answers"], tt.answers, "")
			if tt.status != "" {
				expect(t, found[has], tt.status, tt.say)
			}
		})
	}
}

func TestStremThruBehindProwlarr(t *testing.T) {
	const (
		link  = "prowlarr/reaches-scraper"
		reach = link + "@stremthru"
		path  = "/v0/torznab/api"
	)
	for i, tt := range []struct {
		name, url, health string
		off               bool
		change            func(app m)
		reach, indexers   pack.Status
		problem           string
	}{
		{name: "it works", url: "http://stremthru:PORT", reach: pack.OK, indexers: pack.OK},
		{name: "the path is in the address", url: "http://stremthru:PORT/v0/torznab", reach: pack.OK, indexers: pack.OK},
		{name: "it is switched off", url: "http://stremthru:PORT", off: true, indexers: pack.OK},
		{name: "it is on another machine", url: "https://scraper.example", indexers: pack.OK},
		{
			name: "it stopped", url: "http://stremthru:PORT", health: indexerFailed, change: func(app m) { app["State"] = m{"Running": false} },
			reach: engine.Blocked, indexers: engine.Blocked, problem: "stremthru/running: StremThru stopped.",
		},
		{
			name: "the port is wrong", url: "http://stremthru:1", health: indexerFailed,
			reach: pack.Broken, indexers: engine.Blocked, problem: reach + ": Prowlarr looks for StremThru on the wrong port.",
		},
		{
			name: "Prowlarr looks in its own container", url: "http://localhost:1", health: indexerFailed,
			indexers: engine.Blocked, problem: link + ": Prowlarr looks for Scraper inside its own container.",
		},
		{
			// Croft can't see that the path is wrong. Prowlarr can.
			name: "Prowlarr has a fault that Croft can't see", url: "http://stremthru:PORT/wrong", health: indexerFailed,
			reach: pack.OK, indexers: pack.Broken, problem: "prowlarr/indexers: Prowlarr says: All indexers are unavailable due to failures",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.14.%d.%d", i+10, app) }
			sp := fake(t, at(1), 0, false, onlyThese(t, stremthru(5)))
			url := strings.ReplaceAll(tt.url, "PORT", fmt.Sprint(sp))
			pp := fake(t, at(2), 0, false, answers("", searching(otherSite+","+torznab("Scraper", url, path, !tt.off), tt.health)))
			app := box("stremthru", stremthruImage, "media", at(1), fmt.Sprintf("STREMTHRU_PORT=%d", sp))
			if tt.change != nil {
				tt.change(app)
			}
			found := world{ports: map[string]int{"prowlarr": pp}, boxes: []m{app, box("prowlarr", prowlarrImage, "media", at(2))}}.look(t)
			if got := found[reach].Status; got != tt.reach {
				t.Errorf("%s is %q, want %q", reach, got, tt.reach)
			}
			if got := found["prowlarr/indexers"].Status; got != tt.indexers {
				t.Errorf("prowlarr/indexers is %q, want %q", got, tt.indexers)
			}
			if got := problemsIn(found); got != tt.problem {
				t.Errorf("got the problems %q, want %q", got, tt.problem)
			}
		})
	}
}

// linkedTo is what Croft adds to Prowlarr for this app or account, or nil.
func linkedTo(work setup.Work, what string) *engine.Entry {
	for _, step := range work.Steps {
		if step.Do == engine.Add && step.Container == "croft-prowlarr" && step.Entry.What == what {
			return step.Entry
		}
	}
	return nil
}

// An indexer is what Prowlarr gets.
type indexer struct {
	Name, Implementation string
	Enable               bool
	fields               map[string]any
}

func indexerOf(t *testing.T, sent []byte) indexer {
	t.Helper()
	var body struct {
		Name, Implementation string
		Enable               bool
		Fields               []struct {
			Name  string
			Value any
		}
	}
	if err := json.Unmarshal(sent, &body); err != nil {
		t.Fatal(err)
	}
	fields := map[string]any{}
	for _, f := range body.Fields {
		fields[f.Name] = f.Value
	}
	return indexer{body.Name, body.Implementation, body.Enable, fields}
}

// Prowlarr searches an indexer before it saves one that is switched on, and
// refuses one that finds nothing. A new StremThru finds nothing yet.
func TestNewStackWithStremThru(t *testing.T) {
	work := bookStack(t, "stremthru")
	linked := linkedTo(work, "StremThru")
	if linked == nil {
		t.Fatal("Prowlarr doesn't get StremThru")
	}
	// StremThru has no key, so Croft needs none to add it.
	sent, err := linked.Request("")
	if err != nil {
		t.Fatal(err)
	}
	body := indexerOf(t, sent)
	fields := body.fields
	if body.Enable || body.Implementation != "Torznab" || fields["baseUrl"] != "http://stremthru:8080" || fields["apiPath"] != "/v0/torznab/api" || fields["torrentBaseSettings.appMinimumSeeders"] != 0.0 {
		t.Errorf("Prowlarr gets %s", sent)
	}
	for _, on := range []bool{false, true} { // Somebody switched it on since.
		var there any
		if err := json.Unmarshal([]byte("["+torznab("StremThru", "http://stremthru:8080", "/v0/torznab/api", on)+"]"), &there); err != nil {
			t.Fatal(err)
		}
		if same, err := linked.Find(there); err != nil || same == nil {
			t.Errorf("Croft would add it again: %v", err)
		}
	}
	if slices.ContainsFunc(work.Finish, func(say string) bool { return strings.Contains(say, "StremThru") }) {
		t.Errorf("left to do: %q", work.Finish)
	}

	// Croft switches it on at the end, once StremThru can find something.
	last := work.Steps[len(work.Steps)-2:]
	if wait, on := last[0], last[1]; wait.Do != engine.WaitFor || wait.Container != "croft-stremthru" || on.Do != engine.SwitchOn || on.Container != "croft-prowlarr" {
		t.Fatalf("the last steps are %+v", last)
	}
	// Only its own list may answer that. Without local_only, it asks another server.
	if call := last[0].Wait.Call; !strings.HasPrefix(call, "/v0/torrents?") || !strings.Contains(call, "local_only=1") {
		t.Errorf("Croft would ask StremThru for %s", call)
	}
	var there any
	if err := json.Unmarshal([]byte(`[{"id":3,`+torznab("StremThru", "http://stremthru:8080", "/v0/torznab/api", false)[1:]+"]"), &there); err != nil {
		t.Fatal(err)
	}
	item, err := last[1].Entry.Find(there)
	if err != nil {
		t.Fatal(err)
	}
	path, saved, err := last[1].Entry.SwitchedOn(item)
	if err != nil || path != "/api/v1/indexer/3" || !strings.Contains(string(saved), `"enable":true`) || !strings.Contains(string(saved), `"baseUrl"`) {
		t.Errorf("Croft would send %s to %s, %v", saved, path, err)
	}
}

// StremThru answers from its own list whether it can find a film yet.
func TestStremThruFillsItsList(t *testing.T) {
	for found, want := range map[int]bool{0: false, 7: true} {
		port := fake(t, "127.0.0.1", 0, false, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v0/torrents" || r.URL.Query().Get("local_only") == "" {
				t.Errorf("Croft sent %s %s", r.Method, r.URL)
			}
			_, _ = fmt.Fprintf(w, `{"data":{"items":[],"total_items":%d}}`, found)
		})
		app := box("stremthru", stremthruImage, "media", "127.0.0.1", fmt.Sprintf("STREMTHRU_PORT=%d", port))
		if got, err := engine.Ready(t.Context(), world{ports: map[string]int{"stremthru": 1}, boxes: []m{app}}.config(t), "stremthru"); err != nil || got != want {
			t.Errorf("with %d releases of the film: ready is %t, %v", found, got, err)
		}
	}
}

const cometImage = "g0ldyy/comet:latest"

func comet(t *testing.T) http.HandlerFunc {
	return onlyThese(t, map[string]string{"/health": `{"status":"ok"}`})
}

// Comet starts with every scraper off. Only its variables show that.
func TestComet(t *testing.T) {
	const has = "comet/has-scrapers"
	const none, some = "None of Comet's scrapers is switched on, so it can find nothing.", "Comet has a scraper that is switched on."
	for i, tt := range []struct {
		name   string
		env    []string
		status pack.Status
		say    string
	}{
		{"it is new", nil, pack.Broken, none},
		{"one is on", []string{"SCRAPE_NYAA=False", "SCRAPE_ZILEAN=True"}, pack.OK, some},
		{"one is on, only while somebody searches", []string{"SCRAPE_TORRENTIO=live"}, pack.OK, some},
		{"the older setting for Prowlarr", []string{"INDEXER_MANAGER_TYPE=prowlarr"}, pack.OK, some},
		{"it asks other Comets", []string{"COMETNET_ENABLED=true"}, pack.OK, some},
		{"all are off", []string{"SCRAPE_ZILEAN=false", "SCRAPE_TORRENTIO=", "INDEXER_MANAGER_TYPE=none", "COMETNET_ENABLED=False"}, pack.Broken, none},
		{"only its address is there", []string{"ZILEAN_URL=http://zilean:8181"}, pack.Broken, none},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ip := fmt.Sprintf("127.14.2.%d", i+1)
			port := fake(t, ip, 0, false, comet(t))
			env := append([]string{fmt.Sprintf("FASTAPI_PORT=%d", port), "DATABASE_URL=rig:rig-only-database@db:5432/comet"}, tt.env...)
			found := world{ports: map[string]int{"comet": 1}, boxes: []m{box("comet", cometImage, "media", ip, env...)}}.look(t)
			expect(t, found["comet/answers"], pack.OK, "Comet answers. Croft doesn't test whether it can use its database.")
			expect(t, found[has], tt.status, tt.say)
			if out, _ := json.Marshal(found); strings.Contains(string(out), "rig-only") {
				t.Errorf("the password is in the report: %s", out)
			}
		})
	}
	t.Run("it doesn't answer", func(t *testing.T) {
		found := world{ports: map[string]int{"comet": 1}, boxes: []m{box("comet", cometImage, "media", "127.14.2.99")}}.look(t)
		expect(t, found["comet/answers"], pack.Broken, "Comet isn't answering.")
		expect(t, found[has], engine.Blocked, "")
	})
}

// Comet can want a password, and it is part of its address.
func TestCometBehindProwlarr(t *testing.T) {
	const token = "tiny-secret"
	const reach = "prowlarr/reaches-scraper@comet"
	for i, tt := range []struct {
		name, url, health string
		change            func(app m)
		reach             pack.Status
		problem           string
	}{
		{name: "it works", url: "http://comet:PORT/s/" + token + "/torznab", reach: pack.OK},
		{name: "the password is wrong", url: "http://comet:PORT/s/" + token + "-old/torznab", health: indexerFailed, reach: pack.OK, problem: "prowlarr/indexers: Prowlarr says: All indexers are unavailable due to failures"},
		{name: "the port is wrong", url: "http://comet:1/s/" + token + "/torznab", health: indexerFailed, reach: pack.Broken, problem: reach + ": Prowlarr looks for Comet on the wrong port."},
		{
			name: "it stopped", url: "http://comet:PORT/s/" + token + "/torznab", health: indexerFailed,
			change: func(app m) { app["State"] = m{"Running": false} }, reach: engine.Blocked, problem: "comet/running: Comet stopped.",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at := func(app int) string { return fmt.Sprintf("127.14.%d.%d", i+30, app) }
			cp := fake(t, at(1), 0, false, comet(t))
			url := strings.ReplaceAll(tt.url, "PORT", fmt.Sprint(cp))
			pp := fake(t, at(2), 0, false, answers("", searching(torznab("Scraper", url, "/api", true), tt.health)))
			app := box("comet", cometImage, "media", at(1), fmt.Sprintf("FASTAPI_PORT=%d", cp), "SCRAPE_ZILEAN=true", "PUBLIC_API_TOKEN="+token)
			if tt.change != nil {
				tt.change(app)
			}
			report, err := engine.Check(t.Context(), world{ports: map[string]int{"prowlarr": pp}, boxes: []m{app, box("prowlarr", prowlarrImage, "media", at(2))}}.config(t))
			if err != nil {
				t.Fatal(err)
			}
			found := map[string]engine.Result{}
			for _, r := range report.Results {
				found[r.ID] = r
			}
			if got := found[reach].Status; got != tt.reach {
				t.Errorf("%s is %q, want %q", reach, got, tt.reach)
			}
			if got := problemsIn(found); got != tt.problem {
				t.Errorf("got the problems %q, want %q", got, tt.problem)
			}
			if out, err := json.Marshal(report); err != nil || strings.Contains(string(out), token) {
				t.Errorf("the password is in the report, or there is none: %v %s", err, out)
			}
		})
	}
}

// Comet starts with scrapers that need no account. Its passwords are in a file that
// only the person can read, so neither the Compose file nor the plan has them.
func TestNewStackWithComet(t *testing.T) {
	work := bookStack(t, "comet")
	compose := composeOf(t, work)
	for _, want := range []string{
		"image: ghcr.io/g0ldyy/comet:latest@sha256:", "user: 1000:1000\n", "- /srv/media/settings/comet/data:/app/data\n", "- /srv/media/settings/comet/data/croft.env\n", `- "127.0.0.1:8000:8000"`,
		"DATABASE_TYPE: sqlite\n", `SCRAPE_TORRENTIO: "true"`, `SCRAPE_ZILEAN: "true"`,
	} {
		if !strings.Contains(compose, want) {
			t.Errorf("%q isn't in\n%s", want, compose)
		}
	}
	const file = "CONFIGURE_PAGE_PASSWORD={random 32 page}\nADMIN_DASHBOARD_PASSWORD={random 32 page}\nPUBLIC_API_TOKEN={random 32}\n"
	if !slices.ContainsFunc(work.Steps, func(s engine.Step) bool {
		return s.File != nil && s.File.Path == "/srv/media/settings/comet/data/croft.env" && s.File.Text == file && s.File.Settings
	}) {
		t.Error("Croft doesn't make the passwords, or the plan doesn't show that it does")
	}
	if strings.Contains(compose, "PASSWORD") || strings.Contains(compose, "TOKEN") {
		t.Errorf("the Compose file has a password in it:\n%s", compose)
	}

	linked := linkedTo(work, "Comet")
	if linked == nil {
		t.Fatal("Prowlarr doesn't get Comet")
	}
	const token = "tiny-secret"
	if text := string(linked.Body); linked.KeyOf != "croft-comet" || !strings.Contains(text, "/s/{peer.key}/torznab/api") {
		t.Errorf("the plan says %s", text)
	}
	if _, err := linked.Request(""); err == nil {
		t.Error("Croft would add Comet without its password")
	}
	sent, err := linked.Request(token)
	if err != nil {
		t.Fatal(err)
	}
	// A new Comet has found nothing, and Prowlarr refuses one like that if it is on.
	got := indexerOf(t, sent)
	if got.Enable || got.Implementation != "Torznab" || got.fields["baseUrl"] != "http://comet:8000" || got.fields["apiPath"] != "/s/"+token+"/torznab/api" || got.fields["torrentBaseSettings.appMinimumSeeders"] != 0.0 {
		t.Errorf("Prowlarr gets %s", sent)
	}
	for _, on := range []bool{false, true} { // Somebody switched it on since.
		var there any
		if err := json.Unmarshal([]byte("["+torznab("Comet", "http://comet:8000", "/s/"+token+"/torznab/api", on)+"]"), &there); err != nil {
			t.Fatal(err)
		}
		if same, err := linked.Find(there); err != nil || same == nil {
			t.Errorf("Croft would add it again: %v", err)
		}
	}
	if slices.ContainsFunc(work.Finish, func(say string) bool { return strings.Contains(say, "Comet") }) {
		t.Errorf("left to do: %q", work.Finish)
	}
}

// Prowlarr takes a Comet only once it has found something. So Croft lets it search
// for two things that anybody may share, and switches it on after that.
func TestCometFindsSomethingFirst(t *testing.T) {
	t.Parallel()
	const token = "made-up-key-of-comet" //nolint:gosec // It is made up.
	for i, finds := range []bool{true, false} {
		t.Run(fmt.Sprint("it finds something: ", finds), func(t *testing.T) {
			t.Parallel()
			s := emptyFresh()
			var searched []string
			var indexers []m
			s.world.files["croft-prowlarr"] = "prowlarr-key"
			s.start(t, 80+i, []pretendApp{
				{"comet", "ghcr.io/g0ldyy/comet", func(w http.ResponseWriter, r *http.Request, _ m) {
					if !strings.HasPrefix(r.URL.Path, "/s/"+token+"/torznab/api") {
						t.Errorf("Croft did %s %s in Comet", r.Method, r.URL.Path)
					}
					searched = append(searched, r.URL.RawQuery)
					_, _ = w.Write([]byte(`<?xml version="1.0"?><rss/>`)) // It says the same if a search goes wrong.
				}},
				{"prowlarr", "ghcr.io/linuxserver/prowlarr", func(w http.ResponseWriter, r *http.Request, body m) {
					switch r.Method + " " + r.URL.Path {
					case "GET /api/v1/indexer":
						reply(w, 200, append([]m{}, indexers...))
					case "POST /api/v1/indexer":
						body["id"] = 7
						indexers = append(indexers, body)
						reply(w, 201, body)
					case "PUT /api/v1/indexer/7":
						if r.URL.RawQuery != "" {
							t.Error("Croft skips Prowlarr's own test")
						}
						if !finds || len(searched) < 2 {
							reply(w, 400, []m{{"errorMessage": "Query successful, but no results were returned from your indexer."}})
							return
						}
						indexers[0] = body
						reply(w, 202, body)
					default:
						t.Errorf("Croft did %s %s in Prowlarr", r.Method, r.URL.Path)
						reply(w, 404, nil)
					}
				}},
			})
			s.world.boxes[0] = box("croft-comet", "ghcr.io/g0ldyy/comet:latest", "media", fmt.Sprintf("127.44.%d.1", 80+i), "PUBLIC_API_TOKEN="+token)
			s.look = s.world.config(t)
			_, work := s.work(t, "radarr, sonarr, prowlarr, qbittorrent, comet", nil, nil)
			work.Steps = slices.DeleteFunc(work.Steps, func(step engine.Step) bool {
				return step.Container != "croft-comet" && (step.Entry == nil || step.Entry.What != "Comet") || step.Do == engine.WriteFile
			})
			plan := ""
			for _, step := range work.Steps {
				plan += step.Say() + "\n" + step.Command() + "\n"
			}
			for _, want := range []string{
				"Let Comet look for something now, because Prowlarr takes no app that finds nothing.",
				"GET /s/{key}/torznab/api?imdbid=tt0063350&t=movie\n", "GET /s/{key}/torznab/api?ep=1&imdbid=tt1748166&season=1&t=tvsearch\n",
			} {
				if !strings.Contains(plan, want) {
					t.Errorf("the plan doesn't say %q:\n%s", want, plan)
				}
			}
			out := s.carryAll(t, work, map[string]string{})
			said := fmt.Sprintf("%+v %q", out, s.told)
			if strings.Contains(plan+said, token) {
				t.Error("Croft shows Comet's key")
			}
			if want := []string{"imdbid=tt0063350&t=movie", "ep=1&imdbid=tt1748166&season=1&t=tvsearch"}; !slices.Equal(searched, want) {
				t.Errorf("Comet searched for %q", searched)
			}
			if len(indexers) != 1 || indexers[0]["enable"] != finds {
				t.Errorf("Prowlarr has %v", indexers)
			}
			if finds && out.Result != history.Worked || !finds && (out.Result != history.Unfinished || len(out.Rest) != 1 || out.Rest[0].Do != engine.SwitchOn) {
				t.Errorf("got %+v", out)
			}
			if !finds {
				if left := engine.Instructions(out.Rest); !strings.Contains(fmt.Sprint(left), "Comet") {
					t.Errorf("the person has to do %v", left)
				}
			}
		})
	}
}

// A scraper that somebody else runs has an address for each debrid service. The
// person picked theirs already, whichever app it was for.
func TestScraperWithAKey(t *testing.T) {
	const secret = "made-up-key" //nolint:gosec // It is made up.
	known, err := packs.Known()
	if err != nil {
		t.Fatal(err)
	}
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	account := map[string]map[string]string{
		"zurg":      {"debrid.token": secret, "sign-in-zurg.name": "sam", "sign-in-zurg.token": secret, "dmm.key": secret},
		"decypharr": {"debrid-account.token": secret},
	}
	service := map[string]string{"zurg": "debrid.service", "decypharr": "debrid-account.service"}
	for _, p := range all {
		if account[p.ID] == nil {
			continue
		}
		for _, q := range setup.Asks(p) {
			for _, f := range q.Fields {
				if string(q.Ask)+"."+f.ID != service[p.ID] {
					continue
				}
				if len(f.Options) < 2 {
					t.Fatalf("%s knows only %d services", p.Name, len(f.Options))
				}
				// So the page can offer every scraper to everybody who picked one of these.
				for _, o := range f.Options {
					for _, s := range known[pack.ScraperSite] {
						typed := map[string]string{service[p.ID]: o.ID, "scraper@" + s.ID + ".key": secret}
						for name, value := range account[p.ID] {
							typed[name] = value
						}
						t.Run(p.ID+" "+o.ID+" "+s.ID, func(t *testing.T) { getsScraper(t, p.ID, s, o.ID, typed, secret) })
					}
				}
			}
		}
	}
	for want, typed := range map[string]map[string]string{
		"has an address for each debrid service": {"scraper@dmm.key": secret},
		"Debrid Media Manager has no API key":    {"scraper@dmm.address": "https://debridmediamanager.com/x", "scraper@dmm.key": ""},
	} {
		s, err := zurgStack(t, "radarr, prowlarr, zurg, jellyfin")
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Take(typed, known); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), secret) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

func getsScraper(t *testing.T, app string, s pack.Service, debrid string, typed map[string]string, secret string) {
	_, work := zurgWork(t, "radarr, prowlarr, "+app+", jellyfin", typed)
	at := slices.IndexFunc(work.Steps, func(step engine.Step) bool {
		return step.Entry != nil && step.Entry.Asked && step.Container == "croft-prowlarr"
	})
	if at < 0 {
		t.Fatal("Prowlarr doesn't get it")
	}
	entry := work.Steps[at].Entry
	got := indexerOf(t, entry.Body)
	if !got.Enable || got.Name != s.Site || got.fields["baseUrl"] != s.For(debrid) || got.fields["apiPath"] != "/api" || got.fields["apiKey"] != "{typed scraper@"+s.ID+".key}" || !entry.Removable() {
		t.Errorf("Prowlarr gets %s", entry.Body)
	}
	if plan, err := json.Marshal(work); err != nil || strings.Contains(string(plan), secret) {
		t.Errorf("the plan has a key in it, %v", err)
	}
	for _, step := range work.Steps {
		if strings.Contains(step.Say()+step.Command(), secret) {
			t.Errorf("the plan shows a key: %s", step.Command())
		}
	}
}

// Without a scraper, Prowlarr says the same as before there were any.
func TestNoScraperWithoutAKey(t *testing.T) {
	typed := map[string]string{"debrid.service": "torbox", "debrid.token": "made-up", "dmm.key": "made-up", "sign-in-zurg.name": "sam", "sign-in-zurg.token": "made-up"}
	_, work := zurgWork(t, "radarr, prowlarr, zurg, jellyfin", typed)
	if slices.ContainsFunc(work.Steps, func(s engine.Step) bool { return s.Entry != nil && s.Entry.Asked && s.Container == "croft-prowlarr" }) {
		t.Error("Prowlarr gets a scraper that nobody picked")
	}
}
