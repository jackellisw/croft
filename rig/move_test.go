//go:build rig

package rig

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// crowd is the container that holds several apps.
const crowd = "rig-crowd"

// everyApp starts the three apps in one container, each with its settings in /config.
const everyApp = `#!/bin/sh
export HOME=/tmp
/app/sonarr/bin/Sonarr -nobrowser -data=/config/sonarr &
/app/prowlarr/bin/Prowlarr -nobrowser -data=/config/prowlarr &
python3 /app/sabnzbd/SABnzbd.py --config-file /config/sabnzbd/sabnzbd.ini --server 0.0.0.0:8080 &
trap 'kill $(jobs -p); wait; exit 0' TERM
wait
`

const crowdSABnzbd = `[misc]
api_key = ` + sabnzbdKey + `
nzb_key = 00000000000000000000000000000003
port = 8080
host_whitelist = localhost
download_dir = /media/downloads/incomplete
complete_dir = /media/downloads/complete
[categories]
[[*]]
order = 0
pp = 3
script = None
priority = 0
[[tv]]
order = 1
`

// imageOf returns the image that Croft starts for an app, so that the old one has the same version.
func imageOf(t *testing.T, id string) string {
	t.Helper()
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	run := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.ID == id })].Run
	return run.Image + ":" + run.Version + "@" + run.Digest
}

// startCrowd builds the container from the programs in the apps' own images, and connects them.
func (s *stack) startCrowd(t *testing.T) {
	t.Helper()
	s.write(t, "crowd/start.sh", everyApp)
	s.write(t, "crowd/Dockerfile", fmt.Sprintf(`FROM %s AS sonarr
FROM %s AS prowlarr
FROM %s
RUN apk add --no-cache icu-libs sqlite-libs
COPY --from=sonarr /app/sonarr /app/sonarr
COPY --from=prowlarr /app/prowlarr /app/prowlarr
COPY --chmod=755 start.sh /start.sh
ENTRYPOINT ["/start.sh"]
`, imageOf(t, "sonarr"), imageOf(t, "prowlarr"), imageOf(t, "sabnzbd")))
	for _, app := range []string{"sonarr", "prowlarr"} {
		s.write(t, "crowd/config/"+app+"/config.xml", "<Config><ApiKey>"+rigKey+"</ApiKey><AuthenticationMethod>External</AuthenticationMethod><AnalyticsEnabled>False</AnalyticsEnabled></Config>")
	}
	s.write(t, "crowd/config/sabnzbd/sabnzbd.ini", crowdSABnzbd)
	s.must(t, "docker", "build", "--quiet", "--tag", "croft-rig/crowd", s.dir+"/crowd")
	t.Cleanup(func() { _, _ = s.command("docker", "rm", "--force", crowd) })
	s.must(t, "docker", "run", "--detach", "--name", crowd, "--label", "croft.rig=true", "--restart", "unless-stopped",
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"--publish", "8989:8989", "--publish", "9696:9696", "--publish", "8080:8080",
		"--volume", s.dir+"/crowd/config:/config", "--volume", s.dir+"/films:/media", "croft-rig/crowd")

	client := sabnzbdClient("tvCategory", "tv")
	client["fields"] = fields(object{"host": "localhost", "port": 8080, "apiKey": sabnzbdKey, "tvCategory": "tv"})
	for _, call := range []struct {
		app  service
		path string
		body object
	}{
		{crowdSonarr, "/rootfolder", object{"path": "/media/tv"}},
		{crowdSonarr, "/tag", object{"label": "before"}},
		{crowdSonarr, "/downloadclient", client},
		{crowdProwlarr, "/applications", object{
			"name": "Sonarr", "syncLevel": "fullSync", "implementation": "Sonarr", "configContract": "SonarrSettings",
			"fields": fields(object{"prowlarrUrl": "http://localhost:9696", "baseUrl": "http://localhost:8989", "apiKey": rigKey}),
		}},
	} {
		eventually(t, call.path, func() error { return call.app.call(t, "POST", call.path, call.body, nil) })
	}
}

var (
	crowdSonarr   = withKey("http://127.0.0.1:8989/api/v3", rigKey)
	crowdProwlarr = withKey("http://127.0.0.1:9696/api/v1", rigKey)
)

