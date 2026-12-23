package main

import (
	"fmt"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// screen notes whether the terminal showed what somebody typed when each text came.
type screen struct {
	t     *testing.T
	fd    int
	shows []bool
}

func (s *screen) Write(text []byte) (int, error) {
	s.shows = append(s.shows, echoes(s.t, s.fd))
	return len(text), nil
}

func echoes(t *testing.T, fd int) bool {
	t.Helper()
	mode, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return mode.Lflag&unix.ECHO != 0
}

// A fast typist answers as soon as the question is there.
func TestAskHidesBeforeItAsks(t *testing.T) {
	tty, end := pair(t)
	defer func() { _ = tty.Close(); _ = end.Close() }()
	if _, err := tty.WriteString("a good one\n"); err != nil {
		t.Fatal(err)
	}
	fd := int(end.Fd())
	out := &screen{t: t, fd: fd}
	if answer, err := ask(end, out, "Croft password: "); err != nil || answer != "a good one" {
		t.Errorf("read %q, %v", answer, err)
	}
	if len(out.shows) == 0 || out.shows[0] {
		t.Error("the terminal still showed what is typed when the question came")
	}
	if !echoes(t, fd) {
		t.Error("the terminal hides what is typed for good")
	}
}

// pair is a new terminal, and the end of it that a program reads.
func pair(t *testing.T) (tty, end *os.File) {
	t.Helper()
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
	if end, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0); err != nil {
		t.Fatal(err)
	}
	return tty, end
}
