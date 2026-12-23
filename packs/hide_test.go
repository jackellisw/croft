package packs_test

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/hide"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/packs"
)

// These have the forms that real apps use. Every secret in them is made up, and
// has "made" and "up" in it, or is in the list.
func TestSecretsInRealForms(t *testing.T) {
	for _, tt := range []struct {
		line  string
		leaks []string
		keeps string
	}{
		{line: `[Warn] Newznab: Request failed: https://api.example.com/api?t=search&cat=2000&apikey=MADEup12&q=x`, leaks: []string{"example", "MADE"}, keeps: "[Warn] Newznab: Request failed: https://"},
		{line: `[Error] RealDebrid: 401 for https://sgp1.download.example-debrid.com/d/MADEUP12/A.Film.2020.mkv`, leaks: []string{"example", "MADE"}, keeps: "[Error]"},
		{line: `GET /library/sections?X-Plex-Token=made-up_12&X-Plex-Product=Web 200`, keeps: "/library/sections"},
		{line: `Jellyfin request: Authorization: MediaBrowser Client="made", Device="up", Token="made0up1"`, keeps: "Jellyfin request"},
		{line: `X-Emby-Authorization: Emby UserId="made", Token="up"`},
		{line: `{"mediaServerApiKey":"made+up=/12","plexToken":"made","hostname":"films"}`, keeps: `"hostname":"films"`},
		{line: `set-cookie: connect.sid=s%3Amade.up; Path=/; HttpOnly`},
		{line: `qBittorrent: WebAPI login success. IP: 10.0.0.4, SID=madeup12`, keeps: "10.0.0.4"},
		{line: `The WebUI administrator password was not set. A temporary password is provided for this session: made4up7x`, keeps: "The WebUI administrator password was not set"},
		{line: `http://tracker.example.org:2710/made12up/announce?passkey=madeup`, leaks: []string{"example"}},
		{line: `Endpoint = 81.2.69.142:51820`, leaks: []string{"81.2"}, keeps: ":51820"},
		{line: `INFO [ip getter] Public IP address is 81.2.69.142 (Somewhere)`, leaks: []string{"81.2"}, keeps: "INFO [ip getter] Public IP address is"},
		{line: `INFO [wireguard] PrivateKey: yAnz5TF+lXXJte14tji3zlMNq/hd2rYUIgJBgB3fBmk=`, leaks: []string{"yAnz"}},
		{line: `OPENVPN_USER=made OPENVPN_PASSWORD=up`},
		{line: `PLEX_CLAIM=claim-madeupmadeup12`},
		// How somebody signs in at Plex, and what a server says about it.
		{line: `claim-madeup_-12 was refused`, keeps: "was refused"},
		{line: `POST http://plex:32400/myplex/claim?token=claim-madeup_-12 400`, keeps: "http://plex:32400/myplex/claim"},
		{line: `POST /myplex/claim?token%3Dclaim-madeup_-12`, keeps: "/myplex/claim"},
		{line: `{"token":"claim-madeup_-12","expires":240}`, keeps: `"expires":240`},
		{line: `{"id":1234,"code":"madeup0madeup0madeup0made","expiresIn":1800,"authToken":"madeup_-madeup_-1234"}`, keeps: `"expiresIn":1800`},
		{line: `https://app.plex.tv/auth/#!?clientID=madeup&code=madeup0madeup0madeup0made`, leaks: []string{"clientID"}},
		{line: `<User id="1" authToken="madeup_-madeup_-1234" title="x"/>`, keeps: `title="x"`},
		{line: `<Preferences PlexOnlineToken="madeup_-madeup_-1234" PlexOnlineMail="made@up.example" FriendlyName="x"/>`, leaks: []string{"example"}, keeps: `FriendlyName="x"`},
		{line: `Signed in with xK3_mAdE-9uP2wQ7Lz5T.`, leaks: []string{"xK3", "mAdE", "9uP2"}, keeps: "Signed in with"},
		{line: `Signed in with xK3mAdE9uP2wQ7Lz5TrB.`, leaks: []string{"xK3", "mAdE", "9uP2"}, keeps: "Signed in with"},
		{line: `postgresql://made:up@postgres:5432/radarr?sslmode=disable`, keeps: "postgres:5432/radarr"}, //nolint:gosec // The password is made up.
		{line: `Host=postgres;Username=made;Password=made;up;Database=radarr`, leaks: []string{"made"}, keeps: "Host=postgres"},
		{line: `webdav remote: user = made, pass = madeup_obscured`},
		{line: `Notifying https://discord.com/api/webhooks/123456789/madeup-madeup`, leaks: []string{"1234"}, keeps: "Notifying"},
		{line: `telegram: https://api.telegram.org/bot123456:madeup/sendMessage`, leaks: []string{"1234"}},
		{line: `Trakt: {"access_token":"madeup","refresh_token":"madeup","expires_in":7200}`, keeps: `"expires_in":7200`},
		{line: `smtp: 535 rejected for made.up@example.com`, leaks: []string{"example"}, keeps: "smtp: 535 rejected for"},
		{line: `Failed login for user 'made up' from 81.2.69.142`, leaks: []string{"81.2"}},
	} {
		got := (*hide.Hider)(nil).Text(tt.line)
		for _, leak := range append(tt.leaks, "made", "madeup") {
			if strings.Contains(got, leak) {
				t.Errorf("%q still has %q", got, leak)
			}
		}
		if !strings.Contains(got, tt.keeps) {
			t.Errorf("%q lost %q", got, tt.keeps)
		}
	}
}

