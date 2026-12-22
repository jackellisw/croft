package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackellisw/croft/web"
)

func TestServe(t *testing.T) {
	if _, built := web.Page(); !built {
		var errOut bytes.Buffer
		if code := run([]string{"serve", "--port", "0"}, io.Discard, &errOut); code != 2 || !strings.Contains(errOut.String(), "has no page") {
			t.Errorf("code %d, said %q; want 2 and how to build the page", code, errOut.String())
		}
		t.Skip("the page isn't built")
	}
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(t.TempDir(), "none.sock"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	ctx, stop := context.WithCancel(t.Context())
	out, says := io.Pipe()
	done := make(chan int)
	go func() { done <- serve(ctx, []string{"--port", "0"}, says, io.Discard) }()
	said := make([]byte, 200)
	n, err := out.Read(said)
	if err != nil {
		t.Fatal(err)
	}
	address := regexp.MustCompile(`http://localhost:\d+`).FindString(string(said[:n]))
	// It listens on 127.0.0.1, and "localhost" may try another address first.
	address = strings.Replace(address, "localhost", "127.0.0.1", 1)

	get := func(method, path string) (int, string) {
		r, err := http.NewRequestWithContext(t.Context(), method, address+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		answer, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = answer.Body.Close() }()
		body, err := io.ReadAll(answer.Body)
		if err != nil {
			t.Fatal(err)
		}
		return answer.StatusCode, string(body)
	}
	if status, body := get("GET", "/"); status != 200 || !strings.Contains(body, "<title>Croft</title>") {
		t.Errorf("the page: %d %q", status, body)
	}
	for _, path := range []string{"/api/check", "/api/picture"} {
		if status, body := get("POST", path); status != 500 || !strings.Contains(body, `"error"`) {
			t.Errorf("%s without Docker: %d %q, want 500 and the reason", path, status, body)
		}
	}
	if status, body := get("GET", "/api/activity"); status != 200 || body != "[]\n" {
		t.Errorf("the history before the first change: %d %q, want an empty list", status, body)
	}
	stop()
	if code := <-done; code != 0 {
		t.Errorf("exit code %d after a normal stop, want 0", code)
	}
}
