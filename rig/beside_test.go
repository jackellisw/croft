//go:build rig

package rig

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"
)

const (
	emby     = "http://127.0.0.1:18097"
	plex     = "http://127.0.0.1:18098"
	bazarr   = "http://127.0.0.1:16767/api"
	tautulli = "http://127.0.0.1:18181"
	traefik  = "http://127.0.0.1:18088"
	byparr   = "http://127.0.0.1:18191"
)

// Seven apps run beside the usual stack: two more media servers, one that adds
// subtitles, one that counts plays, a reverse proxy, Sonarr's database, and a
// challenge solver for Prowlarr. A fault in one of them must not make Croft say
// that nothing plays.
func TestBeside(t *testing.T) {
	s := healthyOn(t, "postgres")
	bazarrKey := s.startBeside(t)

	results, r, code := s.check(t)
	for _, one := range r.Results {
		if one.Status != "ok" {
			t.Errorf("%s is %s (%s), want ok", one.ID, one.Status, one.Say)
		}
	}
	if out, err := s.command(s.croft, "trace", "--keys", s.keys, "Disk Film"); err != nil || !strings.Contains(out, "Emby has Disk Film (2021).") {
		t.Errorf("croft trace doesn't find the film in Emby: %v\n%s", err, out)
	}
	for id, say := range map[string]string{
		"rig-emby/library-folders":                     "Emby can see its library folders.",
		"rig-emby/plays-a-file":                        "Emby can read Disk Film.",
		"rig-emby/plays-a-file@rig-mount":              "Emby can read Test Film.",
		"rig-emby/sees-mount@rig-mount":                "Emby sees the same mount as this machine.",
		"rig-plex/library-folders":                     "Plex can see its library folders.",
		"rig-plex/plays-a-file":                        "Plex can read Disk Film.",
		"rig-plex/plays-a-file@rig-mount":              "Plex can read Test Film.",
		"rig-plex/sees-mount@rig-mount":                "Plex sees the same mount as this machine.",
		"rig-jellyfin/plays-a-file":                    "Jellyfin can read Disk Film (2021).",
		"rig-bazarr/reaches-film-manager@rig-radarr":   "Bazarr can reach Radarr.",
		"rig-bazarr/reaches-series-manager@rig-sonarr": "Bazarr can reach Sonarr.",
		"rig-bazarr/own-warnings":                      "Bazarr reports no problems.",
		"rig-postgres/answers":                         "PostgreSQL accepts connections.",
		"rig-sonarr/reaches-database@rig-postgres":     "Sonarr can reach PostgreSQL.",
		"rig-tautulli/reaches-media-server@rig-plex":   "Tautulli can reach Plex.",
		"rig-tautulli/connected":                       "Tautulli is connected to Plex.",
		"rig-traefik/services":                         "Traefik reports no errors in its HTTP services.",
		"rig-traefik/routers":                          "Traefik reports no errors in its HTTP routers.",

		"rig-byparr/answers": "Byparr answers. Croft doesn't test whether it gets past a challenge.",
		"rig-prowlarr/reaches-challenge-solver@rig-byparr": "Prowlarr can reach Byparr.",
		"rig-prowlarr/proxies":                             "Prowlarr reported trouble with its proxies.",
	} {
		if results[id].Say != say {
			t.Errorf("%s says %q, want %q", id, results[id].Say, say)
		}
	}
	if got := r.says(); code != 0 || got != "Everything Croft checked is working. That includes reading part of a real film from each source." {
		t.Errorf("Croft says %q, with exit code %d", got, code)
	}
	const filmPlays = "Nothing that Croft checked stops Disk Film (2021) from playing in Plex."
	if got := s.trace(t, "Disk Film"); got != filmPlays {
		t.Errorf("croft trace says %q, want %q", got, filmPlays)
	}
	if t.Failed() {
		return
	}

	const still = " Downloaded films and streamed films still play"
	faults := []struct {
		name             string
		sabotage, repair func(*testing.T)
		// problem is the only one, by ID. says is all that the Home screen says first.
		problem, say, says string
		waiting            []string
	}{
		{
			name:     "Emby loses a library folder",
			sabotage: func(t *testing.T) { s.must(t, "mv", s.dir+"/emby/shows", s.dir+"/emby/gone") },
			repair:   func(t *testing.T) { s.must(t, "mv", s.dir+"/emby/gone", s.dir+"/emby/shows") },
			problem:  "rig-emby/library-folders", say: "Emby can't see a folder in its Shows library.",
			says:    "Emby can't see a folder in its Shows library." + still + " in Jellyfin and Plex.",
			waiting: []string{"rig-emby/plays-a-file", "rig-emby/plays-a-file@rig-mount"},
		},
		{
			name:     "Emby stops, Jellyfin doesn't",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-emby") },
			repair:   func(t *testing.T) { s.fix(t, "rig-emby/running") },
			problem:  "rig-emby/running", say: "Emby stopped.",
			says:    "Films won't play in Emby. Emby stopped." + still + " in Jellyfin and Plex.",
			waiting: []string{"rig-emby/plays-a-file", "rig-emby/plays-a-file@rig-mount"},
		},
		{
			name:     "Plex loses a library folder",
			sabotage: func(t *testing.T) { s.must(t, "mv", s.dir+"/plex/shows", s.dir+"/plex/gone") },
			repair:   func(t *testing.T) { s.must(t, "mv", s.dir+"/plex/gone", s.dir+"/plex/shows") },
			problem:  "rig-plex/library-folders", say: "Plex can't see a folder in its Shows library.",
			says:    "Plex can't see a folder in its Shows library." + still + " in Emby and Jellyfin.",
			waiting: []string{"rig-plex/plays-a-file", "rig-plex/plays-a-file@rig-mount"},
		},
		{
			name:     "Plex stops, the others don't",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-plex") },
			repair:   func(t *testing.T) { s.fix(t, "rig-plex/running") },
			problem:  "rig-plex/running", say: "Plex stopped.",
			says:    "Films won't play in Plex. Plex stopped." + still + " in Emby and Jellyfin.",
			waiting: []string{"rig-plex/plays-a-file", "rig-plex/plays-a-file@rig-mount", "rig-tautulli/reaches-media-server@rig-plex", "rig-tautulli/connected"},
		},
		{
			name:     "Jellyfin stops, Emby doesn't",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-jellyfin") },
			repair:   func(t *testing.T) { s.fix(t, "rig-jellyfin/running") },
			problem:  "rig-jellyfin/running", say: "Jellyfin stopped.",
			says:    "Films won't play in Jellyfin. Jellyfin stopped." + still + " in Emby and Plex.",
			waiting: []string{"rig-jellyfin/plays-a-file", "rig-seerr/reaches-media-server@rig-jellyfin"},
		},
		{
			name:     "Bazarr has a wrong key for Radarr",
			sabotage: func(t *testing.T) { setBazarr(t, bazarrKey, url.Values{"settings-radarr-apikey": {"wrong"}}) },
			repair:   func(t *testing.T) { setBazarr(t, bazarrKey, url.Values{"settings-radarr-apikey": {rigKey}}) },
			problem:  "rig-bazarr/reaches-film-manager@rig-radarr", say: "Bazarr's key for Radarr is wrong.",
			says: "Bazarr's key for Radarr is wrong." + still + ".",
		},
		{
			name:     "Bazarr stops",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-bazarr") },
			repair:   func(t *testing.T) { s.fix(t, "rig-bazarr/running") },
			problem:  "rig-bazarr/running", say: "Bazarr stopped.",
			says:    "Bazarr stopped." + still + ".",
			waiting: []string{"rig-bazarr/reaches-film-manager@rig-radarr"},
		},
		{
			name:     "Byparr stops",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-byparr") },
			repair:   func(t *testing.T) { s.fix(t, "rig-byparr/running") },
			problem:  "rig-byparr/running", say: "Byparr stopped.",
			says:    "Byparr stopped." + still + ".",
			waiting: []string{"rig-prowlarr/reaches-challenge-solver@rig-byparr", "rig-prowlarr/indexers", "rig-prowlarr/proxies"},
		},
		{
			name:     "Sonarr's database stops",
			sabotage: func(t *testing.T) { s.must(t, "docker", "stop", "rig-postgres") },
			repair:   func(t *testing.T) { s.fix(t, "rig-postgres/running") },
			problem:  "rig-postgres/running", say: "PostgreSQL stopped.",
			says:    "New episodes won't be found. PostgreSQL stopped." + still + ".",
			waiting: []string{"rig-sonarr/reaches-database@rig-postgres", "rig-sonarr/answers", "rig-bazarr/reaches-series-manager@rig-sonarr"},
		},
		{
			name: "Traefik has a router that leads nowhere",
			sabotage: func(t *testing.T) {
				s.write(t, "config/traefik/routes/wrong.yml", "http: {routers: {wrong: {rule: \"Path(`/wrong`)\", service: gone}}}\n")
				eventually(t, "Traefik to read the file", func() error {
					var broken []object
					err := service{url: traefik}.call(t, "GET", "/api/http/routers?status=disabled", nil, &broken)
					if err == nil && len(broken) != 1 {
						err = fmt.Errorf("%d routers are off", len(broken))
					}
					return err
				})
			},
			repair:  func(t *testing.T) { s.must(t, "rm", s.dir+"/config/traefik/routes/wrong.yml") },
			problem: "rig-traefik/routers", say: `Traefik can't use its router wrong@file: the service "gone@file" does not exist.`,
			says: `Traefik can't use its router wrong@file: the service "gone@file" does not exist.` + still + ".",
		},
	}
	for _, f := range faults {
		ok := t.Run(f.name, func(t *testing.T) {
			f.sabotage(t)
			results, r, code := s.check(t)
			got := map[string]string{}
			for _, one := range r.Results {
				if one.Status == "broken" {
					got[one.ID] = one.Say
				}
			}
			if want := map[string]string{f.problem: f.say}; !maps.Equal(got, want) {
				t.Errorf("Croft reports %q, want %q", got, want)
			}
			if r.says() != f.says || code != 1 {
				t.Errorf("Croft says %q, with exit code %d, want %q", r.says(), code, f.says)
			}
			for _, id := range f.waiting {
				if results[id].Status != "blocked" || results[id].BlockedBy != f.problem {
					t.Errorf("%s is %s by %q, want it blocked by the problem", id, results[id].Status, results[id].BlockedBy)
				}
			}
			f.repair(t)
			s.works(t, "again")
		})
		if !ok {
			return // The stack may still be broken, so the next result would mean nothing.
		}
	}

	// A Traefik whose API is off isn't broken either. Tautulli comes back after this.
	s.must(t, "docker", "rm", "--force", "rig-tautulli")
	s.setUpTraefik(t, false)
	s.must(t, "docker", "restart", "rig-traefik")

	// A Plex that wants a login isn't broken, but Croft can't say that it is fine.
	s.must(t, "docker", "exec", "rig-plex", "curl", "--fail", "--silent", "--request", "PUT", "http://localhost:32400/:/prefs?allowedNetworks=192.0.2.1")
	results, r, _ = s.check(t)
	for id, want := range map[string][2]string{
		"rig-plex/answers":                {"ok", "Plex answers."},
		"rig-plex/library-folders":        {"unknown", "Croft needs a key for Plex."},
		"rig-plex/plays-a-file":           {"unknown", "Croft needs a key for Plex."},
		"rig-plex/plays-a-file@rig-mount": {"unknown", "Croft needs a key for Plex."},
		"rig-traefik/running":             {"ok", "Traefik is running."},
		"rig-traefik/answers":             {"unknown", "Croft can't tell whether Traefik works, because its API doesn't answer."},
	} {
		if got := results[id]; got.Status != want[0] || got.Say != want[1] {
			t.Errorf("%s is %s (%s), want %s (%s)", id, got.Status, got.Say, want[0], want[1])
		}
	}
	if want := "No problems found, but Croft couldn't check everything. Downloaded films and streamed films play in Emby and Jellyfin."; r.says() != want {
		t.Errorf("Croft says %q, want %q", r.says(), want)
	}

	// This Tautulli has no token, so now Plex refuses it.
	s.compose(t, "--profile", "beside", "up", "--detach", "--no-deps", "tautulli")
	eventually(t, "Tautulli to start again", func() error { return service{url: tautulli}.call(t, "GET", "/status", nil, nil) })
	results, r, _ = s.check(t)
	if got, want := results["rig-tautulli/connected"], "Tautulli isn't connected to Plex, so it records nothing."; got.Status != "broken" || got.Say != want || r.says() != want+still+" in Emby and Jellyfin." {
		t.Errorf("rig-tautulli/connected is %s (%s), and Croft says %q", got.Status, got.Say, r.says())
	}
}

