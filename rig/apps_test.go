//go:build rig

package rig

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// None of these is a real secret. They exist only while the rig runs. rigKey has
// a letter, as real keys do. Bazarr turns one of only digits into a number.
const (
	rigKey      = "0000000000000000000000000000000a"
	sabnzbdKey  = "00000000000000000000000000000002"
	rigUser     = "rig"
	rigPassword = "rig-only"
)

// SABnzbd refuses to answer to a name that isn't in host_whitelist. It makes
// its usual categories the first time a person opens its pages, so the rig has
// to write them.
const sabnzbdSettings = `[misc]
api_key = ` + sabnzbdKey + `
nzb_key = 00000000000000000000000000000003
port = 8080
host_whitelist = sabnzbd, localhost
download_dir = /downloads/incomplete
complete_dir = /downloads/complete
[categories]
[[*]]
order = 0
pp = 3
script = None
priority = 0
[[movies]]
order = 1
[[tv]]
order = 2
`

// A service is one app's API, as the rig sees it.
type service struct {
	url, header, login string
	// guest is the ID of the person in Seerr to act for, instead of the owner.
	guest int
}

func withKey(url, key string) service { return service{url: url, header: "X-Api-Key", login: key} }

var (
	radarr   = withKey("http://127.0.0.1:17878/api/v3", rigKey)
	prowlarr = withKey("http://127.0.0.1:19696/api/v1", rigKey)
	seerr    = withKey("http://127.0.0.1:15055/api/v1", rigKey)
)

// connect does what a person does after starting the apps: it links them.
//
// Sources, read 22 December 2026:
//
//	https://github.com/Radarr/Radarr/tree/af772b051ac27a0615c7f8b7f78622b6dc183be0/src/Radarr.Api.V3
//	https://github.com/Prowlarr/Prowlarr/tree/b0b5774bf3bd594d0fb2dcd151495b5d034920ef/src/Prowlarr.Api.V1
//	https://github.com/seerr-team/seerr/blob/18a90b4ed962cc56abc9087e305da5c18a3c7275/seerr-api.yml
func (s *stack) connect(t *testing.T) {
	t.Helper()
	serveIndexer(t)
	sonarr := s.sonarr(t)
	for name, app := range map[string]service{"Radarr": radarr, "Sonarr": sonarr, "Prowlarr": prowlarr} {
		eventually(t, name+" to start", func() error { return app.call(t, "GET", "/system/status", nil, nil) })
	}
	radarr.must(t, "POST", "/rootfolder", object{"path": "/library/films"}, nil)
	sonarr.must(t, "POST", "/rootfolder", object{"path": "/library/tv"}, nil)
	eventually(t, "Radarr to accept SABnzbd", func() error {
		return radarr.call(t, "POST", "/downloadclient", sabnzbdClient("movieCategory", "movies"), nil)
	})
	sonarr.must(t, "POST", "/downloadclient", sabnzbdClient("tvCategory", "tv"), nil)
	s.share(t)

	prowlarr.must(t, "POST", "/indexer", newznab(t), nil)
	prowlarr.must(t, "POST", "/applications", application("Radarr", "http://radarr:7878", rigKey), nil)
	prowlarr.must(t, "POST", "/applications", application("Sonarr", "http://sonarr:8989", sonarr.login), nil)

	// The first login makes the owner's account, and links Jellyfin.
	eventually(t, "Seerr to start", func() error {
		return seerr.call(t, "POST", "/auth/jellyfin", object{
			"username": rigUser, "password": rigPassword, "email": "rig@example.test",
			"hostname": "jellyfin", "port": 8096, "useSsl": false, "urlBase": "", "serverType": 2,
		}, nil)
	})
	seerr.must(t, "POST", "/settings/initialize", nil, nil)
	seerr.must(t, "POST", "/settings/radarr", seerrServer("Radarr", "radarr", 7878, rigKey, "/library/films"), nil)
	seerr.must(t, "POST", "/settings/sonarr", seerrServer("Sonarr", "sonarr", 8989, sonarr.login, "/library/tv"), nil)

	// Prowlarr passes the indexer on, and then the apps look at their own health again.
	for name, app := range map[string]service{"Radarr": radarr, "Sonarr": sonarr, "Prowlarr": prowlarr} {
		eventually(t, name+" to report no errors", func() error {
			if name != "Prowlarr" {
				var indexers []object
				if err := app.call(t, "GET", "/indexer", nil, &indexers); err != nil || len(indexers) == 0 {
					return errors.Join(err, errors.New("it has no indexer yet"))
				}
			}
			var health []struct{ Source, Type, Message string }
			err := app.call(t, "GET", "/health", nil, &health)
			for _, h := range health {
				if h.Type == "error" {
					err = errors.Join(err, fmt.Errorf("%s: %s", h.Source, h.Message))
				}
			}
			return err
		})
	}
}

// sonarr returns Sonarr's API. Sonarr makes up its key when it first starts.
func (s *stack) sonarr(t *testing.T) service {
	t.Helper()
	return withKey("http://127.0.0.1:18989/api/v3", madeKey(t, filepath.Join(s.dir, "config/sonarr/config.xml")))
}

