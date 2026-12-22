package setup_test

import (
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
)

// The key is the example from the manual of wg.
const secret = "yAnz5TF+lXXJte14tji3zlMNq+hd2rYUIgJBgB3fBmk=" //nolint:gosec // Nobody uses it.

const wireGuard = `[Interface]
PrivateKey = ` + secret + `
Address = 10.64.222.21/32
[Peer]
PublicKey = xTIBA5rboUvnH4htodjb6e697QjLERt1NAB4mZqp8Dg=
Endpoint = 203.0.113.7:51820
`

// typing is a stack whose tunnel takes a file.
func typing(t *testing.T, apps string) setup.Stack {
	t.Helper()
	known := packs(t)
	for i, p := range known {
		if p.ID == "tunnel" {
			known[i].Run.Takes = &pack.Takes{File: "WireGuard file", Format: "wireguard", Path: "/tunnel/wireguard/wg0.conf", Env: map[string]string{"TYPE": "wireguard", "FROM": "a file"}}
		}
	}
	s, err := setup.Read([]byte(wanted(apps, "")), known)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestTake(t *testing.T) {
	const at = "/srv/media/settings/tunnel/config/wireguard/wg0.conf"
	for name, tt := range map[string]struct {
		files map[string]string
		over  bool
		fails string
	}{
		"nothing is there":          {},
		"another file is there":     {map[string]string{at: "old"}, true, ""},
		"the details are the same":  {map[string]string{"/srv/media/tunnel.env": "FROM=a file\nTYPE=wireguard\n"}, false, ""},
		"there are details already": {map[string]string{"/srv/media/tunnel.env": "TYPE=openvpn\n"}, false, "there is a file at /srv/media/tunnel.env already"},
	} {
		t.Run(name, func(t *testing.T) {
			s := typing(t, "sharer, tunnel")
			if err := s.Take(map[string]string{"tunnel": wireGuard}, nil); err != nil {
				t.Fatal(err)
			}
			if d := s.Details(); len(d) != 0 {
				t.Errorf("Croft still asks for %+v", d)
			}
			now := running(nil)
			now.Read = func(file string) ([]byte, error) {
				if text, ok := tt.files[file]; ok {
					return []byte(text), nil
				}
				return nil, nil
			}
			work, err := s.Work(nil, now)
			if tt.fails != "" {
				if err == nil || !strings.Contains(err.Error(), tt.fails) {
					t.Errorf("got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var files []engine.File
			for _, step := range work.Steps {
				if strings.Contains(step.Say()+step.Command(), secret) {
					t.Errorf("the plan holds the key: %+v", step)
				}
				if step.Do == engine.WriteFile && step.Container == "croft-tunnel" {
					files = append(files, *step.File)
				}
			}
			if len(files) != 2 || files[0].Path != "/srv/media/tunnel.env" || files[0].Text != "FROM=a file\nTYPE=wireguard\n" || files[1].Path != at || files[1].Typed != "WireGuard file" || files[1].Over != tt.over {
				t.Errorf("Croft would write %+v", files)
			}
			if !strings.Contains(work.Steps[0].Command(), "/settings/tunnel/config/wireguard") {
				t.Errorf("Croft doesn't make the folder: %s", work.Steps[0].Command())
			}
		})
	}
}

func TestTakeSaysWhatIsWrong(t *testing.T) {
	for name, tt := range map[string]struct{ app, text, want string }{
		"no key":            {"tunnel", strings.Replace(wireGuard, "PrivateKey", "Nothing", 1), "a line for PrivateKey, and this one doesn't"},
		"not a file at all": {"tunnel", "hello", "PrivateKey, Address, PublicKey, Endpoint"},
		"a name":            {"tunnel", strings.Replace(wireGuard, "203.0.113.7", "vpn.example.test", 1), "must be an IP address"},
		"two servers":       {"tunnel", wireGuard + "[Peer]\nPublicKey = x\n", "more than one server"},
		"the wrong app":     {"sharer", wireGuard, `no use for a file for "sharer"`},
		"an app not wanted": {"player", wireGuard, `no use for a file for "player"`},
	} {
		s := typing(t, "sharer, tunnel")
		err := s.Take(map[string]string{tt.app: tt.text}, nil)
		if err == nil || !strings.Contains(err.Error(), tt.want) || strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), "example.test") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Case and comments mean nothing in this format.
	s := typing(t, "sharer, tunnel")
	if err := s.Take(map[string]string{"tunnel": "# mine\n" + strings.ReplaceAll(strings.ToLower(wireGuard), " = ", "=")}, nil); err != nil {
		t.Error(err)
	}
}

func TestNew(t *testing.T) {
	w := setup.Wanted{Folder: "/srv/media", User: "1000:1001", Timezone: "Europe/London", Apps: []string{"player", "keeper", "sharer"}}
	s, err := setup.New(w, packs(t))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	now := running(nil)
	now.Read = func(file string) ([]byte, error) {
		if text, ok := files[file]; ok {
			return []byte(text), nil
		}
		return nil, nil
	}
	list := func() (engine.File, error) {
		work, err := s.Work(nil, now)
		for _, step := range work.Steps {
			if step.File != nil && step.File.Path == s.List() {
				return *step.File, err
			}
		}
		return engine.File{}, err
	}
	first, err := list()
	if err != nil || first.Old != "" {
		t.Fatalf("%+v, %v", first, err)
	}
	// croft setup reads the same stack from the file.
	again, err := setup.Read([]byte(first.Text), packs(t))
	if err != nil {
		t.Fatalf("%v in\n%s", err, first.Text)
	}
	a, errA := s.Compose()
	b, errB := again.Compose()
	if errA != nil || errB != nil || string(a) != string(b) {
		t.Errorf("croft setup would build another stack from\n%s", first.Text)
	}
	// A second try replaces what Croft wrote, but not what somebody edited.
	files[s.List()] = first.Text
	if next, err := list(); err != nil || next.Old != first.Text {
		t.Errorf("a second try: %+v, %v", next, err)
	}
	files[s.List()] = first.Text + "# mine\n"
	if _, err := list(); err == nil || !strings.Contains(err.Error(), "Croft didn't write it") {
		t.Errorf("an edited file: %v", err)
	}

	sum, err := s.Summary()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(sum.Apps, " ") != "Player Keeper Sharer" || strings.Join(sum.Open, " ") != "Player" || len(sum.Folders) != 3 || sum.Folders[0].Path != "/srv/media/data/library" {
		t.Errorf("the summary is %+v", sum)
	}
}