// Croft asks the apps for the names of the services that a person pays for, so
// that a log for an agent doesn't have them.
func TestLogsNameNoService(t *testing.T) {
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	known, err := packs.Known()
	if err != nil {
		t.Fatal(err)
	}
	const log = "Search on My Own Site failed\nmy-own-site gave 429\nTrying DS instead\nnews.eweka.nl:563 closed\nEweka is slow\nFrugal Usenet is slow\nSent to Radarr\n"
	for _, tt := range []struct {
		name, answer string
		status       int
		want         []string
	}{
		{"it answers", `[
			{"id":1,"name":"My Own Site","enable":true,"fields":[{"name":"baseUrl","value":"https://api.ownsite.example.com"}]},
			{"id":2,"name":"DS","enable":true,"fields":[]},
			{"id":3,"name":"Radarr","enable":true,"fields":[{"name":"baseUrl","value":"http://radarr:7878"}]}]`, 200, []string{
			"Search on [service 1] failed", "[service 1] gave 429", "Trying [service 2] instead", "[service]:563 closed", "[service] is slow", "[service] is slow", "Sent to Radarr",
		}},
		{"it doesn't answer", "", 500, []string{
			"Search on My Own Site failed", "my-own-site gave 429", "Trying DS instead", "[service]:563 closed", "[service] is slow", "[service] is slow", "Sent to Radarr",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/indexer" || r.Header.Get("X-Api-Key") != "0123456789abcdef" {
					t.Errorf("Croft asked %s %s", r.Method, r.URL)
				}
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.answer)
			}))
			t.Cleanup(app.Close)
			port := app.Listener.Addr().(*net.TCPAddr).Port
			cfg := engine.Config{
				Packs: all, Known: known, Keys: map[string]string{"prowlarr": "0123456789abcdef"},
				Docker:     docker.New(oneContainer(t, "prowlarr", "lscr.io/linuxserver/prowlarr", 9696, port, log)),
				HostMounts: func() ([]mounts.Entry, error) { return nil, nil },
			}
			got, err := engine.Logs(t.Context(), cfg, "prowlarr", 20)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("got %v\n%q, want\n%q", err, got, tt.want)
			}
		})
	}
}

// oneContainer pretends to be a Docker with one container, whose port leads to
// one on this machine. It returns the socket.
func oneContainer(t *testing.T, name, image string, inside, outside int, log string) string {
	t.Helper()
	mux := http.NewServeMux()
	container := map[string]any{
		"Id": name, "Name": "/" + name, "State": map[string]any{"Running": true, "Pid": 1}, "Config": map[string]any{"Image": image},
		"HostConfig":      map[string]any{"NetworkMode": "media"},
		"NetworkSettings": map[string]any{"Ports": map[string]any{strconv.Itoa(inside) + "/tcp": []map[string]any{{"HostIp": "127.0.0.1", "HostPort": strconv.Itoa(outside)}}}},
	}
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]any{container})
	})
	mux.HandleFunc("GET /containers/"+name+"/json", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(container)
	})
	mux.HandleFunc("GET /containers/"+name+"/logs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(binary.BigEndian.AppendUint32([]byte{1, 0, 0, 0}, uint32(len(log)))) //nolint:gosec // The text is short.
		_, _ = io.WriteString(w, log)
	})
	socket := filepath.Join(t.TempDir(), "docker.sock")
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(mux)
	server.Listener = l
	server.Start()
	t.Cleanup(server.Close)
	return socket
}
