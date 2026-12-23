package engine_test

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
)

// frame puts Docker's header before a piece of output.
func frame(stream byte, text string) string {
	return string(binary.BigEndian.AppendUint32([]byte{stream, 0, 0, 0}, uint32(len(text)))) + text //nolint:gosec // The texts are short.
}

func TestLogs(t *testing.T) {
	films := onNetwork("fetcher", "media")
	films["Config"].(map[string]any)["Env"] = []string{"FETCHER_KEY=correct-horse"}
	d := &stack{containers: []map[string]any{films, onNetwork("stranger", "media")}, logs: frame(1, "plain line\nurl http://u:p@host/?a=1\n") + frame(2, ""+
		"I log in with correct-horse\n"+
		"{\"apiKey\": \"abc\", \"port\": 80}\n"+
		"Authorization: Bearer abcdefgh.ijkl\n"+
		"Password=hunter2 user: jo@example.org\n"+
		"mail jo@example.org\n"+
		"id 0123456789abcdef0123456789abcdef and 01234567-89ab-cdef-0123-456789abcdef\n"+
		"  someone:Zx9Zx9Zx9Zx9Zx9Zx9Zx9Zx9Zx9\n"+
		"GET /s/short-one/api?t=caps from 10.0.0.2:51234\n"+
		"\x1b[31mred\x1b[0m \x1b]0;title\x07text\n"+
		"password=Tr0ub(4dor&3xyz for admin\n"+
		"password=\"correct horse battery staple\" port=80\n"+
		"PrivateKey = yAnz5TF+lXXJte14tji3zlMNq/hd2rYUIgJBgB3fBmk=\n"+
		"wg yAnz5TF+lXXJte14tji3zlMNq/hd2rYUIgJBgB3fBmk= up\n"+
		"pwd=hunter22 passphrase: opensesame auth=hunter2\n"+
		"GET /rss?i=1&r=Zx9Zx9Zx9&key=abc&password=a&q=x\n"+
		"Set-Cookie: SID=abc; other=def\n"+
		"the key: C major\n"+
		"The Long Film Title (2020) imported to /library/films in 1200ms\n0123456789\n")}
	cfg := engine.Config{Packs: []pack.Pack{parse(t, fetcherPackAt("80"))}, Docker: docker.New(d.serveDocker(t)), HostMounts: noMounts}
	got, err := engine.Logs(t.Context(), cfg, "fetcher", 20)
	want := []string{
		"plain line", "url http://[hidden]@host/?a=1",
		"I log in with [hidden]",
		`{"apiKey": "[hidden]", "port": 80}`,
		"Authorization: Bearer [hidden]",
		"Password=[hidden] user: [hidden]",
		"mail [hidden]",
		"id [hidden] and [hidden]",
		"  someone:[hidden]",
		"GET /s/[hidden]/api?t=caps from 10.0.0.2:51234",
		"red ]0;titletext",
		"password=[hidden] for admin",
		`password="[hidden]" port=80`,
		"PrivateKey = [hidden]",
		"wg [hidden] up",
		"pwd=[hidden] passphrase: [hidden] auth=[hidden]",
		"GET /rss?i=1&r=[hidden]&key=[hidden]&password=[hidden]&q=x",
		"Set-Cookie: [hidden]",
		"the key: [hidden] major",
		"The Long Film Title (2020) imported to /library/films in 1200ms", "0123456789",
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %v\n%q, want\n%q", err, got, want)
	}
	if _, err := engine.Logs(t.Context(), cfg, "stranger", 20); err == nil {
		t.Error("Croft read the log of a container that it doesn't know")
	}
}
