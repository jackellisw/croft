//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Somebody types one login on the page, and never opens an app until Croft is
// done. Then that login opens Jellyfin and Seerr, and both are ready to use.
func TestFirstLogin(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd"},
		"typed": object{"login.name": rigUser, "login.password": rigPassword},
	}}))
	_, job := p.ask(t, "GET", "/api/job", "", "")
	for _, left := range []string{"Open Jellyfin", "Open Seerr", "another login"} {
		if strings.Contains(job, left) {
			t.Errorf("Croft leaves %q to the person: %s", left, job)
		}
	}
	// Croft has its own key by now, or it couldn't see the library folders.
	s.expect(t, "the new stack to work", []string{
		"croft-jellyfin/library-folders", "croft-seerr/set-up",
		"croft-seerr/reaches-media-server@croft-jellyfin", "croft-seerr/reaches-film-manager@croft-radarr", "croft-seerr/reaches-series-manager@croft-sonarr",
	}, nil)
	s.keepsNoPassword(t, folder, job)

	player := signsIn(t)
	hasLibraries(t, player)
	owner := inSeerr(t, folder)
	hasServers(t, owner)

	// The same again adds nothing and breaks nothing.
	if out, err := s.terminal(rigCroftPassword+"\n", "setup", folder+"/croft.yaml"); err != nil {
		t.Errorf("croft setup for the second time: %v\n%s", err, out)
	}
	hasLibraries(t, signsIn(t))
	hasServers(t, owner)

	// Nobody asks Jellyfin to look. It has to see a new film by itself.
	s.record(t, 60, 24)
	film := folder + "/data/library/films/Rig Film (2020)"
	s.must(t, "mkdir", "-p", film)
	s.must(t, "cp", filepath.Join(s.dir, "media/film.mkv"), film+"/Rig Film (2020).mkv")
	within(t, 5*time.Minute, "Jellyfin to see a new film", func() error {
		var found struct{ TotalRecordCount int }
		err := player.call(t, "GET", "/Items?Recursive=true&IncludeItemTypes=Movie", nil, &found)
		if err == nil && found.TotalRecordCount != 1 {
			err = fmt.Errorf("found %d films", found.TotalRecordCount)
		}
		return err
	})

	p.does(t, "undo", "")
	s.allGone(t)
}

