package packs_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/history"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/packs"
)

// A subtitler is a pretend Bazarr. It keeps settings the way save_settings in the
// source that its pack links does.
type subtitler struct {
	general, sonarr, radarr m
	auth                    m
	profiles                []any
	languages               []string
	posts                   []url.Values
	// deaf means that it answers as if it had saved something, but didn't.
	deaf bool
}

// subtitles adds a Bazarr to the pretend stack.
func (s *freshStack) subtitles(t *testing.T, ip string) *subtitler {
	t.Helper()
	b := &subtitler{
		general:  m{"use_sonarr": false, "use_radarr": false, "enabled_providers": []any{}, "movie_default_enabled": false, "serie_default_enabled": false},
		sonarr:   m{"ip": "127.0.0.1", "port": 8989, "base_url": "/", "ssl": false, "apikey": ""},
		radarr:   m{"ip": "127.0.0.1", "port": 7878, "base_url": "/", "ssl": false, "apikey": ""},
		auth:     m{"type": nil, "username": "", "password": "", "apikey": "bazarr-key"},
		profiles: []any{},
	}
	s.world.files["croft-bazarr"] = "bazarr-key"
	s.world.ports["bazarr"] = fake(t, ip, 0, false, func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls = append(s.calls, "bazarr "+r.Method+" "+r.URL.Path)
		if r.URL.Path == "/bazarr.log" && b.auth["type"] == nil {
			return
		}
		if r.Header.Get("X-API-KEY") != "bazarr-key" {
			reply(w, 401, nil)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/system/languages/profiles":
			reply(w, 200, b.profiles)
		case "GET /api/system/settings":
			reply(w, 200, m{"general": b.general, "sonarr": b.sonarr, "radarr": b.radarr, "auth": b.auth})
		case "POST /api/system/settings":
			if err := r.ParseForm(); err != nil || len(r.PostForm) == 0 {
				t.Errorf("Bazarr got no web form: %v", err)
			}
			b.posts = append(b.posts, r.PostForm)
			if !b.deaf {
				b.save(t, r.PostForm)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			reply(w, 404, nil)
		}
	})
	c := box("croft-bazarr", "ghcr.io/linuxserver/bazarr:1", "media", ip)
	c["Mounts"] = []m{{"Source": "/nowhere/croft-bazarr", "Destination": "/config"}}
	s.world.boxes = append(s.world.boxes, c)
	s.look = s.world.config(t)
	return b
}

func (b *subtitler) save(t *testing.T, form url.Values) {
	if codes := form["languages-enabled"]; len(codes) > 0 {
		b.languages = codes
	}
	if text := form.Get("languages-profiles"); text != "" {
		b.profiles = nil // Bazarr forgets the ones that aren't in the list.
		if err := json.Unmarshal([]byte(text), &b.profiles); err != nil {
			t.Errorf("Bazarr can't read %s", text)
		}
	}
	for name, values := range form {
		parts := strings.Split(name, "-")
		if parts[0] != "settings" {
			continue
		}
		section := map[string]m{"general": b.general, "sonarr": b.sonarr, "radarr": b.radarr, "auth": b.auth}[parts[1]]
		if _, known := section[parts[2]]; !known && !strings.HasSuffix(parts[2], "_profile") {
			t.Errorf("Bazarr has no setting %s", name)
		}
		var value any
		switch text := values[0]; {
		case parts[2] == "enabled_providers":
			value = values
		case text == "true" || text == "false":
			value = text == "true"
		default:
			if json.Unmarshal([]byte(text), &value) != nil {
				value = text
			}
		}
		section[parts[2]] = value
	}
}

const subtitleApps = "sonarr, radarr, prowlarr, sabnzbd, bazarr"

