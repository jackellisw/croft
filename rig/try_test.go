//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Somebody with Jellyfin tries Emby next to it, makes it the main one, goes back
// and stops. Their Jellyfin must run all that time, and get no watch history
// before they say so. Plex isn't here, because it wants a code from an account.
//
// The names hold a number of The Movie Database. WatchState matches films by such
// a number, and both servers read it from the name of the folder. Marking a film:
// https://github.com/jellyfin/jellyfin/blob/83d0d0e7f76e23e2e085c8ff67d28b772d35967d/Jellyfin.Api/Controllers/PlaystateController.cs
// https://github.com/MediaBrowser/Emby.SDK/blob/45e73012eddf985dcfe878ca031b500085e16496/Resources/OpenApi/openapi_v3.json
func TestTryAnotherServer(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	login := object{"login.name": rigUser, "login.password": rigPassword}
	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"jellyfin", "radarr", "sonarr", "prowlarr", "sabnzbd"}, "typed": login,
	}}))

	const seen, unseen = "The Matrix (1999)", "Inception (2010)"
	s.record(t, 60, 24)
	for name, id := range map[string]string{seen: "603", unseen: "27205"} {
		film := folder + "/data/library/films/" + name + " [tmdbid-" + id + "]"
		s.must(t, "mkdir", "-p", film)
		s.must(t, "cp", filepath.Join(s.dir, "media/film.mkv"), film+"/"+name+".mkv")
	}
	jellyfin := s.watches(t, "croft-jellyfin")
	within(t, 5*time.Minute, "Jellyfin to see the films", func() error { return jellyfin.has(t, map[string]bool{seen: false, unseen: false}) })
	jellyfin.marks(t, seen)
	ran := s.runsSince(t, "croft-jellyfin")

	// The trial.
	p.tries(t, object{"kind": "try", "of": "emby"}, login)
	emby := s.watches(t, "croft-emby")
	if err := emby.has(t, map[string]bool{seen: true, unseen: false}); err != nil {
		t.Errorf("Emby after the first copy: %v", err)
	}
	// Croft tells by this that Emby has a login already.
	stranger := service{url: emby.url}
	if err := stranger.call(t, "GET", "/Startup/Configuration", nil, nil); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a stranger asks Emby for its first pages: %v", err)
	}
	if got := tellsOf(t, folder); !slices.Equal(got, []string{"Emby"}) {
		t.Errorf("Radarr tells %q", got)
	}
	found := p.trial(t)
	if found.With == nil || found.With.Pack != "emby" || found.Main || found.Unfinished || found.Copied != "ok" || found.With.Told != "ok" || found.With.Tested != nil {
		t.Errorf("the page says %+v", found)
	}

	// What somebody watches in Emby stays there.
	copier := opensWatchState(t, "http://127.0.0.1:"+s.port(t, "croft-watchstate", "8080")+"/v1/api", folder+"/settings/watchstate/config")
	emby.marks(t, unseen)
	copiesNow(t, copier)
	if err := jellyfin.has(t, map[string]bool{seen: true, unseen: false}); err != nil {
		t.Errorf("Jellyfin during the trial: %v", err)
	}

	// Then it goes both ways.
	p.tries(t, object{"kind": "try-main", "of": "emby"}, nil)
	copiesNow(t, copier)
	if err := jellyfin.has(t, map[string]bool{seen: true, unseen: true}); err != nil {
		t.Errorf("Jellyfin after the switch: %v", err)
	}
	if found = p.trial(t); !found.Main || found.With.Tested == nil {
		t.Errorf("after the switch the page says %+v", found)
	}

	p.tries(t, object{"kind": "try-back", "of": "emby"}, nil)
	if found = p.trial(t); found.Main {
		t.Errorf("after going back the page says %+v", found)
	}

	p.tries(t, object{"kind": "try-stop", "of": "emby", "wipe": true}, nil)
	if got := tellsOf(t, folder); len(got) != 0 {
		t.Errorf("Radarr still tells %q", got)
	}
	left, err := s.command("docker", "ps", "--all", "--format", "{{.Names}}", "--filter", "label=com.docker.compose.project=croft")
	if err != nil || strings.Contains(left, "emby") || strings.Contains(left, "watchstate") {
		t.Errorf("these are left: %s %v", left, err)
	}
	if err := jellyfin.has(t, map[string]bool{seen: true, unseen: true}); err != nil {
		t.Errorf("Jellyfin in the end: %v", err)
	}
	if now := s.runsSince(t, "croft-jellyfin"); now != ran {
		t.Errorf("somebody replaced or restarted Jellyfin: it was %s, and is %s", ran, now)
	}
}

// tries carries out a plan for a trial. The new server needs time to look through
// its library, so this waits longer than for other plans.
func (p page) tries(t *testing.T, plan, typed object) {
	t.Helper()
	yes, err := json.Marshal(object{"plan": p.planFor(t, plan), "password": rigCroftPassword, "typed": typed})
	if err != nil {
		t.Fatal(err)
	}
	if code, text := p.ask(t, "POST", "/api/approve", p.address, string(yes)); code != 200 {
		t.Fatalf("the page approved %v: %d %s", plan, code, text)
	}
	within(t, 15*time.Minute, "the plan to end", func() error {
		var job struct{ Running, Worked bool }
		_, text := p.ask(t, "GET", "/api/job", "", "")
		if err := json.Unmarshal([]byte(text), &job); err != nil || strings.Contains(text, rigPassword) {
			t.Fatalf("%v in %s", err, text)
		}
		if job.Running {
			return errors.New(text)
		}
		if t.Logf("%v: %s", plan, text); !job.Worked {
			t.Fatal("it didn't work")
		}
		return nil
	})
}