// madeKey reads the key that Sonarr or Radarr made up, once it is there.
func madeKey(t *testing.T, file string) string {
	t.Helper()
	var settings struct{ ApiKey string } //nolint:revive // The apps' name for it.
	eventually(t, "a key in "+file, func() error {
		data, err := os.ReadFile(file) //nolint:gosec // Only the tests choose the file.
		if err != nil {
			return err
		}
		if err := xml.Unmarshal(data, &settings); err != nil {
			return err
		}
		if settings.ApiKey == "" {
			return errors.New("there is no key yet")
		}
		return nil
	})
	return settings.ApiKey
}

type object = map[string]any

func fields(values object) []object {
	var list []object
	for name, value := range values {
		list = append(list, object{"name": name, "value": value})
	}
	return list
}

func sabnzbdClient(categoryField, category string) object {
	return object{
		"name": "SABnzbd", "enable": true, "protocol": "usenet", "priority": 1,
		"implementation": "Sabnzbd", "configContract": "SabnzbdSettings",
		"fields": fields(object{"host": "sabnzbd", "port": 8080, "apiKey": sabnzbdKey, categoryField: category}),
	}
}

func application(name, url, key string) object {
	return object{
		"name": name, "syncLevel": "fullSync", "implementation": name, "configContract": name + "Settings",
		"fields": fields(object{"prowlarrUrl": "http://prowlarr:9696", "baseUrl": url, "apiKey": key}),
	}
}

func seerrServer(name, host string, port int, key, folder string) object {
	server := object{
		"name": name, "hostname": host, "port": port, "apiKey": key, "useSsl": false, "baseUrl": "",
		"activeProfileId": 1, "activeProfileName": "Any", "activeDirectory": folder,
		"is4k": false, "isDefault": true, "syncEnabled": false, "preventSearch": false,
	}
	if name == "Radarr" {
		server["minimumAvailability"] = "released"
	} else {
		server["enableSeasonFolders"] = true
	}
	return server
}

// newznab fills in Prowlarr's own form for an indexer.
func newznab(t *testing.T) object {
	t.Helper()
	var forms []object
	prowlarr.must(t, "GET", "/indexer/schema", nil, &forms)
	for _, form := range forms {
		if form["name"] != "Generic Newznab" {
			continue
		}
		form["name"], form["enable"], form["appProfileId"] = "Rig", true, 1
		for _, f := range form["fields"].([]any) {
			switch field := f.(object); field["name"] {
			case "baseUrl":
				field["value"] = "http://indexer.rig" + indexerPort
			case "apiKey":
				field["value"] = "rig"
			}
		}
		return form
	}
	t.Fatal("Prowlarr has no form for a Newznab indexer")
	return nil
}

const indexerPort = ":18999"

// serveIndexer answers like a usenet indexer that knows one film and one episode.
// It follows https://newznab.readthedocs.io/en/latest/misc/api/.
func serveIndexer(t *testing.T) {
	t.Helper()
	const caps = `<?xml version="1.0" encoding="UTF-8"?>
<caps><limits max="100" default="50"/>
<searching><search available="yes" supportedParams="q"/><tv-search available="yes" supportedParams="q,season,ep"/><movie-search available="yes" supportedParams="q"/></searching>
<categories><category id="2000" name="Movies"><subcat id="2040" name="HD"/></category><category id="5000" name="TV"><subcat id="5040" name="HD"/></category></categories></caps>`
	item := func(title string, category int) string {
		return fmt.Sprintf(`<item><title>%[1]s</title><guid>http://indexer.rig/%[2]d</guid><link>http://indexer.rig/%[2]d.nzb</link><pubDate>%[3]s</pubDate>
<enclosure url="http://indexer.rig/%[2]d.nzb" length="1000000000" type="application/x-nzb"/>
<newznab:attr name="category" value="%[4]d"/><newznab:attr name="category" value="%[2]d"/><newznab:attr name="size" value="1000000000"/></item>`,
			title, category, time.Now().UTC().Format(time.RFC1123Z), category/1000*1000)
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		if r.URL.Query().Get("t") == "caps" {
			_, _ = io.WriteString(w, caps)
			return
		}
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><rss version="2.0" xmlns:newznab="http://www.newznab.com/DTD/2010/feeds/attributes/"><channel>`+
			item("Rig.Film.2020.1080p.WEB-DL.x264-RIG", 2040)+item("Rig.Show.S01E01.1080p.WEB-DL.x264-RIG", 5040)+`</channel></rss>`)
	})}
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", indexerPort)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
}

func (a service) must(t *testing.T, method, path string, body, into any) {
	t.Helper()
	if err := a.call(t, method, path, body, into); err != nil {
		t.Fatal(err)
	}
}

func (a service) call(t *testing.T, method, path string, body, into any) error {
	var data bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&data).Encode(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(t.Context(), method, a.url+path, &data)
	if err != nil {
		return err
	}
	if a.header != "" {
		req.Header.Set(a.header, a.login)
	}
	if a.guest != 0 {
		req.Header.Set("X-API-User", strconv.Itoa(a.guest))
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	answer, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s %s: %s %.600s", method, strings.TrimPrefix(a.url, "http://")+path, res.Status, answer)
	}
	if into == nil {
		return nil
	}
	return json.Unmarshal(answer, into)
}