// crowdIs asks Docker about the old container.
func (s *stack) crowdIs(t *testing.T, format string) string {
	t.Helper()
	out, err := s.command("docker", "inspect", "--format", format, crowd)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

// leadsTo checks where Sonarr sends its downloads, and that it is still the same Sonarr.
func leadsTo(t *testing.T, host string) {
	t.Helper()
	eventually(t, "Sonarr to use "+host, func() error {
		var clients []struct {
			Fields []struct {
				Name  string
				Value any
			}
		}
		if err := crowdSonarr.call(t, "GET", "/downloadclient", nil, &clients); err != nil {
			return err
		}
		for _, f := range clients[0].Fields {
			if f.Name == "host" && f.Value != host {
				return fmt.Errorf("it uses %v", f.Value)
			}
		}
		var tags []struct{ Label string }
		if err := crowdSonarr.call(t, "GET", "/tag", nil, &tags); err != nil {
			return err
		}
		if len(tags) != 1 || tags[0].Label != "before" {
			return fmt.Errorf("its tags are %v", tags)
		}
		return nil
	})
}

// untouched checks that nobody wrote in the old folder after the old container stopped.
func (s *stack) untouched(t *testing.T) {
	t.Helper()
	ended, err := time.Parse(time.RFC3339Nano, s.crowdIs(t, "{{.State.FinishedAt}}"))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(s.dir+"/crowd/config", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err == nil && info.ModTime().After(ended) {
			t.Errorf("%s changed after the old container stopped", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Three apps move out of one container, and back. Then Croft dies in the middle
// of a second move, and the next one starts the old container again.
func TestMove(t *testing.T) {
	s, _ := building(t, "crowd/config/sonarr", "crowd/config/prowlarr", "crowd/config/sabnzbd", "films/tv", "films/downloads/complete", "films/downloads/incomplete")
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")
	s.setPassword(t)
	s.startCrowd(t)

	p := s.opens(t)
	if code, text := p.ask(t, "POST", "/api/scope", p.address, `{"name":"all containers"}`); code != 200 {
		t.Fatalf("choosing everything: %d %s", code, text)
	}
	var found struct {
		Container, Folder, Why string
		Apps, Stay             []struct{ Pack, Why string }
	}
	if _, text := p.ask(t, "GET", "/api/move", "", ""); json.Unmarshal([]byte(text), &found) != nil || found.Container != crowd || found.Why != "" || len(found.Apps) != 3 {
		t.Fatalf("Croft found %s", text)
	}
	s.takesDown(t, found.Folder)

	p.does(t, "move", "")
	if s.crowdIs(t, "{{.State.Running}}") != "false" {
		t.Error("the old container still runs")
	}
	s.untouched(t)
	s.expect(t, "the new apps to work", []string{"croft-sonarr/answers", "croft-prowlarr/answers", "croft-sabnzbd/answers"}, nil)
	leadsTo(t, "sabnzbd")

	p.does(t, "move-back", "")
	if s.crowdIs(t, "{{.State.Running}}") != "true" {
		t.Error("the old container doesn't run")
	}
	s.allGone(t)
	leadsTo(t, "localhost")

	if _, text := p.ask(t, "GET", "/api/move", "", ""); json.Unmarshal([]byte(text), &found) != nil || found.Why != "" {
		t.Fatalf("a second time, Croft found %s", text)
	}
	s.takesDown(t, found.Folder)
	plan := p.plan(t, "move", "")
	if code, text := p.approve(t, plan, rigCroftPassword, p.address); code != 200 {
		t.Fatalf("the page approved a plan: %d %s", code, text)
	}
	eventually(t, "the old container to stop", func() error {
		if s.crowdIs(t, "{{.State.Running}}") == "true" {
			return errors.New("it still runs")
		}
		return nil
	})
	if err := syscall.Kill(p.pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("docker", "ps").CombinedOutput(); err == nil { //nolint:noctx // Fixed arguments.
		t.Logf("Croft died with this running:\n%s", out)
	}
	s.opens(t)
	eventually(t, "the old container to run again", func() error {
		if s.crowdIs(t, "{{.State.Running}}") != "true" {
			return errors.New("it doesn't run")
		}
		return nil
	})
	s.allGone(t)
	leadsTo(t, "localhost")
}