// trial is what the page shows about it.
type trial struct {
	With *struct {
		Pack, Told string
		Tested     *time.Time
	}
	Main, Unfinished bool
	Copied           string
}

func (p page) trial(t *testing.T) (found trial) {
	t.Helper()
	code, text := p.ask(t, "GET", "/api/try", "", "")
	if err := json.Unmarshal([]byte(text), &found); err != nil || code != 200 {
		t.Fatalf("the page about the trial: %d %s", code, text)
	}
	return found
}

// port is where a port of a container is on this machine.
func (s *stack) port(t *testing.T, container, inside string) string {
	t.Helper()
	out, err := s.command("docker", "port", container, inside)
	line, _, _ := strings.Cut(strings.TrimSpace(out), "\n")
	if err != nil || line == "" {
		t.Fatalf("docker port: %v\n%s", err, out)
	}
	return line[strings.LastIndex(line, ":")+1:]
}

// runsSince changes when a container restarts or gives way to another one.
func (s *stack) runsSince(t *testing.T, container string) string {
	t.Helper()
	out, err := s.command("docker", "inspect", "--format", "{{.Id}} {{.State.StartedAt}}", container)
	if err != nil {
		t.Fatalf("docker inspect: %v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

// tellsOf lists the media servers that Radarr tells about new films.
func tellsOf(t *testing.T, folder string) (names []string) {
	t.Helper()
	var servers []struct{ Name string }
	withKey("http://127.0.0.1:7878/api/v3", madeKey(t, folder+"/settings/radarr/config/config.xml")).must(t, "GET", "/notification", nil, &servers)
	for _, server := range servers {
		names = append(names, server.Name)
	}
	return names
}

// A watcher is the person, signed in to Jellyfin or Emby. Both take the same calls.
type watcher struct {
	service
	person string
}

func (s *stack) watches(t *testing.T, container string) watcher {
	t.Helper()
	const caller = `MediaBrowser Client="Rig", Device="Rig", DeviceId="rig-try", Version="1"`
	header := "Authorization"
	if container == "croft-emby" {
		header = "X-Emby-Authorization"
	}
	app := watcher{service: service{url: "http://127.0.0.1:" + s.port(t, container, "8096"), header: header, login: caller}}
	var session struct {
		AccessToken string
		User        struct{ ID string }
	}
	app.must(t, "POST", "/Users/AuthenticateByName", object{"Username": rigUser, "Pw": rigPassword}, &session)
	app.login, app.person = caller+`, Token="`+session.AccessToken+`"`, session.User.ID
	return app
}

type watchedFilm struct {
	ID       string
	Path     string
	UserData struct{ Played bool }
}

func (w watcher) films(t *testing.T) (map[string]watchedFilm, error) {
	var answer struct{ Items []watchedFilm }
	query := url.Values{"Recursive": {"true"}, "IncludeItemTypes": {"Movie"}, "Fields": {"Path"}}
	if err := w.call(t, "GET", "/Users/"+w.person+"/Items?"+query.Encode(), nil, &answer); err != nil {
		return nil, err
	}
	films := map[string]watchedFilm{}
	for _, film := range answer.Items {
		films[strings.TrimSuffix(filepath.Base(film.Path), ".mkv")] = film
	}
	return films, nil
}

// has compares the films, and whether the person has watched each.
func (w watcher) has(t *testing.T, want map[string]bool) error {
	films, err := w.films(t)
	if err != nil {
		return err
	}
	var wrong []error
	if len(films) != len(want) {
		wrong = append(wrong, fmt.Errorf("there are %d films, not %d", len(films), len(want)))
	}
	for name, played := range want {
		if film, ok := films[name]; !ok || film.UserData.Played != played {
			wrong = append(wrong, fmt.Errorf("%s: there %t, watched %t, want %t", name, ok, film.UserData.Played, played))
		}
	}
	return errors.Join(wrong...)
}

func (w watcher) marks(t *testing.T, name string) {
	t.Helper()
	films, err := w.films(t)
	if err != nil || films[name].ID == "" {
		t.Fatalf("%s isn't there: %v", name, err)
	}
	w.must(t, "POST", "/Users/"+w.person+"/PlayedItems/"+films[name].ID, nil, nil)
}

// copiesNow lets WatchState do what it does every hour.
func copiesNow(t *testing.T, app service) {
	t.Helper()
	runs := func() (map[string]string, error) {
		var jobs struct {
			Tasks []struct {
				Name string
				Run  string `json:"prev_run_event_id"`
			}
		}
		err := app.call(t, "GET", "/tasks", nil, &jobs)
		last := map[string]string{}
		for _, job := range jobs.Tasks {
			last[job.Name] = job.Run
		}
		return last, err
	}
	for _, job := range []string{"import", "export"} {
		before, err := runs()
		if err != nil {
			t.Fatal(err)
		}
		app.must(t, "POST", "/tasks/"+job+"/queue", object{}, nil)
		within(t, 4*time.Minute, "WatchState to "+job, func() error {
			now, err := runs()
			if err != nil || now[job] == before[job] {
				return errors.Join(err, errors.New("it hasn't run yet"))
			}
			var run struct{ Status int }
			if err := app.call(t, "GET", "/system/events/"+now[job], nil, &run); err != nil || run.Status < 2 {
				return errors.Join(err, errors.New("it hasn't finished"))
			}
			if run.Status != 2 {
				t.Fatalf("the %s ended with status %d", job, run.Status)
			}
			return nil
		})
	}
}