// signsIn opens Jellyfin with the login that the person typed.
func signsIn(t *testing.T) service {
	t.Helper()
	const caller = `MediaBrowser Client="Rig", Device="Rig", DeviceId="rig-first-login", Version="1"`
	app := service{url: "http://127.0.0.1:8096", header: "Authorization", login: caller}
	if err := app.call(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": "not-the-password"}, nil); err == nil {
		t.Error("Jellyfin takes any password")
	}
	var session struct {
		AccessToken string
		User        struct {
			Policy struct{ IsAdministrator bool }
		}
	}
	app.must(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": rigPassword}, &session)
	if !session.User.Policy.IsAdministrator {
		t.Error("the person can't change their own Jellyfin")
	}
	app.login = caller + `, Token="` + session.AccessToken + `"`
	return app
}

func hasLibraries(t *testing.T, jellyfin service) {
	t.Helper()
	var libraries []struct {
		CollectionType string
		Locations      []string
		LibraryOptions struct{ EnableRealtimeMonitor, EnableChapterImageExtraction, EnableTrickplayImageExtraction bool }
	}
	jellyfin.must(t, "GET", "/Library/VirtualFolders", nil, &libraries)
	var kinds []string
	for _, l := range libraries {
		kinds = append(kinds, l.CollectionType)
		if o := l.LibraryOptions; len(l.Locations) != 1 || !o.EnableRealtimeMonitor || o.EnableChapterImageExtraction || o.EnableTrickplayImageExtraction {
			t.Errorf("a library of Jellyfin: %+v", l)
		}
	}
	if slices.Sort(kinds); !slices.Equal(kinds, []string{"movies", "tvshows"}) {
		t.Errorf("Jellyfin has libraries for %q", kinds)
	}
	var keys struct{ Items []struct{ AppName string } }
	jellyfin.must(t, "GET", "/Auth/Keys", nil, &keys)
	croft := 0
	for _, key := range keys.Items {
		if key.AppName == "Croft" {
			croft++
		}
	}
	if croft != 1 {
		t.Errorf("Croft has %d keys in Jellyfin, want 1", croft)
	}
}

// inSeerr signs in to Seerr as the person does, and returns its API for the owner.
func inSeerr(t *testing.T, folder string) service {
	t.Helper()
	const address = "http://127.0.0.1:5055/api/v1"
	var person struct{ Permissions int }
	service{url: address}.must(t, "POST", "/auth/jellyfin", object{"username": rigUser, "password": rigPassword}, &person)
	if person.Permissions != 2 { // It means the owner, who may do everything.
		t.Errorf("the person has the permissions %d in Seerr, want 2", person.Permissions)
	}
	var settings struct{ Main struct{ APIKey string } }
	data, err := os.ReadFile(folder + "/settings/seerr/config/settings.json") //nolint:gosec // The test chose the folder.
	if err == nil {
		err = json.Unmarshal(data, &settings)
	}
	if err != nil {
		t.Fatal(err)
	}
	return withKey(address, settings.Main.APIKey)
}

func hasServers(t *testing.T, seerr service) {
	t.Helper()
	var public struct{ Initialized bool }
	seerr.must(t, "GET", "/settings/public", nil, &public)
	if !public.Initialized {
		t.Error("Seerr still shows its first pages")
	}
	var media struct {
		Libraries []struct {
			Name    string
			Enabled bool
		}
	}
	seerr.must(t, "GET", "/settings/jellyfin", nil, &media)
	if len(media.Libraries) != 2 || !media.Libraries[0].Enabled || !media.Libraries[1].Enabled {
		t.Errorf("Seerr's libraries: %+v", media.Libraries)
	}
	for app, folder := range map[string]string{"radarr": "/films", "sonarr": "/tv"} {
		var servers []struct {
			ActiveProfileName, ActiveDirectory string
			IsDefault                          bool
		}
		seerr.must(t, "GET", "/settings/"+app, nil, &servers)
		if len(servers) != 1 || servers[0].ActiveProfileName != "HD-1080p" || !strings.HasSuffix(servers[0].ActiveDirectory, folder) || !servers[0].IsDefault {
			t.Errorf("Seerr's connection to %s: %+v", app, servers)
		}
	}
}

// keepsNoPassword looks for the login's password in what Croft wrote and said.
func (s *stack) keepsNoPassword(t *testing.T, folder, job string) {
	t.Helper()
	if strings.Contains(job, rigPassword) {
		t.Error("what Croft did holds the password")
	}
	files := []string{folder + "/compose.yaml", folder + "/croft.yaml"}
	err := filepath.WalkDir(s.dir+"/home/croft", func(file string, d os.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, file)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		text, err := os.ReadFile(file) //nolint:gosec // Croft wrote it for this test.
		if err != nil {
			t.Error(err)
		}
		if strings.Contains(string(text), rigPassword) {
			t.Errorf("%s holds the password", file)
		}
	}
}

// Somebody else on the network opens the new Jellyfin before Croft gets to it.
// Croft leaves their login alone, and the apps keep running.
func TestFirstLoginTooLate(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	wanted := object{"folder": folder, "apps": []string{"jellyfin"}}
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": wanted}))

	app := service{url: "http://127.0.0.1:8096"}
	eventually(t, "Jellyfin to start", func() error { return app.call(t, "GET", "/Startup/User", nil, nil) })
	app.must(t, "POST", "/Startup/User", object{"Name": "somebody", "Password": "somebody-else"}, nil)
	app.must(t, "POST", "/Startup/Complete", nil, nil)

	// The person comes back to add an app, and types the login this time.
	wanted["apps"], wanted["typed"] = []string{"jellyfin", "seerr"}, object{"login.name": rigUser, "login.password": rigPassword}
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": wanted}))
	if _, job := p.ask(t, "GET", "/api/job", "", ""); !strings.Contains(job, "Jellyfin has another login already") {
		t.Errorf("Croft doesn't say that somebody was faster: %s", job)
	}
	app.header, app.login = "Authorization", `MediaBrowser Client="Rig", Device="Rig", DeviceId="rig-late", Version="1"`
	app.must(t, "POST", "/Users/AuthenticateByName", object{"Username": "somebody", "Pw": "somebody-else"}, nil)
	if err := app.call(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": rigPassword}, nil); err == nil {
		t.Error("Croft made a second login")
	}
	eventually(t, "Seerr to answer", func() error {
		var public struct{ Initialized bool }
		err := service{url: "http://127.0.0.1:5055/api/v1"}.call(t, "GET", "/settings/public", nil, &public)
		if err == nil && public.Initialized {
			err = errors.New("somebody set up Seerr")
		}
		return err
	})
}
