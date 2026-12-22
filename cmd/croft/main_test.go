package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/appkey"
	"github.com/jackellisw/croft/internal/helper"
	"github.com/jackellisw/croft/internal/mounts"
)

// TestMain keeps these tests away from any real stack on this machine. Croft
// also starts copies of itself, and here a copy would run all the tests again.
func TestMain(m *testing.M) {
	if helped, _ := helper.Serve(os.Args[1:], os.Stdout, mounts.Commands, appkey.Commands); helped {
		return
	}
	home, err := os.MkdirTemp("", "croft-test-*")
	if err != nil {
		panic(err)
	}
	// Some tests build Croft. In a new home, Go would compile everything again.
	for _, name := range []string{"GOCACHE", "GOMODCACHE"} {
		where, err := exec.Command("go", "env", name).Output() //nolint:gosec,noctx // The names are above.
		if err != nil {
			panic(err)
		}
		if err := os.Setenv(name, strings.TrimSpace(string(where))); err != nil {
			panic(err)
		}
	}
	for name, value := range map[string]string{
		"DOCKER_HOST": "unix://" + home + "/no-docker.sock", "HOME": home, "XDG_CONFIG_HOME": home, "XDG_STATE_HOME": home,
	} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
	if err := os.Unsetenv(stackEnv); err != nil { // Each test chooses for itself.
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(home)
	os.Exit(code)
}

// If a test ever gets as far as looking at a stack, it must find none.
func TestNoRealStack(t *testing.T) {
	if _, err := look(t.Context(), "", false); err == nil {
		t.Fatal("this test looked at a real Docker daemon")
	}
}

func TestRun(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		code     int
		out, err string
	}{
		{"version", []string{"version"}, 0, "dev\n", ""},
		{"no command", nil, 2, "", usage},
		{"unknown command", []string{"dance"}, 2, "", usage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := run(tt.args, &out, &errOut)
			if code != tt.code || out.String() != tt.out || errOut.String() != tt.err {
				t.Errorf("run(%q) = %d, out %q, err %q; want %d, %q, %q",
					tt.args, code, out.String(), errOut.String(), tt.code, tt.out, tt.err)
			}
		})
	}
}
