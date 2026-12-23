package engine_test

import (
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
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

// An app can keep something for a person who is signed in, and Croft has no key
// that opens it. That is no fault, and the pack says why Croft can't tell.
func TestRefusesWithoutAKey(t *testing.T) {
	const say = "Sender shows its accounts only to somebody who is signed in."
	for _, tt := range []struct {
		name, refused, say, short string
	}{
		{"the pack says why", "    refused: {say: " + say + ", short: Sender hides its accounts}\n", say, "Sender hides its accounts"},
		{"the pack says nothing", "", "Sender refused to answer Croft.", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := mountsItself()
			s.more = strings.Replace(senderPack, "    down: true\n", "    down: true\n"+tt.refused, 1)
			s.locked = "/accounts"
			report := s.check(t)
			i := slices.IndexFunc(report.Results, func(r engine.Result) bool { return r.ID == "sender/accounts" })
			if r := report.Results[i]; r.Status != pack.Unknown || r.Say != tt.say || r.Short != tt.short && tt.short != "" || r.Fix != nil {
				t.Errorf("got %+v", r)
			}
			if got := statuses(report); got["films/plays@sender"] != "ok" || got["sender/mount"] != "ok" {
				t.Errorf("the rest has to work: %v", got)
			}
		})
	}
}

func withSender(propagation string) *stack {
	s := healthy()
	s.containers = append(s.containers, container("sender", "test/sender", nil, propagation))
	s.answers["/hello"], s.answers["/accounts"] = `{"name":"sender"}`, `{"state":"good"}`
	s.more = senderPack
	return s
}

// mountsItself is a stack in which no other app mounts anything.
func mountsItself() *stack {
	s := withSender("rshared")
	s.containers = append(s.containers[:1], s.containers[2])
	return s
}

func (s *stack) stopSender() {
	s.containers[2]["State"] = map[string]any{"ExitCode": 1}
}

// loadingPack is an app that mounts the films it streams, and that needs a while
// to load them. It says so with an HTTP status, or in its answer.
var loadingPack = strings.NewReplacer("  - id: accounts\n    after: [answers]\n    call: accounts\n    must: {at: state, is: good}\n    down: true\n",
	"  - id: library\n    after: [answers]\n    call: accounts\n    must: {at: state, is: good}\n    down: true\n    loading: {LOADING, say: Sender is still loading.}\n").Replace(senderPack)

// While an app loads its library, its folder can look empty, dead or stuck.
// That is no fault. Croft must not blame the mount, and must not offer to
// restart anything, because then the loading begins again.
func TestStillLoading(t *testing.T) {
	const busy = `{"state":"busy"}`
	ways := []struct {
		name, when string
		loading    func(*stack)
	}{
		{"it says so with an HTTP status", "status: 503", func(s *stack) { delete(s.answers, "/accounts") }},
		{"it says so in its answer", "when: {at: state, is: busy}", func(s *stack) { s.answers["/accounts"] = busy }},
	}
	states := map[string]func(*stack){
		"a mount that opens": func(*stack) {},
		"a dead mount":       func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Dead },
		"a stuck mount":      func(s *stack) { s.folders["/srv/mnt/remote"] = mounts.Stuck },
		"no mount yet": func(s *stack) {
			s.table = s.table[:1]
			s.gone = []string{"/srv/mnt/remote/a/film.mkv"}
			delete(s.answers, "/file/10000000")
		},
	}
	mounter := map[string]func() *stack{
		"sender": mountsItself,
		"source": func() *stack { return withSender("rprivate") },
	}
	for i := range len(ways) * len(mounter) {
		way, by := ways[i/2], []string{"sender", "source"}[i%2]
		for name, state := range states {
			t.Run(way.name+", "+name+", by "+by, func(t *testing.T) {
				s := mounter[by]()
				s.more = strings.Replace(loadingPack, "LOADING", way.when, 1)
				way.loading(s)
				state(s)
				r := s.check(t)
				got := statuses(r)
				if got["sender/library"] != "unknown" || got[by+"/mount"] != "blocked sender/library" {
					t.Errorf("got %v", got)
				}
				if playing, asked := got["films/plays@"+by]; asked && playing != "blocked sender/library" {
					t.Errorf("playing a film from it is %s", playing)
				}
				for _, result := range r.Results {
					if result.Status == pack.Broken || result.Fix != nil {
						t.Errorf("%s is %s, and offers %+v", result.ID, result.Say, result.Fix)
					}
				}
				for _, container := range []string{"sender", by, "films"} {
					if names, no := restarts(t, r, container); len(names) > 0 || !strings.Contains(no, "ready") {
						t.Errorf("a restart of %s is offered: %q (%q)", container, names, no)
					}
				}
			})
		}
	}

	t.Run("ready", func(t *testing.T) {
		s := mountsItself()
		s.more = strings.Replace(loadingPack, "LOADING", "status: 503", 1)
		if got := statuses(s.check(t)); got["sender/library"] != "ok" || got["sender/mount"] != "ok" || got["films/plays@sender"] != "ok" {
			t.Errorf("got %v", got)
		}
	})
}

// The page about storage must not call it a dead mount either.
func TestStorageWhileLoading(t *testing.T) {
	for i, state := range []mounts.State{mounts.Live, mounts.Dead, mounts.Stuck, mounts.Dead} {
		s := mountsItself()
		if i == 3 {
			s = withSender("rprivate")
		}
		app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
		t.Cleanup(app.Close)
		s.folders["/srv/mnt/remote"] = state
		text := strings.NewReplacer("LOADING", "status: 503", "PORT", strconv.Itoa(app.Listener.Addr().(*net.TCPAddr).Port)).Replace(loadingPack)
		got, err := engine.StorageOf(t.Context(), s.config(t, parse(t, providerPack), parse(t, text)))
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(got.Places, func(p engine.Place) bool { return p.Path == "/srv/mnt/remote" })
		if i < 0 || got.Places[i].Status != pack.Unknown || got.Places[i].Say != "Sender is still loading." {
			t.Errorf("a %s mount: got %+v", state, got.Places)
		}
	}
}
