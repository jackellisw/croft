//go:build rig

// Package rig starts a real stack, breaks one thing, and checks that Croft
// names the cause.
//
// Never run it on a Docker daemon that hosts a real stack. It runs in CI:
//
//	CROFT_RIG=1 go test -tags rig ./rig
package rig

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if err := safe(); err != nil {
		fmt.Fprintln(os.Stderr, "The rig won't start:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// safe makes sure that this Docker daemon holds nothing but the rig.
func safe() error {
	if os.Getenv("CROFT_RIG") != "1" {
		return errors.New("set CROFT_RIG=1 on a machine that has no real stack")
	}
	all, err := containers()
	if err != nil {
		return err
	}
	ours, err := containers("--filter", "label=croft.rig")
	if err != nil {
		return err
	}
	if all != ours {
		return errors.New("this Docker daemon has containers that the rig didn't create")
	}
	return nil
}

func containers(filter ...string) (string, error) {
	out, err := exec.Command("docker", append([]string{"ps", "--all", "--quiet"}, filter...)...).Output() //nolint:gosec,noctx // Fixed arguments.
	return string(out), err
}

// A stack is a running, healthy set of apps.
type stack struct {
	dir   string
	croft string
	keys  string
	// radarr is the image for Radarr, if it isn't the usual one.
	radarr string
	// radarrName is the only name that Radarr answers to, if it isn't "radarr".
	radarrName string
	// propagation is how Jellyfin's container shares the folder with the mount.
	propagation string
	// database is where Sonarr keeps its data, if that isn't in a file of its own.
	database string
	vpn      vpn
	tracker  *tracker
	// scope is the stack that Croft looks after, for a script. If it is empty, Croft
	// finds the one that it built.
	scope string
	// patience is how long a check may take, if that isn't the usual 10 seconds.
	patience time.Duration
}

// newStack makes the folders of a new stack. It starts nothing.
func newStack(t *testing.T, folders ...string) *stack {
	t.Helper()
	dir := t.TempDir()
	s := &stack{dir: dir, croft: filepath.Join(dir, "croft"), keys: filepath.Join(dir, "keys.json"), propagation: "rslave", scope: "croft-rig"}
	for _, folder := range append(folders, "media", "library/films/Disk Film (2021)") {
		if err := os.MkdirAll(filepath.Join(dir, folder), 0o755); err != nil { //nolint:gosec // The apps run as other users.
			t.Fatal(err)
		}
	}
	return s
}

// healthy starts a new stack with every app connected, one film on the mount
// and one on disk.
func healthy(t *testing.T) *stack {
	t.Helper()
	return healthyOn(t, "")
}

// healthyOn does the same, with Sonarr's data in a database.
func healthyOn(t *testing.T, database string) *stack {
	t.Helper()
	s := newStack(t, "mnt/remote", "library/films/Test Film (2020)", "library/tv", "library/torrents",
		"downloads/complete", "downloads/incomplete", "downloads/torrents",
		"config/sonarr", "config/sabnzbd", "config/qbittorrent/qBittorrent", "config/wireguard/wg_confs")
	dir := s.dir
	if err := os.Symlink("/data/remote/film.mkv", filepath.Join(dir, "library/films/Test Film (2020)/Test Film (2020).mkv")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(anotherDisk, 0o755); err != nil { //nolint:gosec // The apps run as other users.
		t.Fatal(err)
	}
	s.setUpVPN(t)
	// A disk that a test can fill without harm.
	s.must(t, "mkdir", smallDisk(dir))
	s.must(t, "sudo", "-n", "mount", "-t", "tmpfs", "-o", "size=64m,mode=0777", "tmpfs", smallDisk(dir))
	t.Cleanup(func() { s.must(t, "sudo", "-n", "umount", smallDisk(dir)) })
	s.makeFilm(t)
	s.write(t, "config/sabnzbd/sabnzbd.ini", sabnzbdSettings)
	s.write(t, "config/qbittorrent/qBittorrent/qBittorrent.conf", qbittorrentSettings)
	s.tracker = serveTracker(t) // Gluetun also uses it to see whether the VPN works.
	// A container can't always load this into the kernel. It fails if it is built in.
	_, _ = s.command("sudo", "-n", "modprobe", "wireguard")
	if s.database = database; database != "" {
		s.compose(t, "--profile", "beside", "up", "--detach", "--wait", database)
		s.must(t, "docker", "exec", "rig-"+database, "createdb", "--username", "rig", "sonarr-log") // Sonarr doesn't make it.
	}
	s.compose(t, "up", "--detach")

	s.setUpPlayback(t)
	s.connect(t)
	return s
}

// makeFilm builds Croft and makes a film. One copy is on disk, in the library.
func (s *stack) makeFilm(t *testing.T) {
	t.Helper()
	s.must(t, "go", "build", "-o", s.croft, "../cmd/croft")

	t.Cleanup(func() { s.stop(t) })
	s.record(t, 60, 24)
	s.must(t, "cp", filepath.Join(s.dir, "media/film.mkv"), filepath.Join(s.dir, "library/films/Disk Film (2021)/Disk Film (2021).mkv"))
}

// record makes the test video, media/film.mkv.
func (s *stack) record(t *testing.T, seconds, rate int) {
	t.Helper()
	s.compose(t, "run", "--rm", "--no-deps", "--user", strconv.Itoa(os.Getuid()),
		"--volume", filepath.Join(s.dir, "media")+":/out",
		"--entrypoint", "/usr/lib/jellyfin-ffmpeg/ffmpeg", "jellyfin",
		"-loglevel", "error", "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=1280x720:rate=%d", rate),
		"-f", "lavfi", "-i", "sine=frequency=440", "-t", strconv.Itoa(seconds), // Radarr refuses a film without sound.
		"-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "/out/film.mkv")
}

// setUpPlayback sets up Jellyfin, and gives Croft its key and a password.
func (s *stack) setUpPlayback(t *testing.T) {
	t.Helper()
	keys, err := json.Marshal(map[string]string{"rig-jellyfin": setUpJellyfin(t, jellyfin, "/library/films", 2)})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "keys.json", string(keys))
	s.setPassword(t)
}

func smallDisk(dir string) string { return filepath.Join(dir, "small") }

// rigCroftPassword approves changes in the rig. It isn't a real secret.
const rigCroftPassword = "rig-only-yes"

// fix lets Croft repair a problem, the way a person would in a terminal.
func (s *stack) fix(t *testing.T, problem string) {
	t.Helper()
	out, err := s.terminal(rigCroftPassword+"\n", "fix", "--keys", s.keys, problem)
	if err != nil || !strings.Contains(out, "Fixed.") {
		t.Fatalf("croft fix %s: %v\n%s", problem, err, out)
	}
	t.Logf("croft fix %s:\n%s", problem, out)
}

// terminal runs Croft in a terminal of its own, and types into it.
func (s *stack) terminal(typed string, args ...string) (string, error) {
	line := "exec " + s.croft
	for _, arg := range args {
		line += " '" + arg + "'"
	}
	cmd := exec.Command("script", "--quiet", "--return", "--command", line, "/dev/null") //nolint:gosec,noctx // Only the tests choose the arguments.
	cmd.Env = s.env()
	cmd.Stdin = strings.NewReader(typed)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *stack) write(t *testing.T, file, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, file), []byte(text), 0o600); err != nil { //nolint:gosec // Only the tests choose the name.
		t.Fatal(err)
	}
}

