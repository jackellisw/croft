package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
)

// The player can't see the mount, because its Compose file lacks an option.
func TestEditsComposeFile(t *testing.T) {
	const file = `# My stack
services:
  films:   # the player
    image: test/player
    volumes:
      - /srv/settings:/settings
      - "/srv/mnt:/data"   # everything
  other:
    volumes: [/srv/mnt:/data]
`
	tests := []struct {
		name     string
		old, new string // what is different in the file
		change   func(*stack)
		line     string // the new line, or empty if Croft leaves it to the person
	}{
		{name: "a plain file", line: `      - "/srv/mnt:/data:rslave"   # everything`},
		{name: "other options", old: `/data"`, new: `/data:rw,rprivate,z"`, line: `      - "/srv/mnt:/data:rw,z,rslave"   # everything`},
		{name: "no quotes", old: `"/srv/mnt:/data"   # everything`, new: "/srv/mnt:/data/", line: "      - /srv/mnt:/data/:rslave"},
		{name: "Windows line ends", old: "\n", new: "\r\n", line: `      - "/srv/mnt:/data:rslave"   # everything`},
		{name: "a variable", old: `"/srv/mnt:`, new: `"${MEDIA}:`},
		{name: "an anchor", old: "  films:   #", new: "  films: &films #"},
		{name: "an anchor on the list", old: "volumes:\n      - /srv/s", new: "volumes: &v\n      - /srv/s"},
		{name: "the long form", old: `"/srv/mnt:/data"   # everything`, new: "{type: bind, source: /srv/mnt, target: /data}"},
		{name: "extends", old: "image: test/player", new: "extends: {file: base.yaml, service: films}"},
		{name: "Croft wrote it", old: "# My stack", new: "x-croft: {format: 1}"},
		{name: "include", old: "# My stack", new: "include: [other.yaml]"},
		{name: "two lines for one folder", old: "      - /srv/settings:/settings", new: "      - /srv/x:/data"},
		{name: "a file that isn't YAML", old: "services:", new: "services: ]["},
		{name: "Docker has a newer image", change: func(s *stack) { s.imageID = "sha256:2" }},
		{name: "another container uses its network", change: func(s *stack) {
			tail := container("tail", "test/tail", nil, "")
			tail["HostConfig"] = map[string]any{"NetworkMode": "container:films"}
			s.containers = append(s.containers, tail)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := healthy()
			s.compose = file
			if tt.old != "" {
				if !strings.Contains(file, tt.old) {
					t.Fatal("the test changes nothing")
				}
				s.compose = strings.Replace(file, tt.old, tt.new, map[bool]int{true: -1, false: 1}[tt.old == "\n"])
			}
			s.imageID = "sha256:1"
			films := s.containers[0]
			films["Image"] = "sha256:1"
			films["Config"].(map[string]any)["Labels"] = map[string]any{
				"com.docker.compose.project": "media", "com.docker.compose.service": "films", "com.docker.compose.project.working_dir": "/srv",
				"com.docker.compose.project.config_files": "/srv/compose.yaml", "com.docker.compose.config-hash": "c0",
			}
			s.table[1].Device = "0:50"
			films["State"] = map[string]any{"Running": true, "Pid": 7}
			films["Mounts"].([]map[string]any)[0]["Propagation"] = "rprivate"
			s.inside = []mounts.Entry{{Path: "/data", Type: "ext4", Device: "8:1"}}
			if tt.change != nil {
				tt.change(s)
			}
			report := s.check(t)
			r := report.Results[slices.IndexFunc(report.Results, func(r engine.Result) bool { return r.ID == "films/sees-mount@source" })]
			if r.Fix == nil {
				t.Fatalf("no fix: %+v", r)
			}
			if tt.line == "" {
				if r.Fix.Steps[0].Do == engine.EditFile {
					t.Errorf("Croft would edit the file: %s", r.Fix.Steps[0].Command())
				}
				return
			}
			if len(r.Fix.Steps) != 2 || r.Fix.Steps[0].Do != engine.EditFile || r.Fix.Steps[1].Do != engine.ComposeUp {
				t.Fatalf("the steps are %+v", r.Fix.Steps)
			}
			edit := r.Fix.Steps[0].Edit
			if edit.New != tt.line {
				t.Errorf("got  %q\nwant %q", edit.New, tt.line)
			}
			changed, err := edit.Apply([]byte(s.compose))
			if err != nil || string(changed) != strings.Replace(s.compose, edit.Old, edit.New, 1) {
				t.Errorf("%v\n%s", err, changed)
			}
			if _, err := edit.Apply([]byte(s.compose + "# later\n")); err == nil {
				t.Error("Croft writes over someone else's change")
			}
			back, ok := engine.Undo(r.Fix.Steps)
			if !ok || len(back) != 2 {
				t.Fatalf("the way back is %+v", back)
			}
			if original, err := back[0].Edit.Apply(changed); err != nil || string(original) != s.compose {
				t.Errorf("the undo gives %v\n%s", err, original)
			}
		})
	}
}
