package main

// These build Croft and run it in a terminal of its own, against a Docker
// daemon that the test plays.

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jackellisw/croft/internal/approval/approvaltest"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// These start "croft fix" in a shell. The second one sends what it says through another program.
const (
	alone = `exec "$DIR/real-croft" fix`
	piped = `"$DIR/real-croft" fix | cat`
)

// session runs a shell line for a stack with one stopped container, and returns its terminal.
func session(t *testing.T, line, dockerScript string, running *atomic.Bool) (tty *os.File, said func() string, done chan int, dir string) {
	t.Helper()
	dir = t.TempDir()
	l, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", filepath.Join(dir, "d.sock"))
	if err != nil {
		t.Fatal(err)
	}
	apps, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/containers/json":
			_, _ = io.WriteString(w, `[{"Id":"1f"}]`)
		case "/containers/1f/json":
			_, _ = fmt.Fprintf(w, `{"Id":"1f","Name":"/films","Config":{"Image":%q},"HostConfig":{"NetworkMode":"m"},"State":{"Running":%t}}`, apps[0].Recognise.Images[0], running.Load())
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	_ = daemon.Listener.Close()
	daemon.Listener = l
	daemon.Start()
	t.Cleanup(daemon.Close)
	tty, said, done = terminal(t, dir, line, dockerScript, dir+"/d.sock")
	return tty, said, done, dir
}

// terminal builds Croft in a folder, which is also its home, and runs a shell
// line there. docker is the script that it finds as Docker's own program.
func terminal(t *testing.T, dir, line, docker, socket string) (tty *os.File, said func() string, done chan int) {
	t.Helper()
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "real-croft"), ".").CombinedOutput(); err != nil { //nolint:gosec,noctx // The test chooses the arguments.
		t.Fatalf("%v %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(docker), 0o700); err != nil { //nolint:gosec // It has to run.
		t.Fatal(err)
	}
	approvaltest.Save(t, filepath.Join(dir, "croft", "password.json"), "a good one")
	tty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(int(tty.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(int(tty.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	end, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", line) //nolint:gosec,noctx // The test chooses the line.
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "XDG_STATE_HOME=" + dir, "DIR=" + dir, "DOCKER_HOST=unix://" + socket, "CROFT_STACK=all containers"}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = end, end, end
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = end.Close()
	var text atomic.Value
	text.Store("")
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := tty.Read(buf)
			text.Store(text.Load().(string) + string(buf[:n]))
			if err != nil {
				return
			}
		}
	}()
	done = make(chan int, 1)
	go func() { _ = cmd.Wait(); done <- cmd.ProcessState.ExitCode() }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = tty.Close() })
	return tty, func() string { return text.Load().(string) }, done
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 1000 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never saw %s", what)
}

func TestCtrlCAtThePassword(t *testing.T) {
	var running atomic.Bool
	tty, said, done, _ := session(t, alone, "#!/bin/sh\n", &running)
	waitFor(t, "the question", func() bool { return strings.Contains(said(), "password: ") })
	time.Sleep(200 * time.Millisecond)
	for range 3 {
		_, _ = tty.Write([]byte{3}) // Ctrl+C
		time.Sleep(300 * time.Millisecond)
	}
	select {
	case code := <-done:
		t.Logf("it stopped with %d", code)
	case <-time.After(2 * time.Second):
		t.Errorf("Croft is still waiting after three Ctrl+Cs:\n%s", said())
	}
}

func TestCtrlCDuringAStep(t *testing.T) {
	var running atomic.Bool
	// Like the real docker program: the daemon finishes the job, whatever happens to the program.
	tty, said, done, dir := session(t, alone, "#!/bin/sh\necho \"$@\" > \"$DIR/started\"\nsleep 2\n", &running)
	waitFor(t, "the question", func() bool { return strings.Contains(said(), "password: ") })
	time.Sleep(200 * time.Millisecond)
	_, _ = tty.Write([]byte("a good one\n"))
	waitFor(t, "the step", func() bool { _, err := os.Stat(dir + "/started"); return err == nil })
	running.Store(true)
	_, _ = tty.Write([]byte{3})
	code := <-done
	time.Sleep(100 * time.Millisecond)
	if strings.Contains(said(), "didn't work") {
		t.Errorf("exit %d. The container started, but Croft says:\n%s", code, said())
	}
}
