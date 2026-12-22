//go:build rig

package rig

// People look at a stack with croft check, on the page, or through an AI agent.
// These test the page and the agent.

import (
	"bufio"
	"encoding/json"
	"errors"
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

// A page is a running croft serve.
type page struct {
	address string
	pid     int
}

// opens runs croft serve until the test ends.
func (s *stack) opens(t *testing.T) page {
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
	t.Cleanup(func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	address := regexp.MustCompile(`http://localhost:\d+`).FindString(line)
	if err != nil || address == "" {
		t.Fatalf("croft serve says %q, %v", line, err)
	}
	return page{address, cmd.Process.Pid}
}

func (p page) ask(t *testing.T, method, path, origin, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, p.address+path, strings.NewReader(body))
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

// plan asks for a plan and returns its ID.
func (p page) plan(t *testing.T, kind, of string) string {
	t.Helper()
	return p.planFor(t, object{"kind": kind, "of": of, "reads": true})
}

func (p page) planFor(t *testing.T, wanted object) string {
	t.Helper()
	ask, err := json.Marshal(wanted)
	if err != nil {
		t.Fatal(err)
	}
	var plan struct{ ID string }
	code, text := p.ask(t, "POST", "/api/plan", p.address, string(ask))
	if err := json.Unmarshal([]byte(text), &plan); err != nil || code != 200 || plan.ID == "" {
		t.Fatalf("the page asked for a plan with %s: %d %s", ask, code, text)
	}
	if strings.Contains(text, rigKey) {
		t.Errorf("the plan for %s holds a key: %s", ask, text)
	}
	return plan.ID
}

func (p page) approve(t *testing.T, plan, password, origin string) (int, string) {
	t.Helper()
	yes, err := json.Marshal(object{"plan": plan, "password": password})
	if err != nil {
		t.Fatal(err)
	}
	return p.ask(t, "POST", "/api/approve", origin, string(yes))
}

// does makes a plan, approves it, and waits until it has worked.
func (p page) does(t *testing.T, kind, of string) {
	t.Helper()
	p.carriesOut(t, p.plan(t, kind, of))
}

func (p page) carriesOut(t *testing.T, plan string) {
	t.Helper()
	if code, text := p.approve(t, plan, rigCroftPassword, p.address); code != 200 {
		t.Fatalf("the page approved a plan: %d %s", code, text)
	}
	eventually(t, "the plan to end", func() error {
		var job struct{ Running, Worked bool }
		_, text := p.ask(t, "GET", "/api/job", "", "")
		if err := json.Unmarshal([]byte(text), &job); err != nil {
			t.Fatalf("%v in %s", err, text)
		}
		if job.Running {
			return errors.New(text)
		}
		if t.Logf("the page's plan: %s", text); !job.Worked {
			t.Fatal("it didn't work")
		}
		return nil
	})
}

// serves asks croft serve for checks the way the page does, and looks at how
// much memory it holds on to afterwards.
func (s *stack) serves(t *testing.T) {
	t.Helper()
	p := s.opens(t)
	if code, text := p.ask(t, "GET", "/", "", ""); code != 200 || text != "the page" {
		t.Errorf("the page: %d %q", code, text)
	}
	if code, text := p.ask(t, "POST", "/api/check", "https://example.test", `{}`); code != 403 {
		t.Errorf("another website asked for a check, and got %d %q", code, text)
	}
	for range 20 {
		if code, text := p.ask(t, "POST", "/api/check", p.address, `{}`); code != 200 || !strings.Contains(text, `"headline"`) || strings.Contains(text, rigKey) {
			t.Fatalf("a check from the page: %d %s", code, text)
		}
	}

	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.pid))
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
