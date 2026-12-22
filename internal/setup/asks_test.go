package setup_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/internal/setup"
	"github.com/jackellisw/croft/internal/signin"
)

const secretiveFile = "/srv/media/settings/secretive/config/config.yml" //nolint:gosec // It is only a path.

// secretive is an app with an image that isn't public, and questions of its own.
var secretive = made("secretive", "download-client", `
source: debrid
run:
  image: registry.example/private/secretive
  version: latest
  sign_in: {name: Example sign-in, say: Only members can have it., user: Example name, token: Example token, note: It opens everything., ended: your membership has ended}
  ports: {web: 9999}
  folders: {config: /config}
  asks:
    - {ask: service, name: Your service, what: your service, say: Copy it., fields: [
        {id: kind, name: Service, options: [{id: one, name: One}, {id: two, name: Two}]}, {id: token, name: API token, secret: true}]}
    - {ask: extra, name: An extra key, what: your extra key, say: You can skip this., optional: true, fields: [{id: key, name: API key, secret: true}]}
  files:
    - path: /config/config.yml
      text: |
        kind: {service.kind}
        token: {service.token}
        extra: "{extra.key}"
`+api)

func asks(change ...[2]string) map[string]string {
	typed := map[string]string{
		"service.kind": "two", "service.token": typedSecret,
		"sign-in-secretive.name": "someone", "sign-in-secretive.token": typedSecret + "-3", "sign-in-secretive.keep": "yes",
	}
	for _, c := range change {
		typed[c[0]] = c[1]
	}
	return typed
}

func hidden(t *testing.T) setup.Stack {
	t.Helper()
	p, err := pack.Parse([]byte(secretive))
	if err != nil {
		t.Fatal(err)
	}
	s, err := setup.Read([]byte(wanted("secretive, player", "")), append(packs(t), p))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAsks(t *testing.T) {
	for _, tt := range []struct {
		name  string
		typed map[string]string
		// here means that the image is on this machine, and there that the app has settings.
		here, there bool
		// needed are the questions that come back, if any.
		needed []string
		// file is what the settings end with, and pulls whether Croft downloads the image.
		file  string
		pulls bool
		say   string
	}{
		{name: "everything", typed: asks(), file: "kind: two\ntoken: {typed service.token}\nextra: \"\"\n", pulls: true},
		{name: "with the extra key", typed: asks([2]string{"extra.key", typedSecret}), file: "extra: \"{typed extra.key}\"\n", pulls: true},
		{name: "nothing", needed: []string{"service", "sign-in-secretive"}},
		{name: "no sign-in", typed: map[string]string{"service.kind": "one", "service.token": typedSecret}, needed: []string{"sign-in-secretive"}},
		{name: "the image is here", typed: map[string]string{"service.kind": "one", "service.token": typedSecret}, here: true, file: "kind: one\n"},
		{name: "it ran before", typed: asks(), there: true, pulls: true, say: "What you typed for it changes nothing"},
		{name: "it ran before, and there is nothing to ask", here: true, there: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := hidden(t)
			if err := s.Take(tt.typed, nil); err != nil {
				t.Fatal(err)
			}
			now := running(nil)
			now.Has = func(string) bool { return tt.here }
			now.Read = func(file string) ([]byte, error) {
				if tt.there && file == secretiveFile {
					return []byte("kind: old\n"), nil
				}
				return nil, nil
			}
			now.SignIns = engine.SignIns{Folder: signin.Folder(t.TempDir()), Typed: tt.typed}
			work, err := s.Work(nil, now)
			if u, ok := errors.AsType[setup.Unanswered](err); ok || tt.needed != nil {
				var ids []string
				for _, q := range u.Needed {
					ids = append(ids, string(q.Ask))
				}
				if !slices.Equal(ids, tt.needed) || !strings.HasPrefix(u.Error(), "croft needs your ") {
					t.Errorf("Croft asks for %q: %v", ids, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pulls, file := false, ""
			for _, step := range work.Steps {
				if step.Do == engine.Pull && step.Container == "croft-secretive" {
					pulls = true
					if step.Image != "registry.example/private/secretive:latest" || step.SignIn == nil || !step.SignIn.Keep {
						t.Errorf("Croft would download %+v", step)
					}
				}
				if step.Do == engine.WriteFile && step.Container == "croft-secretive" {
					file = step.File.Text
					if !step.File.Settings || step.File.Path != secretiveFile {
						t.Errorf("Croft would write %+v", step.File)
					}
				}
			}
			if pulls != tt.pulls || !strings.HasSuffix(file, tt.file) && !strings.HasPrefix(file, tt.file) || (file == "") != (tt.file == "") {
				t.Errorf("downloads it: %v, and writes %q", pulls, file)
			}
			if !strings.Contains(work.Say, tt.say) {
				t.Errorf("says %q", work.Say)
			}
			text, err := json.Marshal(work)
			for _, step := range work.Steps {
				text = append(text, step.Say()+step.Command()...)
			}
			if compose, wrong := s.Compose(); wrong == nil {
				text = append(text, compose...)
			}
			if err != nil || strings.Contains(string(text), typedSecret) || strings.Contains(string(text), "someone") {
				t.Errorf("the plan holds what somebody typed: %s, %v", text, err)
			}
		})
	}
}

func TestAsksSayWhatIsWrong(t *testing.T) {
	for want, typed := range map[string]map[string]string{
		"your service has no API token":                      asks([2]string{"service.token", ""}),
		"the service must be one of those that Croft lists":  asks([2]string{"service.kind", "three"}),
		"the API token has a character that Croft can't use": asks([2]string{"service.token", typedSecret + "\"#"}),
		"your Example sign-in has no example token":          asks([2]string{"sign-in-secretive.token", ""}),
		"the keep it for updates must be one of those":       asks([2]string{"sign-in-secretive.keep", "maybe"}),
		`doesn't ask for "sign-in-player.token"`:             asks([2]string{"sign-in-player.token", typedSecret}),
	} {
		s := hidden(t)
		if err := s.Take(typed, nil); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), typedSecret) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