func TestBazarrIsConnected(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 7)
	b := s.subtitles(t, "127.44.7.9")
	stack, work := s.work(t, subtitleApps, nil, nil)
	if left := strings.Join(work.Finish, "\n"); strings.Contains(left, "Bazarr") {
		t.Errorf("Croft leaves this to the person: %s", left)
	}
	var says []string
	for _, step := range work.Steps {
		if step.Container == "croft-bazarr" && step.Do == engine.Add {
			says = append(says, step.Say())
		}
	}
	want := []string{"Add English subtitles to Bazarr, once it answers.", "Add Sonarr to Bazarr, once both answer.", "Add Radarr to Bazarr, once both answer."}
	if !slices.Equal(says, want) {
		t.Errorf("the plan says %q, want %q", says, want)
	}
	if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(out.Left) > 0 {
		t.Fatalf("got %+v", out)
	}
	if b.general["use_sonarr"] != true || b.sonarr["ip"] != "sonarr" || b.sonarr["port"] != 8989.0 || b.sonarr["apikey"] != "sonarr-key" || b.sonarr["ssl"] != false {
		t.Errorf("Bazarr has %v and %v", b.general, b.sonarr)
	}
	if b.general["use_radarr"] != true || b.radarr["ip"] != "radarr" || b.radarr["port"] != 7878.0 || b.radarr["apikey"] != "radarr-key" {
		t.Errorf("Bazarr has %v and %v", b.general, b.radarr)
	}
	if !slices.Equal(b.languages, []string{"en"}) || len(b.profiles) != 1 || b.general["movie_default_profile"] != 1.0 || b.general["serie_default_profile"] != 1.0 ||
		b.general["movie_default_enabled"] != true || b.general["serie_default_enabled"] != true {
		t.Errorf("Bazarr has the languages %q, %v and %v", b.languages, b.profiles, b.general)
	}
	if sources, _ := b.general["enabled_providers"].([]string); !slices.Equal(sources, []string{"yifysubtitles", "tvsubtitles", "subtitlecat"}) {
		t.Errorf("Bazarr looks in %v", b.general["enabled_providers"])
	}

	t.Run("a second time", func(t *testing.T) {
		b.posts = nil
		if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked || len(out.Left) > 0 || len(b.posts) > 0 {
			t.Errorf("got %+v, and Bazarr got %v", out, b.posts)
		}
	})

	t.Run("without Radarr", func(t *testing.T) {
		text, err := stack.Compose()
		if err != nil {
			t.Fatal(err)
		}
		all, err := packs.All()
		if err != nil {
			t.Fatal(err)
		}
		old, err := setup.Written(text, all)
		if err != nil {
			t.Fatal(err)
		}
		_, work := s.work(t, "sonarr, prowlarr, sabnzbd, bazarr", nil, &old)
		i := slices.IndexFunc(work.Steps, func(step engine.Step) bool {
			return step.Do == engine.Remove && step.Container == "croft-bazarr"
		})
		if i < 0 || !strings.Contains(work.Steps[i].Command(), `{"settings-general-use_radarr":"false"}`) {
			t.Errorf("Bazarr keeps asking a Radarr that is gone")
		}
	})
}

func TestBazarrSpeaksYourLanguage(t *testing.T) {
	t.Parallel()
	all, err := packs.All()
	if err != nil {
		t.Fatal(err)
	}
	for language, want := range map[string]string{"de": "German", "pt-BR": "Brazilian Portuguese", "zh-TW": "Traditional Chinese"} {
		s, err := setup.Read([]byte("format: 1\nfolder: /srv/media\nuser: \"1000:1000\"\ntimezone: Europe/London\nlanguage: "+language+"\napps: ["+subtitleApps+"]\n"), all)
		if err != nil {
			t.Fatal(err)
		}
		work, err := s.Work(nil, setup.Now{Used: func(string) bool { return false }})
		if err != nil {
			t.Fatal(err)
		}
		code := map[string]string{"pt-BR": "pb", "zh-TW": "zt"}[language]
		if code == "" {
			code = language
		}
		if !slices.ContainsFunc(work.Steps, func(step engine.Step) bool {
			return step.Say() == "Add "+want+" subtitles to Bazarr, once it answers." && strings.Contains(step.Command(), `"languages-enabled":["`+code+`"]`)
		}) {
			t.Errorf("the plan doesn't say %s, or doesn't send %s", want, code)
		}
	}
}

// What somebody chose in Bazarr stays.
func TestBazarrKeepsWhatIsThere(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 8)
	b := s.subtitles(t, "127.44.8.9")
	b.profiles = []any{m{"profileId": 4, "name": "Mine"}}
	b.general["use_radarr"], b.radarr["ip"] = true, "192.0.2.4"
	_, work := s.work(t, subtitleApps, nil, nil)
	if out := s.carry(t, work, map[string]string{}); out.Result != history.Worked {
		t.Fatalf("got %+v", out)
	}
	if len(b.posts) != 1 || !b.posts[0].Has("settings-sonarr-ip") || b.radarr["ip"] != "192.0.2.4" {
		t.Errorf("Bazarr got %v", b.posts)
	}
	if !strings.Contains(strings.Join(s.told, "\n"), "Bazarr has another address for Radarr. Croft leaves it as it is.") {
		t.Errorf("Croft says %q", s.told)
	}
}

// Bazarr's answer has no words, so Croft reads the settings back.
func TestBazarrDidntSaveIt(t *testing.T) {
	t.Parallel()
	s := newFresh(t, 9)
	s.subtitles(t, "127.44.9.9").deaf = true
	_, work := s.work(t, subtitleApps, nil, nil)
	out := s.carry(t, work, map[string]string{})
	for _, want := range []string{"doesn't have English subtitles now", "doesn't have Sonarr now", "doesn't have Radarr now"} {
		if !strings.Contains(strings.Join(out.Left, "\n"), want) {
			t.Errorf("Croft doesn't say %q: %q", want, out.Left)
		}
	}
}
