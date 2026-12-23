//go:build rig

package rig

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// locked are the apps of a stack that take the one login through their settings.
// path is a page that they refuse to a stranger, and login is where they send one
// instead. It is empty for an app that answers 401.
var locked = []struct {
	app         string
	port        int
	path, login string
}{
	{"radarr", 7878, "/", "/login"},
	{"sonarr", 8989, "/", "/login"},
	{"prowlarr", 9696, "/", "/login"},
	{"sabnzbd", 8080, "/", "/login"},
	{"bazarr", 6767, "/bazarr.log", ""},
}

var lockedApps = []string{"jellyfin", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd", "bazarr"}

// Their keys have to keep working next to the login, for Croft and for each other.
var keysWork = []string{
	"croft-radarr/answers", "croft-sonarr/answers", "croft-prowlarr/answers", "croft-sabnzbd/answers", "croft-bazarr/answers",
	"croft-radarr/reaches-download-client@croft-sabnzbd", "croft-sonarr/reaches-download-client@croft-sabnzbd",
	"croft-prowlarr/reaches-film-manager@croft-radarr", "croft-prowlarr/reaches-series-manager@croft-sonarr",
	"croft-seerr/reaches-film-manager@croft-radarr", "croft-seerr/reaches-series-manager@croft-sonarr",
}

// stranger asks an app for a page without a key and without following a redirect.
func stranger(t *testing.T, address string) (status int, to string, err error) {
	t.Helper()
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	at, _ := res.Location()
	if at != nil {
		to = at.Path
	}
	return res.StatusCode, to, nil
}

// watchDoors asks every app for its page from the home network until the test
// calls stop. No app may ever answer there before it asks for the login.
func watchDoors(t *testing.T, home string) (stop func()) {
	t.Helper()
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			for _, app := range locked {
				status, to, err := stranger(t, fmt.Sprintf("http://%s:%d%s", home, app.port, app.path))
				refused := status == http.StatusUnauthorized || app.login != "" && status >= 300 && status < 400 && strings.HasPrefix(to, app.login)
				// An app that is still starting can say so.
				if err == nil && !refused && status < 500 {
					t.Errorf("%s answers a stranger at home with %d %s", app.app, status, to)
				}
			}
			select {
			case <-done:
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}()
	stop = sync.OnceFunc(func() { close(done); <-ended })
	t.Cleanup(stop)
	return stop
}

// letsIn signs in to Radarr's page as the person does.
func letsIn(t *testing.T, address, password string) bool {
	t.Helper()
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, address+"/login", strings.NewReader(url.Values{"username": {rigUser}, "password": {password}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return len(res.Cookies()) > 0 && !strings.Contains(res.Header.Get("Location"), "loginFailed")
}

// allOpen checks that every app answers at home, and only to the login.
func (s *stack) allOpen(t *testing.T, home string) {
	t.Helper()
	for _, app := range locked {
		eventually(t, app.app+" to answer at home", func() error {
			_, _, err := stranger(t, fmt.Sprintf("http://%s:%d%s", home, app.port, app.path))
			return err
		})
	}
	for _, port := range []int{7878, 8989, 9696} {
		at := fmt.Sprintf("http://%s:%d", home, port)
		if letsIn(t, at, "not-the-password") || !letsIn(t, at, rigPassword) {
			t.Errorf("%s doesn't take the login, or takes any", at)
		}
	}
	s.expect(t, "the keys to work next to the login", keysWork, nil)
}

// A person types one login for a new stack. From then on it opens every app from
// another device, and no app ever answered there without it.
func TestFirstLoginOpensAll(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	home := another(t, "")

	plan := p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": lockedApps, "open": true,
		"typed": object{"login.name": rigUser, "login.password": rigPassword},
	}})
	stop := watchDoors(t, home)
	p.carriesOut(t, plan)
	stop()
	s.allOpen(t, home)
	_, job := p.ask(t, "GET", "/api/job", "", "")
	s.keepsNoPassword(t, folder, job)

	p.does(t, "undo", "")
	s.allGone(t)
}

// The stack runs already, and its apps open only on the server. One plan gives
// them the login and opens them. Undo closes them, and the login stays.
func TestFirstLoginOpensLater(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	home := another(t, "")
	closed := func(when string) {
		t.Helper()
		for _, app := range locked {
			if status, _, err := stranger(t, fmt.Sprintf("http://%s:%d%s", home, app.port, app.path)); err == nil {
				t.Errorf("%s, %s answers at home with %d", when, app.app, status)
			}
		}
	}

	p.carriesOut(t, p.planFor(t, object{"kind": "setup", "setup": object{"folder": folder, "apps": lockedApps}}))
	closed("without a login")

	plan := p.planFor(t, object{"kind": "open", "typed": object{"login.name": rigUser, "login.password": rigPassword}})
	stop := watchDoors(t, home)
	p.carriesOut(t, plan)
	stop()
	s.allOpen(t, home)
	_, job := p.ask(t, "GET", "/api/job", "", "")
	s.keepsNoPassword(t, folder, job)

	p.does(t, "undo", "")
	closed("after undo")
	eventually(t, "Radarr to ask for the login on the server", func() error {
		status, to, err := stranger(t, "http://127.0.0.1:7878/")
		if err == nil && !strings.HasPrefix(to, "/login") {
			err = errors.New("it answers a stranger with " + fmt.Sprint(status))
		}
		return err
	})
	p.does(t, "undo", "")
	s.allGone(t)
}
