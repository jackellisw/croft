package engine_test

import (
	"maps"
	"testing"

	"github.com/jackellisw/croft/internal/mounts"
)

// senderPack is an app that streams films. By default another app mounts them.
const senderPack = `
format: 1
id: sender
name: Sender
job: download-client
source: debrid
recognise: {images: [test/sender]}
provides: [streams]
run:
  image: example.org/test/sender
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
  folders: {config: /config}
api: {port: web}
calls:
  hello: {get: /hello, effect: none}
  accounts: {get: /accounts, effect: none}
checks:
  - id: answers
    call: hello
    must: {at: name, exists: true}
    ok: Sender answers.
    broken: Sender isn't answering.
  - id: accounts
    after: [answers]
    call: accounts
    must: {at: state, is: good}
    down: true
    ok: Sender's account works.
    broken: Sender's account has expired.
backup: {include: [/config]}
`

// When the app behind a mount fails, the mount and the films in it fail too.
// That is still one problem.
func TestOneFaultBehindAMount(t *testing.T) {
	const expired = `{"state":"expired"}`
	tests := []struct {
		name  string
		fault func(*stack)
		// want lists the results that differ from a healthy stack.
		want map[string]string
	}{
		{"healthy", func(*stack) {}, nil},
		{
			"its account has expired",
			func(s *stack) { s.answers["/accounts"] = expired; delete(s.answers, "/file/10000000") },
			map[string]string{"sender/accounts": "broken", "films/plays@source": "blocked sender/accounts"},
		},
		{
			// The mount can hold a copy of what somebody played before.
			"its account has expired, and the film still plays",
			func(s *stack) { s.answers["/accounts"] = expired },
			map[string]string{"sender/accounts": "broken"},
		},
		{
			"its account has expired, and nobody asked to read media",
			func(s *stack) { s.answers["/accounts"] = expired; s.media = false },
			map[string]string{"sender/accounts": "broken", "films/plays@source": "blocked sender/accounts"},
		},
		{
			"it stopped, and the mount hangs",
			func(s *stack) { s.stopSender(); s.folders["/srv/mnt/remote"] = mounts.Stuck },
			map[string]string{"sender/running": "broken", "source/mount": "blocked sender/running", "films/plays@source": "blocked sender/running", "films/folders@source": "blocked sender/running"},
		},
		{
			"it stopped, and the mount gives an error",
			func(s *stack) { s.stopSender(); s.folders["/srv/mnt/remote"] = mounts.Failed },
			map[string]string{"sender/running": "broken", "source/mount": "blocked sender/running", "films/plays@source": "blocked sender/running", "films/folders@source": "blocked sender/running"},
		},
		{
			// A mount without a program behind it has its own cause.
			"it stopped, and the mount died",
			func(s *stack) { s.stopSender(); s.folders["/srv/mnt/remote"] = mounts.Dead },
			map[string]string{"sender/running": "broken", "source/mount": "broken", "films/plays@source": "blocked source/mount", "films/folders@source": "blocked source/mount"},
		},
		{
			// Croft can't tell which of the two is behind the mount.
			"another app that streams films still works",
			func(s *stack) {
				s.containers = append(s.containers, container("spare", "test/sender", nil, "rprivate"))
				s.stopSender()
				s.folders["/srv/mnt/remote"] = mounts.Stuck
			},
			map[string]string{"sender/running": "broken", "spare/running": "ok", "spare/answers": "ok", "spare/accounts": "ok", "source/mount": "broken", "films/plays@source": "blocked source/mount", "films/folders@source": "blocked source/mount"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := withSender("rprivate")
			tt.fault(s)
			want := map[string]string{
				"films/running": "ok", "films/answers": "ok", "films/folders": "ok", "films/plays": "ok", "films/plays@source": "ok",
				"source/running": "ok", "source/mount": "ok",
				"sender/running": "ok", "sender/answers": "ok", "sender/accounts": "ok",
			}
			maps.Copy(want, tt.want)
			if tt.want["sender/running"] != "" {
				want["sender/answers"], want["sender/accounts"] = "blocked sender/running", "blocked sender/running"
			}
			if got := statuses(s.check(t)); !maps.Equal(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
}

// An app that streams films can also mount them itself. Then it shares a folder
// back to the machine, and no other app is behind its mount.
func TestStreamsThroughItsOwnMount(t *testing.T) {
	s := withSender("rshared")
	s.containers = append(s.containers[:1], s.containers[2]) // No other app mounts anything.
	got := statuses(s.check(t))
	if got["sender/mount"] != "ok" || got["films/plays@sender"] != "ok" {
		t.Errorf("healthy: got %v", got)
	}

	s.answers["/accounts"] = `{"state":"expired"}`
	delete(s.answers, "/file/10000000")
	got = statuses(s.check(t))
	if got["sender/accounts"] != "broken" || got["sender/mount"] != "ok" || got["films/plays@sender"] != "blocked sender/accounts" {
		t.Errorf("its account has expired: got %v", got)
	}

	s.folders["/srv/mnt/remote"] = mounts.Dead
	if got := statuses(s.check(t)); got["sender/mount"] != "broken" {
		t.Errorf("its mount died: got %v", got)
	}
}

func withSender(propagation string) *stack {
	s := healthy()
	s.containers = append(s.containers, container("sender", "test/sender", nil, propagation))
	s.answers["/hello"], s.answers["/accounts"] = `{"name":"sender"}`, `{"state":"good"}`
	s.more = senderPack
	return s
}

func (s *stack) stopSender() {
	s.containers[2]["State"] = map[string]any{"ExitCode": 1}
}
