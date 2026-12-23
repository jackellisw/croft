//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// Somebody picks Plex. Everything else gets ready, and Croft waits for them to sign
// in. The rig has no account, so it stops there, unless CROFT_RIG_CLAIM has a code
// from an account that is only for tests. That code works for four minutes, which
// is less than the images take, so they have to be there already.
func TestPlexSignIn(t *testing.T) {
	s, _ := building(t)
	s.vpn = noVPN
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	p := s.opens(t)
	folder := s.dir + "/media/page"
	s.takesDown(t, folder)
	plan := p.planFor(t, object{"kind": "setup", "setup": object{
		"folder": folder, "apps": []string{"plex", "seerr", "radarr", "sonarr", "prowlarr", "sabnzbd"},
	}})
	if code, text := p.approve(t, plan, rigCroftPassword, p.address); code != 200 {
		t.Fatalf("the page approved a plan: %d %s", code, text)
	}
	if job := p.ended(t); !job.Unfinished || !strings.Contains(job.Say, "until you sign in to Plex") {
		t.Fatalf("Croft doesn't wait for the sign-in: %+v", job)
	}
	plex := service{url: "http://127.0.0.1:32400", header: "Accept", login: "application/json"} // Without this, it answers in XML.
	if claimed(t, plex) {
		t.Fatal("the new Plex belongs to somebody")
	}
	var owner struct {
		Name   string
		Signed bool
		Parts  []string
	}
	_, text := p.ask(t, "GET", "/api/owner", "", "")
	if err := json.Unmarshal([]byte(text), &owner); err != nil || owner.Name != "Plex" || owner.Signed || len(owner.Parts) < 4 {
		t.Errorf("the page shows %s", text)
	}
	if code, text := p.owns(t, "something else"); code != 409 || !strings.Contains(text, "isn't a claim code") {
		t.Errorf("with a wrong code: %d %s", code, text)
	}

	code := os.Getenv("CROFT_RIG_CLAIM")
	if code == "" {
		t.Log("there is no code, so nobody signs in")
		p.does(t, "undo", "")
		s.allGone(t)
		return
	}
	if status, _ := p.owns(t, code); status != 200 {
		t.Fatalf("the page can't go on: %d", status)
	}
	job := p.ended(t)
	if !job.Worked || len(job.More) > 0 || !claimed(t, plex) {
		t.Fatalf("after the sign-in: %+v", job)
	}
	s.expect(t, "the apps to know each other", []string{
		"croft-plex/library-folders", "croft-seerr/set-up", "croft-seerr/reaches-film-manager@croft-radarr", "croft-seerr/reaches-series-manager@croft-sonarr",
	}, nil)
	_, text = p.ask(t, "GET", "/api/connected", "", "")
	if strings.Contains(text, `"missing":["`) {
		t.Errorf("something isn't connected: %s", text)
	}
	if _, text := p.ask(t, "GET", "/api/activity", "", ""); strings.Contains(text, code) {
		t.Error("the history holds the code")
	}
	p.does(t, "undo", "")
	s.allGone(t)
}

func claimed(t *testing.T, plex service) bool {
	t.Helper()
	var identity struct{ MediaContainer struct{ Claimed bool } }
	eventually(t, "Plex to say whose it is", func() error { return plex.call(t, "GET", "/identity", nil, &identity) })
	return identity.MediaContainer.Claimed
}

// owns goes on with a claim code, and without a password.
func (p page) owns(t *testing.T, claim string) (int, string) {
	t.Helper()
	yes, err := json.Marshal(object{"plan": p.plan(t, "owner", ""), "password": "", "typed": object{"owner.code": claim}})
	if err != nil {
		t.Fatal(err)
	}
	return p.ask(t, "POST", "/api/approve", p.address, string(yes))
}

type ended struct {
	Running, Worked, Unfinished bool
	Say                         string
	More                        []string
}

func (p page) ended(t *testing.T) (job ended) {
	t.Helper()
	eventually(t, "the plan to end", func() error {
		job = ended{}
		_, text := p.ask(t, "GET", "/api/job", "", "")
		if err := json.Unmarshal([]byte(text), &job); err != nil {
			t.Fatalf("%v in %s", err, text)
		}
		if job.Running {
			return errors.New("it still runs")
		}
		return nil
	})
	return job
}
