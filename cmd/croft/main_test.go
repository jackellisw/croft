package main

import (
	"bytes"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		code     int
		out, err string
	}{
		{"version", []string{"version"}, 0, "dev\n", ""},
		{"no command", nil, 2, "", "Usage: croft version\n"},
		{"unknown command", []string{"fix"}, 2, "", "Usage: croft version\n"},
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
