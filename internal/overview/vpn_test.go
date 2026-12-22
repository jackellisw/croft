package overview_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

// withVPN is the usual stack, with torrents that go through a VPN.
func withVPN() engine.Report {
	r := stack()
	r.Apps = append(
		r.Apps,
		engine.App{Container: "sharer", Name: "Sharer", Job: pack.DownloadClient, Source: pack.Torrents, NetworkOf: "tunnel"},
		engine.App{Container: "tunnel", Name: "Tunnel", Job: pack.VPN},
	)
	r.Results = append(
		r.Results,
		engine.Result{ID: "sharer/running", Container: "sharer", App: "Sharer", Status: pack.OK, Say: "Sharer is fine."},
		engine.Result{ID: "sharer/moving", Container: "sharer", App: "Sharer", Status: pack.OK, Say: "It moves."},
		engine.Result{ID: "tunnel/connected", Container: "tunnel", App: "Tunnel", Status: pack.OK, Say: "The VPN is up."},
	)
	return r
}

func TestVPNIsPartOfFetching(t *testing.T) {
	r := withVPN()
	o := overview.Build(r, stopped)
	want := []string{
		"Usenet, streamed, Working: Find, Fetch, Mount, Play",
		"Usenet, downloaded, Working: Find, Fetch, Play",
		"Torrents, Working: Find, Fetch, Play",
	}
	if got := chains(o); !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if got := o.Sources[2].Steps[1].Apps; !slices.Equal(got, []string{"Sharer", "Tunnel"}) {
		t.Errorf("torrents are fetched by %q", got)
	}

	fail(&r, "tunnel/connected", "The VPN is down.")
	block(&r, "sharer/moving", "tunnel/connected")
	o = overview.Build(r, stopped)
	if got, want := strings.Join(o.Headline, " "), "New films from torrents won't arrive. The VPN is down."; got != want {
		t.Errorf("headline %q, want %q", got, want)
	}
	if o.Sources[0].Status != pack.OK || o.Sources[1].Status != pack.OK || o.Sources[2].Summary != "Broken at Fetch" {
		t.Errorf("a VPN breaks only what uses it: %q", chains(o))
	}
	if got := o.Sources[2].Steps[1].Details; len(got) != 1 || !strings.HasPrefix(got[0].Text, "Sharer uses this VPN,") || !strings.Contains(got[0].Text, "Croft hasn't checked") {
		t.Errorf("it doesn't say what the VPN is for: %+v", got)
	}
}

// Nothing that Croft knows uses the VPN, so it can't say what stops without it.
func TestVPNForAnAppCroftDoesNotKnow(t *testing.T) {
	r := withVPN()
	r.Apps = slices.DeleteFunc(r.Apps, func(a engine.App) bool { return a.Container == "sharer" })
	r.Results = slices.DeleteFunc(r.Results, func(res engine.Result) bool { return res.Container == "sharer" })
	o := overview.Build(r, stopped)
	if got := chains(o); len(got) != 3 || got[2] != "VPN, Working: Fetch" {
		t.Errorf("got %q", got)
	}
	if want := "That includes reading part of a real film from each source."; o.Note != want {
		t.Errorf("note %q, want %q", o.Note, want)
	}
	fail(&r, "tunnel/connected", "The VPN is down.")
	o = overview.Build(r, stopped)
	if got := strings.Join(o.Headline, " "); got != "The VPN is down." {
		t.Errorf("headline %q", got)
	}
	set(&r, "tunnel/connected", func(res *engine.Result) { res.Status = pack.Unknown })
	if got := strings.Join(overview.Build(r, stopped).Headline, " "); got != "No problems found, but Croft couldn't check everything." {
		t.Errorf("headline %q", got)
	}
}

// Going without a VPN is a choice. Croft says so, but it isn't a warning.
func TestRemarkIsNotAWarning(t *testing.T) {
	r := withVPN()
	set(&r, "sharer/moving", func(res *engine.Result) {
		res.Status, res.Say, res.Remark = pack.Skipped, "Sharer doesn't go through a VPN.", "That may be fine."
	})
	for _, status := range []pack.Status{pack.OK, pack.Broken} {
		set(&r, "sharer/running", func(res *engine.Result) { res.Status = status })
		o := overview.Build(r, stopped)
		step := o.Sources[2].Steps[1]
		last := step.Details[len(step.Details)-1]
		if step.Status != status || last.Title != "Sharer doesn't go through a VPN" || !slices.Equal(last.Notes, []string{"That may be fine."}) {
			t.Errorf("%s: got %+v", status, step)
		}
		if strings.Contains(o.Sources[2].Summary, "warning") {
			t.Errorf("it counts as a warning: %q", o.Sources[2].Summary)
		}
	}
}
