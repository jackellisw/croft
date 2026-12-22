package packs_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
)

// These sessions follow the apps' source code and API documents, which the
// packs link to. Each has a user and an address, and Croft must pass on neither.
const (
	privateBit = `"UserName":"a-private-name","RemoteEndPoint":"198.51.100.9"`
	browsing   = `{` + privateBit + `,"DeviceName":"Idle","PlayState":{}}`
	directTV   = `{` + privateBit + `,"DeviceName":"Living room TV","Client":"Android TV","PlayState":{"PlayMethod":"DirectPlay"},
		"NowPlayingItem":{"Name":"Sintel","ProductionYear":2010,"MediaType":"Video"}}`
	directBrowser = `{` + privateBit + `,"DeviceName":"Firefox","PlayState":{"PlayMethod":"DirectStream"},
		"NowPlayingItem":{"Name":"Pilot","SeriesName":"A Show","MediaType":"Video"}}`
	convertedPhone = `{` + privateBit + `,"DeviceName":"Phone","PlayState":{"PlayMethod":"Transcode"},
		"TranscodingInfo":{"Container":"ts","TranscodeReasons":["AudioCodecNotSupported","SomethingNew"]},
		"NowPlayingItem":{"Name":"Sintel","ProductionYear":2010,"MediaType":"Video"}}`
	rebuilt = `{` + privateBit + `,"DeviceName":"Tablet","PlayState":{"PlayMethod":"DirectStream"},
		"TranscodingInfo":{"Container":"mp4","TranscodeReasons":["ContainerNotSupported"]},
		"NowPlayingItem":{"Name":"Sintel","ProductionYear":2010,"MediaType":"Video"}}`
	song = `{` + privateBit + `,"DeviceName":"Speaker","PlayState":{"PlayMethod":"DirectPlay"},"NowPlayingItem":{"Name":"A Song","MediaType":"Audio"}}`

	plexPrivate = `"User":{"id":"1","title":"a-private-name"},"Player":{"address":"198.51.100.9","title":"TITLE","product":"Plex Web"}`
	plexDirect  = `{"type":"movie","title":"Sintel","year":2010,` + plexPrivate + `,"Media":[{"Part":[{"decision":"directplay"}]}]}`
	plexBurn    = `{"type":"episode","grandparentTitle":"A Show","title":"Pilot","year":2010,` + plexPrivate + `,"Media":[{"Part":[{"decision":"transcode"}]}],
		"TranscodeSession":{"key":"/transcode/sessions/x","videoDecision":"transcode","audioDecision":"copy","subtitleDecision":"burn"}}`
	plexMusic = `{"type":"track","title":"A Song",` + plexPrivate + `,"Media":[{"Part":[{"decision":"directplay"}]}]}`
)

func TestWhatPlays(t *testing.T) {
	play := func(app, device, title string, way engine.Manner, why ...string) engine.Play {
		return engine.Play{Container: strings.ToLower(app), App: app, Device: device, Title: title, Way: way, Why: why}
	}
	sessions := "[" + strings.Join([]string{browsing, directTV, directBrowser, convertedPhone, rebuilt, song}, ",") + "]"
	both := func(app string) []engine.Play {
		return []engine.Play{
			play(app, "Living room TV", "Sintel (2010)", engine.Direct),
			play(app, "Firefox", "A Show: Pilot", engine.Direct),
			play(app, "Phone", "Sintel (2010)", engine.Converted, "It can't play this sound format", "Reason: SomethingNew"),
			play(app, "Tablet", "Sintel (2010)", engine.Converted, "It can't open this kind of file"),
		}
	}
	same := func(body string) http.HandlerFunc {
		return answers("", map[string]string{"/Sessions": body})
	}
	tests := []struct {
		id, image string
		app       http.HandlerFunc
		want      []engine.Play
	}{
		{"jellyfin", "ghcr.io/linuxserver/jellyfin", same(sessions), both("Jellyfin")},
		{"jellyfin", "ghcr.io/linuxserver/jellyfin", same("[" + browsing + "]"), nil},
		{"emby", "ghcr.io/linuxserver/emby", same(sessions), both("Emby")},
		{"plex", plexImage, plex(t, map[string]string{"/status/sessions": plexList(strings.Replace(plexDirect, "TITLE", "TV", 1) + "," + strings.Replace(plexBurn, "TITLE", "198.51.100.9", 1) + "," + plexMusic)}), []engine.Play{
			play("Plex", "TV", "Sintel (2010)", engine.Direct),
			play("Plex", "Plex Web", "A Show: Pilot", engine.Converted, "Its subtitles are drawn into the picture", "Its picture is converted"),
		}},
		{"plex", plexImage, plex(t, nil), nil},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			w := world{
				ports: map[string]int{tt.id: fake(t, "127.7.3.4", 0, false, tt.app)},
				keys:  map[string]string{tt.id: plexKey},
				boxes: []m{box(tt.id, tt.image, "media", "127.7.3.4")},
			}
			report, err := engine.Check(t.Context(), w.config(t))
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Plays)+len(tt.want) > 0 && !reflect.DeepEqual(report.Plays, tt.want) {
				t.Errorf("got  %+v\nwant %+v", report.Plays, tt.want)
			}
		})
	}
}