// setUpTraefik writes the settings for a Traefik with one route.
func (s *stack) setUpTraefik(t *testing.T, api bool) {
	t.Helper()
	s.write(t, "config/traefik/traefik.yml", fmt.Sprintf(`global: {checkNewVersion: false}
api: {insecure: %t}
providers: {file: {directory: /etc/traefik/routes}}
`, api))
	s.write(t, "config/traefik/routes/films.yml", `http:
  routers: {films: {rule: "PathPrefix(`+"`/`"+`)", service: films}}
  services: {films: {loadBalancer: {servers: [{url: "http://jellyfin:8096"}]}}}
`)
}

// Tautulli's own page would write these, after somebody signs in to Plex. This
// one has no account, so the file skips that page.
const tautulliSettings = `[General]
first_run_complete = 1
check_github = 0
[PMS]
pms_name = Rig
pms_ip = 172.31.99.3
pms_port = 32400
pms_identifier = rig
[Monitoring]
[Advanced]
system_analytics = 0
`

// startBeside starts the apps beside the stack, sets them up the way a person
// does, and returns Bazarr's key.
func (s *stack) startBeside(t *testing.T) string {
	t.Helper()
	for _, folder := range []string{"config/emby", "config/plex", "config/bazarr", "config/tautulli", "config/traefik/routes", "emby/shows", "plex/shows"} {
		if err := os.MkdirAll(filepath.Join(s.dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if t.Failed() {
			for _, name := range []string{"rig-emby", "rig-plex", "rig-bazarr", "rig-postgres", "rig-sonarr", "rig-tautulli", "rig-traefik", "rig-byparr"} {
				out, _ := s.command("docker", "logs", "--tail", "80", name)
				t.Log(name, out)
			}
		}
	})
	s.write(t, "config/tautulli/config.ini", tautulliSettings)
	s.setUpTraefik(t, true)
	s.compose(t, "--profile", "beside", "up", "--detach", "--no-deps", "emby", "plex", "bazarr", "tautulli", "traefik", "byparr")
	key := s.setUpBazarr(t)
	setUpPlex(t)
	if out, err := s.terminal(setUpEmby(t)+"\n", "key", "--keys", s.keys, "rig-emby"); err != nil {
		t.Fatalf("croft key: %v\n%s", err, out)
	}
	useSolver(t)
	eventually(t, "Tautulli to connect to Plex", func() error {
		var now struct{ Connected bool }
		err := service{url: tautulli}.call(t, "GET", "/server_status", nil, &now)
		if err == nil && !now.Connected {
			err = errors.New("it isn't connected")
		}
		return err
	})
	// Prowlarr tests the proxy by itself soon after it changed. Here that has to fail.
	eventually(t, "Prowlarr to complain about Byparr", func() error {
		var health []struct{ Source string }
		err := prowlarr.call(t, "GET", "/health", nil, &health)
		if err == nil && !slices.ContainsFunc(health, func(h struct{ Source string }) bool { return h.Source == "IndexerProxyStatusCheck" }) {
			err = errors.New("it hasn't")
		}
		return err
	})
	return key
}

// useSolver connects Prowlarr to Byparr. Prowlarr tests a proxy with a tag before
// it saves it, and refuses one that can't open a website. So this one gets its
// tag afterwards, and forceSave skips the test.
//
// Source, read 22 December 2026:
// https://github.com/Prowlarr/Prowlarr/blob/b0b5774bf3bd594d0fb2dcd151495b5d034920ef/src/Prowlarr.Api.V1/ProviderControllerBase.cs
func useSolver(t *testing.T) {
	t.Helper()
	eventually(t, "Byparr to start", func() error { return service{url: byparr}.call(t, "GET", "/openapi.json", nil, nil) })
	var tag, proxy object
	prowlarr.must(t, "POST", "/tag", object{"label": "solver"}, &tag)
	prowlarr.must(t, "POST", "/indexerproxy", object{
		"name": "Solver", "implementation": "FlareSolverr", "configContract": "FlareSolverrSettings", "tags": []int{},
		"fields": fields(object{"host": "http://byparr:8191/", "requestTimeout": 20}),
	}, &proxy)
	proxy["tags"] = []any{tag["id"]}
	prowlarr.must(t, "PUT", fmt.Sprintf("/indexerproxy/%v?forceSave=true", proxy["id"]), proxy, nil)
}

// setUpEmby does what a person does on first start, waits for the films to
// appear, and returns an API key. Emby doesn't document its first-start calls.
// They are the ones that its own web page makes.
//
// Source for the rest, read 22 December 2026:
// https://github.com/MediaBrowser/Emby.SDK/blob/45e73012eddf985dcfe878ca031b500085e16496/Resources/OpenApi/openapi_v3.json
func setUpEmby(t *testing.T) string {
	t.Helper()
	app := service{url: emby, header: "X-Emby-Authorization", login: `Emby UserId="", Client="Rig", Device="Rig", DeviceId="rig", Version="1"`}
	settings := object{"UICulture": "en-US", "MetadataCountryCode": "US", "PreferredMetadataLanguage": "en"}
	eventually(t, "Emby to start", func() error { return app.call(t, "POST", "/Startup/Configuration", settings, nil) })
	app.must(t, "GET", "/Startup/User", nil, nil)
	app.must(t, "POST", "/Startup/User", object{"Name": rigUser, "Password": rigPassword}, nil)
	app.must(t, "POST", "/Startup/RemoteAccess", object{"EnableAutomaticPortMapping": false}, nil)
	app.must(t, "POST", "/Startup/Complete", nil, nil)

	var session struct{ AccessToken string }
	app.must(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": rigPassword}, &session)
	app.header, app.login = "X-Emby-Token", session.AccessToken

	for _, library := range []struct{ name, kind, path, item string }{
		{"Films", "movies", "/library/films", "Movie"},
		{"Shows", "tvshows", "/emby/shows", "Series"},
	} {
		query := url.Values{"name": {library.name}, "collectionType": {library.kind}, "refreshLibrary": {"false"}}
		app.must(t, "POST", "/Library/VirtualFolders?"+query.Encode(), object{"LibraryOptions": object{
			"PathInfos": []object{{"Path": library.path}},
			// Nothing here has to ask the internet about a film.
			"TypeOptions": []object{{"Type": library.item, "MetadataFetchers": []string{}, "ImageFetchers": []string{}}},
		}}, nil)
	}
	app.must(t, "POST", "/Library/Refresh", nil, nil)
	app.must(t, "POST", "/Auth/Keys?App=Croft", nil, nil)
	var keys struct {
		Items []struct{ AccessToken, AppName string }
	}
	app.must(t, "GET", "/Auth/Keys", nil, &keys)

	eventually(t, "Emby to find the films", func() error {
		var found struct{ TotalRecordCount int }
		err := app.call(t, "GET", "/Items?Recursive=true&IncludeItemTypes=Movie", nil, &found)
		if err == nil && found.TotalRecordCount != 2 {
			err = fmt.Errorf("found %d films", found.TotalRecordCount)
		}
		return err
	})
	for _, key := range keys.Items {
		if key.AppName == "Croft" {
			return key.AccessToken
		}
	}
	t.Fatal("Emby didn't create an API key")
	return ""
}

// setUpPlex adds the libraries, and waits for the films to appear. There is no
// account, so Plex looks nothing up, and it needs no key from this machine.
//
// Source, read 22 December 2026: https://developer.plex.tv/pms/
func setUpPlex(t *testing.T) {
	t.Helper()
	app := service{url: plex, header: "Accept", login: "application/json"} // Without this, it answers in XML.
	eventually(t, "Plex to start", func() error { return app.call(t, "GET", "/library/sections/all", nil, nil) })
	for _, library := range []url.Values{
		{"name": {"Films"}, "type": {"1"}, "agent": {"tv.plex.agents.movie"}, "scanner": {"Plex Movie"}, "language": {"en-US"}, "location": {"/library/films"}},
		{"name": {"Shows"}, "type": {"2"}, "agent": {"tv.plex.agents.series"}, "scanner": {"Plex TV Series"}, "language": {"en-US"}, "location": {"/plex/shows"}},
	} {
		app.must(t, "POST", "/library/sections?"+library.Encode(), nil, nil)
	}
	eventually(t, "Plex to find the films", func() error {
		var found struct {
			MediaContainer struct{ Metadata []struct{ Title string } }
		}
		if err := app.call(t, "GET", "/library/all?type=1&sort=title", nil, &found); err != nil {
			return err
		}
		if films := found.MediaContainer.Metadata; len(films) != 2 || films[0].Title != "Disk Film" || films[1].Title != "Test Film" {
			return fmt.Errorf("found %+v", films)
		}
		return nil
	})
}

// setUpBazarr links Bazarr to Sonarr and Radarr, and returns the key that it made.
//
// Source, read 22 December 2026:
// https://github.com/morpheus65535/bazarr/blob/63233e50926eee5386efdf1e179bc594b4214727/bazarr/api/system/settings.py
func (s *stack) setUpBazarr(t *testing.T) string {
	t.Helper()
	var settings struct{ Auth struct{ APIKey string } }
	eventually(t, "Bazarr to make a key", func() error {
		data, err := os.ReadFile(filepath.Join(s.dir, "config/bazarr/config/config.yaml"))
		if err != nil {
			return err
		}
		if err := yaml.Unmarshal(data, &settings); err != nil {
			return err
		}
		if settings.Auth.APIKey == "" {
			return errors.New("there is no key yet")
		}
		return nil
	})
	key := settings.Auth.APIKey
	eventually(t, "Bazarr to start", func() error {
		return withKey(bazarr, key).call(t, "GET", "/system/ping", nil, nil)
	})
	setBazarr(t, key, url.Values{
		"settings-general-use_sonarr": {"true"}, "settings-sonarr-ip": {"sonarr"}, "settings-sonarr-port": {"8989"}, "settings-sonarr-apikey": {s.sonarr(t).login},
		"settings-general-use_radarr": {"true"}, "settings-radarr-ip": {"radarr"}, "settings-radarr-port": {"7878"}, "settings-radarr-apikey": {rigKey},
		"languages-enabled": {"en"},
		"languages-profiles": {`[{"profileId":1,"name":"English","cutoff":null,"mustContain":[],"mustNotContain":[],"originalFormat":false,"tag":null,
			"items":[{"id":1,"language":"en","audio_exclude":"False","audio_only_include":"False","hi":"False","forced":"False"}]}]`},
	})
	return key
}

// setBazarr saves settings the way Bazarr's own page does.
func setBazarr(t *testing.T, key string, settings url.Values) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, bazarr+"/system/settings", strings.NewReader(settings.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Api-Key", key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if answer, _ := io.ReadAll(res.Body); res.StatusCode >= 300 {
		t.Fatalf("Bazarr answered %s: %s", res.Status, answer)
	}
}
