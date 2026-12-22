package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

func TestRestartFromThePage(t *testing.T) {
	known, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	player := known[slices.IndexFunc(known, func(p pack.Pack) bool { return p.Job == pack.MediaServer && p.Run != nil && p.Run.Image != "" })]
	// It has no network, so Croft has nothing to ask it.
	films := func(running bool) string {
		return fmt.Sprintf(`{"ID":"films","Name":"/films","State":{"Running":%v},"Config":{"Image":%q},"HostConfig":{"NetworkMode":"none"}}`, running, player.Run.Image)
	}
	t.Setenv(stackEnv, everything)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, films(true)))
	work, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindRestart, Of: "films", Reads: true})
	if err != nil {
		t.Fatal(err)
	}
	if work.Title != "Restart "+player.Name+"." || len(work.Plan.Steps) != 1 || work.Plan.Steps[0].Command() != "docker restart films" || !work.CanRead || !work.Plan.Reads {
		t.Errorf("got %+v", work)
	}
	if again, err := work.Again(t.Context()); err != nil || again.ID != work.Plan.ID {
		t.Errorf("the plan isn't the same a second time: %v", err)
	}
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t, films(false)))
	if _, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindRestart, Of: "films"}); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Errorf("a stopped app: %v", err)
	}
	if _, err := makeWork(t.Context(), "", api.Ask{Kind: api.KindRestart, Of: "other"}); err == nil {
		t.Error("Croft would restart a container that it doesn't know")
	} else if _, ok := errors.AsType[engine.Refusal](err); !ok {
		t.Errorf("the person can't read why: %v", err)
	}
}

// A stack without anything to tune gets a reason, and not an empty plan.
func TestSpeedFromThePage(t *testing.T) {
	t.Setenv(stackEnv, everything)
	t.Setenv("DOCKER_HOST", "unix://"+serveSocket(t))
	for want, ask := range map[string]api.Ask{
		"no speed setting that Croft can change": {Kind: api.KindPace, Of: "light"},
		"doesn't know that speed setting":        {Kind: api.KindPace, Of: "warp"},
		"doesn't see that provider in your apps": {Kind: api.KindConnections, Of: "news.example.test", Connections: 20},
	} {
		_, err := makeWork(t.Context(), "", ask)
		if _, ok := errors.AsType[engine.Refusal](err); !ok || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}