func (s *stack) stop(t *testing.T) {
	if t.Failed() {
		out, _ := s.command("docker", "compose", "--profile", "*", "logs", "--tail", "60")
		t.Log(out)
	}
	if out, err := s.command("docker", "compose", "--profile", "*", "down", "--volumes", "--timeout", "5"); err != nil {
		t.Errorf("can't remove the rig: %v\n%s", err, out)
	}
	// Some apps leave files that belong to another user.
	if out, err := s.command("sudo", "-n", "rm", "-rf", s.dir+"/config", s.dir+"/downloads", s.dir+"/home", anotherDisk); err != nil {
		t.Errorf("can't clean up: %v\n%s", err, out)
	}
	// A mount outlives the container that made it. This fails when there is none left.
	for _, mount := range []string{"mnt/remote", "mnt/streams", "mnt/debrid/decypharr", "mnt/debrid/zurg"} {
		_, _ = s.command("sudo", "-n", "umount", "--lazy", filepath.Join(s.dir, mount))
	}
}

func (s *stack) compose(t *testing.T, args ...string) {
	t.Helper()
	s.must(t, "docker", append([]string{"compose", "--progress", "quiet"}, args...)...)
}

func (s *stack) must(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := s.command(name, args...); err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
}

func (s *stack) command(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...) //nolint:gosec,noctx // Only this file chooses the arguments, and cleanup runs after the test's context ends.
	cmd.Env = s.env()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// env holds what the rig's Compose file needs. Croft needs it too when it starts
// an app again.
func (s *stack) env() []string {
	return append(os.Environ(), "RIG_DIR="+s.dir, "RIG_UID="+strconv.Itoa(os.Getuid()), "RIG_KEY="+rigKey, "RIG_PROPAGATION="+s.propagation, "RIG_RADARR="+s.radarr, "RIG_RADARR_NAME="+s.radarrName, "RIG_DATABASE="+s.database,
		"RIG_VPN_PRIVATE="+s.vpn.clientPrivate, "RIG_VPN_PUBLIC="+s.vpn.serverPublic,
		"XDG_CONFIG_HOME="+s.dir+"/home", "XDG_STATE_HOME="+s.dir+"/home", "CROFT_STACK="+s.scope)
}

// A result is one entry of "croft check --json".
type result struct {
	ID        string   `json:"id"`
	Status    string   `json:"status"`
	Say       string   `json:"say"`
	Evidence  []string `json:"evidence"`
	BlockedBy string   `json:"blocked_by"`
	Fix       struct {
		Command string `json:"command"`
	} `json:"fix"`
}

type report struct {
	Results    []result `json:"results"`
	NotChecked []string `json:"not_checked"`
	Overview   struct {
		Headline []string `json:"headline"`
		Note     string   `json:"note"`
		Sources  []struct {
			Name    string `json:"name"`
			Summary string `json:"summary"`
		} `json:"sources"`
	} `json:"overview"`
}

// says returns the first thing a person reads.
func (r report) says() string {
	return strings.Join(append(r.Overview.Headline, r.Overview.Note), " ")
}

// check runs Croft the way a person would, and returns its report and exit code.
func (s *stack) check(t *testing.T) (map[string]result, report, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(t.Context(), s.croft, "check", "--json", "--read-media", "--keys", s.keys) //nolint:gosec // The test built this program.
	cmd.Env, cmd.Stdout, cmd.Stderr = s.env(), &out, &errOut
	start := time.Now()
	err := cmd.Run()
	took := time.Since(start)
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		t.Fatal(err)
	}
	var r report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("can't read Croft's report: %v\n%s%s", err, out.String(), errOut.String())
	}
	t.Logf("croft check took %s:\n%s", took.Round(time.Millisecond), out.String())
	if limit := cmp.Or(s.patience, 10*time.Second); took > limit {
		t.Errorf("it took %s, want under %s", took, limit)
	}
	byID := map[string]result{}
	for _, one := range r.Results {
		byID[one.ID] = one
	}
	return byID, r, cmd.ProcessState.ExitCode()
}
