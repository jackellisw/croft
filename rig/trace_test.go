//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	now("Croft found no film called “sintel” in Seerr, Radarr or Jellyfin.")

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

	var keys map[string]string
	data, err := os.ReadFile(s.keys)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	service{url: jellyfin, header: "Authorization", login: `MediaBrowser Token="` + keys["rig-jellyfin"] + `"`}.must(t, "POST", "/Library/Refresh", nil, nil)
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

// showsOnPages asks a real Radarr for the list on the Films page, and tries the
// keys that Croft found on the real apps.
func (s *stack) showsOnPages(t *testing.T) {
	t.Helper()
	p := s.opens(t)
	var films struct {
		Why   string
		Films []struct{ Title, Health, Added string }
	}
	status, text := p.ask(t, "GET", "/api/films", "", "")
	if err := json.Unmarshal([]byte(text), &films); err != nil || status != 200 || films.Why != "" {
		t.Fatalf("the films: %d %s, %v", status, text, err)
	}
	if !slices.ContainsFunc(films.Films, func(f struct{ Title, Health, Added string }) bool {
		return f.Title == "Sintel" && f.Health == "ok" && f.Added != ""
	}) {
		t.Errorf("the films don't have Sintel, with its file and when it was added: %s", text)
	}
	var settings struct {
		Keys []struct{ App, Pack, State string }
	}
	status, text = p.ask(t, "GET", "/api/settings", "", "")
	if err := json.Unmarshal([]byte(text), &settings); err != nil || status != 200 {
		t.Fatalf("the settings: %d %s, %v", status, text, err)
	}
	for _, k := range settings.Keys {
		if k.Pack == "radarr" && k.State != "found" {
			t.Errorf("the key for %s is %s, want found", k.App, k.State)
		}
	}
}
