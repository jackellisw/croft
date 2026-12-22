//go:build rig

package rig

// People look at a stack with croft check, on the page, or through an AI agent.
// These two test the page and the agent.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serves runs croft serve, asks it the way the page does, and looks at how much
// memory it holds on to afterwards.
func (s *stack) serves(t *testing.T) {
	t.Helper()
	index, err := filepath.Abs("../web/dist/index.html")
	if err != nil {
		t.Fatal(err)
	}
	// The rig doesn't build the real page, so this copy of Croft gets another one.
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{index: s.dir + "/page.html"}})
	if err != nil {
		t.Fatal(err)
	}
	s.write(t, "page.html", "the page")
	s.write(t, "page.json", string(overlay))
	s.must(t, "go", "build", "-overlay", s.dir+"/page.json", "-o", s.dir+"/croft-page", "../cmd/croft")

	cmd := exec.CommandContext(t.Context(), s.dir+"/croft-page", "serve", "--port", "0", "--keys", s.keys) //nolint:gosec // The test built this program.
	cmd.Env = s.env()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() }()
	line, err := bufio.NewReader(out).ReadString('\n')
	address := regexp.MustCompile(`http://localhost:\d+`).FindString(line)
	if err != nil || address == "" {
		t.Fatalf("croft serve says %q, %v", line, err)
	}

	ask := func(method, path, origin, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, address+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		text, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(text)
	}
	if code, text := ask("GET", "/", "", ""); code != 200 || text != "the page" {
		t.Errorf("the page: %d %q", code, text)
	}
	if code, text := ask("POST", "/api/check", "https://example.test", `{}`); code != 403 {
		t.Errorf("another website asked for a check, and got %d %q", code, text)
	}
	for range 20 {
		if code, text := ask("POST", "/api/check", address, `{}`); code != 200 || !strings.Contains(text, `"headline"`) || strings.Contains(text, rigKey) {
			t.Fatalf("a check from the page: %d %s", code, text)
		}
	}

	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", cmd.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	size := regexp.MustCompile(`VmRSS:\s+(\d+) kB`).FindSubmatch(status)
	if size == nil {
		t.Fatalf("no size in %s", status)
	}
	kilobytes, err := strconv.Atoi(string(size[1]))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("croft serve holds %d MB after 20 checks", kilobytes>>10)
	if kilobytes > 100<<10 {
		t.Errorf("croft serve holds %d MB after 20 checks, want under 100", kilobytes>>10)
	}
}

// An agent is an AI agent that talks to croft mcp.
type agent struct {
	*mcp.ClientSession
}

func (s *stack) agent(t *testing.T) agent {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), s.croft, "mcp", "--keys", s.keys) //nolint:gosec // The test built this program.
	cmd.Env = s.env()
	client, err := mcp.NewClient(&mcp.Implementation{Name: "rig"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return agent{client}
}

// ask calls a tool, and decodes the answer.
func (a agent) ask(t *testing.T, tool string, args, answer any) {
	t.Helper()
	result, err := a.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	t.Logf("%s %v:\n%s", tool, args, text)
	if result.IsError {
		t.Fatalf("%s: %s", tool, text)
	}
	if strings.Contains(text, rigKey) || strings.Contains(text, rigPassword) {
		t.Errorf("%s gives the agent a key or a password", tool)
	}
	if err := json.Unmarshal([]byte(text), answer); err != nil {
		t.Fatal(err)
	}
}
