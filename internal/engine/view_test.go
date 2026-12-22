package engine_test

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
)

func find(r engine.Report, id string) engine.Result {
	for _, result := range r.Results {
		if result.ID == id {
			return result
		}
	}
	return engine.Result{}
}

// A container that started before the mount has an ordinary folder in its place.
func TestContainerSeesTheMount(t *testing.T) {
	s := healthy()
	s.table = []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}, {Path: "/srv/mnt/remote", Type: "fuse.test", Device: "0:50"}}
	s.containers[0]["State"] = map[string]any{"Running": true, "Pid": 42}
	data := mounts.Entry{Path: "/data", Type: "ext4", Device: "8:1"}

	s.inside = []mounts.Entry{data, {Path: "/data/remote", Type: "fuse.test", Device: "0:50"}}
	if got := find(s.check(t), "films/sees-mount@source"); got.Status != "ok" {
		t.Errorf("the same mount: %+v", got)
	}

	s.inside = []mounts.Entry{data, {Path: "/data/remote", Type: "fuse.test", Device: "0:49"}}
	if got := find(s.check(t), "films/sees-mount@source"); got.Status != "broken" {
		t.Errorf("an old mount: %+v", got)
	}

	s.inside = []mounts.Entry{data}
	r := s.check(t)
	got := find(r, "films/sees-mount@source")
	if got.Status != "broken" || got.Say != "Player can't see the mount, although this machine can." || got.Fix == nil || got.Fix.Command != "docker restart films" || strings.Contains(got.Fix.Say, "rslave") {
		t.Errorf("no mount: %+v %+v", got, got.Fix)
	}
	if len(r.Problems()) != 1 || statuses(r)["films/plays@source"] != "blocked films/sees-mount@source" || statuses(r)["films/plays"] != "ok" {
		t.Errorf("one mount is one problem: %v", statuses(r))
	}

	s.containers[0]["Mounts"].([]map[string]any)[0]["Propagation"] = "rprivate"
	if got := find(s.check(t), "films/sees-mount@source"); got.Fix == nil || !strings.Contains(got.Fix.Say, ":rslave after /data") {
		t.Errorf("a private share needs a lasting fix: %+v", got.Fix)
	}

	s.folders["/srv/mnt/remote"] = mounts.Dead
	if got := statuses(s.check(t)); got["films/sees-mount@source"] != "blocked source/mount" {
		t.Errorf("a dead mount: %v", got)
	}
}

// A link can work on this machine and lead nowhere inside the container.
func TestLinksLeadSomewhere(t *testing.T) {
	s := healthy()
	s.links["/srv/library/a"] = "/mnt/elsewhere/a"
	r := s.check(t)
	got := find(r, "films/links")
	if got.Status != "broken" || got.Down || got.Say != "Player's library has links to files that it can't see." {
		t.Errorf("one of two links: %+v", got)
	}
	if want := "/library/a/film.mkv in the container is a link to /mnt/elsewhere/a/film.mkv. There is nothing at that path in container films."; len(got.Evidence) == 0 || got.Evidence[0] != want {
		t.Errorf("evidence %q, want %q", got.Evidence, want)
	}
	if statuses(r)["films/plays"] != "ok" || len(r.Problems()) != 1 {
		t.Errorf("the film on disk still plays: %v", statuses(r))
	}

	s.answers["/newest"] = `{"items":[{"id":10000000,"name":"A Film","path":"/library/a/film.mkv"}]}`
	r = s.check(t)
	if got := find(r, "films/links"); !got.Down {
		t.Errorf("every link is lost: %+v", got)
	}
	if got := statuses(r); got["films/plays"] != "blocked films/links" || got["films/plays@source"] != "blocked films/links" {
		t.Errorf("nothing is left to play: %v", got)
	}

	s = healthy()
	s.links["/srv/library/a"] = "/library/deleted"
	s.gone = []string{"/srv/library/deleted/film.mkv"}
	if got := find(s.check(t), "films/links"); got.Status != "broken" {
		t.Errorf("a link to a deleted file: %+v", got)
	}
}

func TestAppCanSaveFiles(t *testing.T) {
	const check = `  - id: roots
    after: [answers]
    call: roots
    each: .
    paths: path
    must: {at: open, is: true}
    access: write
    empty: {status: broken, say: Player has no root folder.}
    ok: Player can open its root folders.
    broken: "Player can't open {path}."
`
	tests := []struct {
		name  string
		owner mounts.Owner
		env   []string
		rw    bool
		disk  string
		want  string
	}{
		{"its own folder", mounts.Owner{UID: 1000, GID: 1000, Mode: 0o755}, nil, true, "ext4", "ok"},
		{"its own folder, locked", mounts.Owner{UID: 1000, GID: 1000, Mode: 0o555}, nil, true, "ext4", "broken"},
		{"root's folder", mounts.Owner{Mode: 0o755}, nil, true, "ext4", "broken"},
		{"its group's folder", mounts.Owner{GID: 1000, Mode: 0o775}, nil, true, "ext4", "ok"},
		{"another group's folder", mounts.Owner{GID: 100, Mode: 0o775}, nil, true, "ext4", "ok"},
		{"anyone's folder", mounts.Owner{Mode: 0o777}, nil, true, "ext4", "ok"},
		{"more rules apply", mounts.Owner{Mode: 0o755, Extra: true}, nil, true, "ext4", "ok"},
		{"an app that runs as root", mounts.Owner{UID: 5, Mode: 0o755}, []string{"PUID=0", "PGID=0"}, true, "ext4", "ok"},
		{"an app that doesn't say who it is", mounts.Owner{Mode: 0o755}, []string{}, true, "ext4", "ok"},
		{"a network share", mounts.Owner{Mode: 0o755}, nil, true, "nfs4", "ok"},
		{"a read-only share", mounts.Owner{Mode: 0o777}, nil, false, "ext4", "broken"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := healthy()
			s.checks, s.extraCalls = check, "  roots: {get: /roots, effect: none}\n"
			s.answers["/roots"] = `[{"path":"/library","open":true}]`
			s.owner = tt.owner
			s.owner.Mode &= fs.ModePerm
			s.table[0].Type = tt.disk
			if tt.env == nil {
				tt.env = []string{"PUID=1000", "PGID=1000"}
			}
			s.containers[0]["Config"].(map[string]any)["Env"] = tt.env
			s.containers[0]["Mounts"].([]map[string]any)[2]["RW"] = tt.rw
			got := find(s.check(t), "films/roots")
			if string(got.Status) != tt.want {
				t.Errorf("got %+v, want %s", got, tt.want)
			}
			if got.Status == "broken" && (got.Say != "Player isn't allowed to save files in /library." || len(got.Evidence) != 1 || got.Fix == nil) {
				t.Errorf("it says %+v", got)
			}
		})
	}
}
