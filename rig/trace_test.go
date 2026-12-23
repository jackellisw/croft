//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sintel is a film that its makers let anyone share. Seerr and Radarr look up
// its name on the internet. The file is still the rig's own test video.
const sintel = 45745

const testFilmPlays = "Nothing that Croft checked stops Test Film (2020) from playing in Jellyfin."

// trace runs "croft trace" and returns the first line.
func (s *stack) trace(t *testing.T, title string) string {
	t.Helper()
	out, err := s.command(s.croft, "trace", "--keys", s.keys, title)
	t.Logf("croft trace %s: %v\n%s", title, err, out)
	says, _, _ := strings.Cut(out, "\n")
	return says
}

// followFilm takes one film from a request to Jellyfin, and asks Croft at each
// step where it is.
//
// Sources, read 22 December 2026:
//
//	https://github.com/seerr-team/seerr/tree/18a90b4ed962cc56abc9087e305da5c18a3c7275/server/routes
//	https://github.com/Radarr/Radarr/tree/af772b051ac27a0615c7f8b7f78622b6dc183be0/src/NzbDrone.Core/MediaFiles
func (s *stack) followFilm(t *testing.T) {
	says := func(want string) error {
		if got := s.trace(t, "sintel"); got != want {
			return fmt.Errorf("croft trace says %q, want %q", got, want)
		}
		return nil
	}
	now := func(want string) {
		t.Helper()
		if err := says(want); err != nil {
			t.Error(err)
		}
	}
	// Both of these are only in Jellyfin. One is on the mount and one on disk.
	if got := s.trace(t, "Test Film"); got != testFilmPlays {
		t.Errorf("croft trace says %q, want %q", got, testFilmPlays)
	}
	if got := s.trace(t, "film"); got != "“film” can mean 2 films. Say which one, with its year." {
		t.Errorf("croft trace says %q about a title that fits two films", got)
	}
	now("Croft found nothing called “sintel” in Seerr, Sonarr, Radarr or Jellyfin.")

	var person, request struct{ ID int }
	seerr.must(t, "POST", "/user", object{"email": "guest@example.test", "username": "guest", "password": "rig-only-guest"}, &person)
	guest := seerr
	guest.guest = person.ID
	eventually(t, "Seerr to find the film", func() error {
		return guest.call(t, "POST", "/request", object{"mediaType": "movie", "mediaId": sintel}, &request)
	})
	now("The request for Sintel (2010) is waiting for somebody to approve it in Seerr.")

	seerr.must(t, "POST", fmt.Sprintf("/request/%d/approve", request.ID), nil, nil)
	eventually(t, "Radarr to look for the film", func() error {
		return says("Radarr is looking for Sintel (2010), but hasn't found a download yet.")
	})
	s.searchesAgain(t, "film", "Sintel (2010)", "radarr", radarr, "MoviesSearch")
	now("Radarr is looking for Sintel (2010), but hasn't found a download yet.")

	// With this tag, Radarr sends a client nothing new. It must still follow what
	// the client has, or no_new_downloads would lose it.
	tagClients := func(tags ...any) {
		t.Helper()
		var clients []object
		radarr.must(t, "GET", "/downloadclient", nil, &clients)
		for _, client := range clients {
			client["tags"] = append([]any{}, tags...)
			radarr.must(t, "PUT", fmt.Sprintf("/downloadclient/%v?forceSave=true", client["id"]), client, nil)
		}
	}
	var tags []struct{ ID int }
	radarr.must(t, "POST", "/tag", object{"label": "croft-no-new-downloads"}, nil)
	radarr.must(t, "GET", "/tag", nil, &tags)
	tagClients(tags[0].ID)

	// Nobody has this torrent, so it can't move.
	const release = "Sintel.2010.720p.WEB-DL.x264-RIG.mkv"
	s.addTorrent(t, release, bytes.Repeat([]byte("Nobody has this. "), 1<<16), "movies")
	eventually(t, "Radarr to see the torrent", func() error {
		return errors.Join(radarr.call(t, "POST", "/command", object{"name": "RefreshMonitoredDownloads"}, nil),
			says("The download of Sintel (2010) has a problem."))
	})
	tagClients()
	var torrents []struct{ Hash, Name string }
	if err := qbittorrent.call(t, "GET", "/torrents/info", nil, &torrents); err != nil {
		t.Fatal(err)
	}
	for _, one := range torrents {
		if one.Name == release {
			s.post(t, "/torrents/delete", "application/x-www-form-urlencoded", strings.NewReader("deleteFiles=true&hashes="+one.Hash))
		}
	}

	var films []struct {
		ID   int
		Path string
	}
	radarr.must(t, "GET", fmt.Sprintf("/movie?tmdbId=%d", sintel), nil, &films)
	if len(films) != 1 {
		t.Fatalf("Radarr has %+v", films)
	}
	folder := filepath.Join(s.dir, films[0].Path)      // Radarr's /library is the rig's.
	if err := os.MkdirAll(folder, 0o755); err != nil { //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	s.must(t, "cp", filepath.Join(s.dir, "media/film.mkv"), filepath.Join(folder, "Sintel (2010).mkv"))
	radarr.must(t, "POST", "/command", object{"name": "RescanMovie", "movieId": films[0].ID}, nil)
	eventually(t, "Radarr to find the file", func() error {
		var found []struct{ HasFile bool }
		if err := radarr.call(t, "GET", fmt.Sprintf("/movie?tmdbId=%d", sintel), nil, &found); err != nil {
			return err
		}
		if len(found) != 1 || !found[0].HasFile {
			return errors.New("it has no file yet")
		}
		return nil
	})

	s.jellyfin(t).must(t, "POST", "/Library/Refresh", nil, nil)
	eventually(t, "Jellyfin to list the film", func() error {
		return says("Nothing that Croft checked stops Sintel (2010) from playing in Jellyfin.")
	})
	out, _ := s.command(s.croft, "trace", "--keys", s.keys, "sintel")
	for _, want := range []string{"Seerr passed on the request for Sintel (2010).", "Radarr saved Sintel (2010).", "Jellyfin has Sintel (2010).", "Its file is on disk."} {
		if !strings.Contains(out, want) {
			t.Errorf("croft trace doesn't say %q:\n%s", want, out)
		}
	}
	s.showsOnPages(t)
}

// jellyfin returns Jellyfin's API, with the key that Croft uses.
func (s *stack) jellyfin(t *testing.T) service {
	t.Helper()
	var keys map[string]string
	data, err := os.ReadFile(s.keys)
	if err == nil {
		err = json.Unmarshal(data, &keys)
	}
	if err != nil {
		t.Fatal(err)
	}
	return service{url: jellyfin, header: "Authorization", login: `MediaBrowser Token="` + keys["rig-jellyfin"] + `"`}
}

// pioneer is a series that its makers let anyone share. It ended in 2011, with
// six episodes. Sonarr looks them up on the internet.
const pioneer = 170551

// followSeries gives Sonarr a series, then one of its episodes, and asks Croft
// each time what is missing. It leaves nothing behind for the next test.
//
// Source, read 22 December 2026:
//
//	https://github.com/Sonarr/Sonarr/tree/cab419ade8ac7fcab5bf80394ee492abd35d5f5a/src/Sonarr.Api.V3/Series
func (s *stack) followSeries(t *testing.T) {
	sonarr, player := s.sonarr(t), s.jellyfin(t)
	says := func(want string) error {
		if got := s.trace(t, "pioneer one"); !strings.HasPrefix(got, want) {
			return fmt.Errorf("croft trace says %q, want %q", got, want)
		}
		return nil
	}
	if err := says("Croft found nothing called “pioneer one” in Seerr, Sonarr, Radarr or Jellyfin."); err != nil {
		t.Error(err)
	}

	var profiles []struct{ ID int }
	sonarr.must(t, "GET", "/qualityprofile", nil, &profiles)
	var known []object
	eventually(t, "Sonarr to look up the series", func() error {
		err := sonarr.call(t, "GET", fmt.Sprintf("/series/lookup?term=tvdb:%d", pioneer), nil, &known)
		if err == nil && len(known) != 1 {
			err = fmt.Errorf("found %d", len(known))
		}
		return err
	})
	wanted := known[0]
	wanted["qualityProfileId"], wanted["rootFolderPath"], wanted["seasonFolder"], wanted["monitored"] = profiles[0].ID, "/library/tv", true, true
	wanted["addOptions"] = object{"monitor": "all", "searchForMissingEpisodes": false}
	var added struct {
		ID   int
		Path string
	}
	sonarr.must(t, "POST", "/series", wanted, &added)
	// Not in a cleanup, because the calls end with the test.
	defer func() { sonarr.must(t, "DELETE", fmt.Sprintf("/series/%d?deleteFiles=true", added.ID), nil, nil) }()
	eventually(t, "Sonarr to look for the series", func() error {
		return says("Sonarr is looking for Pioneer One (2010), but hasn't found a download yet.")
	})

	folder := filepath.Join(s.dir, added.Path, "Season 1") // Sonarr's /library is the rig's.
	if err := os.MkdirAll(folder, 0o755); err != nil {     //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	s.must(t, "cp", filepath.Join(s.dir, "media/film.mkv"), filepath.Join(folder, "Pioneer One - S01E01 - Earthfall.mkv"))
	sonarr.must(t, "POST", "/command", object{"name": "RescanSeries", "seriesId": added.ID}, nil)
	library := url.Values{"name": {"Shows"}, "collectionType": {"tvshows"}, "paths": {"/library/tv"}, "refreshLibrary": {"false"}}
	player.must(t, "POST", "/Library/VirtualFolders?"+library.Encode(), object{"LibraryOptions": object{"EnableInternetProviders": false}}, nil)
	defer func() { player.must(t, "DELETE", "/Library/VirtualFolders?name=Shows&refreshLibrary=false", nil, nil) }()
	player.must(t, "POST", "/Library/Refresh", nil, nil)
	const missing = "5 of 6 episodes of Pioneer One (2010) are missing. Sonarr is looking for S1 E"
	eventually(t, "Sonarr to find the episode, and Jellyfin the series", func() error {
		if err := says(missing); err != nil {
			return err
		}
		out, _ := s.command(s.croft, "trace", "--keys", s.keys, "--kind", "tv", "pioneer one")
		for _, want := range []string{"Jellyfin has Pioneer One (2010).", "S1 E2 The Man From Mars: Nothing found yet", "S1 E6 War of the World: Nothing found yet"} {
			if !strings.Contains(out, want) {
				return fmt.Errorf("croft trace doesn't say %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "Earthfall") {
			return fmt.Errorf("croft trace names an episode that is here:\n%s", out)
		}
		return nil
	})
	listed, text := s.requests(t)
	if one := listed["tv Pioneer One"]; one.Health != "warning" || one.Line != "5 episodes missing" || !one.Waiting {
		t.Errorf("the page doesn't say that five episodes are missing: %s", text)
	}
	s.searchesAgain(t, "tv", "Pioneer One (2010)", "sonarr", sonarr, "MissingEpisodeSearch")
}

// searchesAgain does what the "Search again" button does, and asks the app how
// often it searched. Both apps call a command the same.
//
// Sources, read 22 December 2026:
//
//	https://github.com/Radarr/Radarr/tree/af772b051ac27a0615c7f8b7f78622b6dc183be0/src/Radarr.Api.V3/Commands
//	https://github.com/Sonarr/Sonarr/tree/cab419ade8ac7fcab5bf80394ee492abd35d5f5a/src/Sonarr.Api.V3/Commands
func (s *stack) searchesAgain(t *testing.T, kind, title, app string, api service, command string) {
	t.Helper()
	searches := func() (n int) {
		eventually(t, app+" to finish its searches", func() error {
			var all []struct{ Name, Status string }
			if err := api.call(t, "GET", "/command", nil, &all); err != nil {
				return err
			}
			n = 0
			for _, one := range all {
				if one.Name != command {
					continue
				}
				if n++; one.Status != "completed" {
					return fmt.Errorf("%s is %s", command, one.Status)
				}
			}
			return nil
		})
		return n
	}
	p := s.opens(t)
	var journey struct{ Search string }
	ask, err := json.Marshal(object{"kind": kind, "title": title})
	if err != nil {
		t.Fatal(err)
	}
	status, text := p.ask(t, "POST", "/api/request", p.address, string(ask))
	if err := json.Unmarshal([]byte(text), &journey); err != nil || status != 200 || !strings.HasPrefix(journey.Search, "rig-"+app+"/") {
		t.Fatalf("the page can't search for %s: %d %s, %v", title, status, text, err)
	}
	before := searches()
	p.does(t, "search", journey.Search)
	if n := searches() - before; n != 1 {
		t.Errorf("%s searched %d times for one yes, want 1", app, n)
	}
}

// A listed item is one line of the Requests page.
type listed struct {
	Kind, Title, Health, Line, Added string
	Waiting                          bool
}

// requests asks for the list on the Requests page, by the kind and the title.
func (s *stack) requests(t *testing.T) (map[string]listed, string) {
	t.Helper()
	return s.requestsBut(t, "")
}

// requestsBut is for a stack with an app that Croft can't ask. why is what the page says about it.
func (s *stack) requestsBut(t *testing.T, why string) (map[string]listed, string) {
	t.Helper()
	p := s.opens(t)
	var answer struct {
		Why   string
		Items []listed
	}
	status, text := p.ask(t, "GET", "/api/requests", "", "")
	if err := json.Unmarshal([]byte(text), &answer); err != nil || status != 200 || answer.Why != why {
		t.Fatalf("the requests: %d %s, %v", status, text, err)
	}
	items := map[string]listed{}
	for _, one := range answer.Items {
		items[one.Kind+" "+one.Title] = one
	}
	return items, text
}

// showsOnPages looks for the film on the Requests page, and tries the keys that
// Croft found on the real apps.
func (s *stack) showsOnPages(t *testing.T) {
	t.Helper()
	items, text := s.requests(t)
	if film := items["film Sintel"]; film.Health != "ok" || film.Waiting || film.Added == "" {
		t.Errorf("the requests don't have Sintel, which is in Jellyfin, and when it was added: %s", text)
	}
	p := s.opens(t)
	var settings struct {
		Keys []struct{ App, Pack, State string }
	}
	status, text := p.ask(t, "GET", "/api/settings", "", "")
	if err := json.Unmarshal([]byte(text), &settings); err != nil || status != 200 {
		t.Fatalf("the settings: %d %s, %v", status, text, err)
	}
	for _, k := range settings.Keys {
		if k.Pack == "radarr" && k.State != "found" {
			t.Errorf("the key for %s is %s, want found", k.App, k.State)
		}
	}
}
