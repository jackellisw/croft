package setup_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/setup"
)

func TestWithout(t *testing.T) {
	const take, stop = "Take %s out of the apps that use it", "Stop %s and remove it"
	tests := []struct {
		name, before, app string
		now               bool
		title, why, done  string
		can, finishes     bool
		does              string
		parts             []string
		stops             string
	}{
		{
			name: "a download client finishes first", before: wanted("keeper, loader, sharer, tunnel", ""), app: "loader",
			title: "Send nothing new to Loader.", why: "Your films stay where they are.", done: "Loader gets nothing new. You can remove it when it has finished.",
			can: true, finishes: true,
			does:  "make folders, settings sharer, hold Loader, write file, compose up all, keep its library folder, keep Sharer",
			parts: []string{"Send nothing new to Loader"},
		},
		{
			name: "a download client goes now", before: wanted("keeper, loader, sharer, tunnel", ""), app: "loader", now: true,
			title: "Remove Loader.", why: "Your films stay where they are.", done: "Loader is gone. Its settings are still in your stack's folder.",
			can:   true,
			does:  "make folders, settings sharer, remove Loader, write file, compose up all, keep its library folder, keep Sharer",
			parts: []string{take, stop},
		},
		{
			name: "it gets nothing new already", before: wanted("keeper, loader, sharer, tunnel", "no_new_downloads: [loader]"), app: "loader",
			title: "Remove Loader.", why: "Your films stay where they are.", done: "Loader is gone. Its settings are still in your stack's folder.",
			does:  "make folders, settings sharer, remove Loader, write file, compose up all, keep its library folder, keep Sharer",
			parts: []string{take, stop},
		},
		{
			name: "nothing sends it anything", before: wanted("player, loader", ""), app: "loader",
			title: "Remove Loader.", why: "Your films stay where they are.", done: "Loader is gone. Its settings are still in your stack's folder.",
			does:  "make folders, write file, compose up all",
			parts: []string{stop},
		},
		{
			name: "films stream through it", before: wanted("keeper, loader, fountain", "no_new_downloads: [fountain]"), app: "fountain",
			title: "Remove Fountain.", why: "Films that come through Fountain stop playing until you add it again.", done: "Fountain is gone. Its settings are still in your stack's folder.",
			does:  "make folders, remove Fountain, write file, compose up all, keep its library folder, keep Loader",
			parts: []string{take, stop},
			stops: "croft-keeper", // Nothing streams any more, so it loses that folder.
		},
		{
			name: "a stack without films", before: wanted("shelver, loader", ""), app: "loader",
			title: "Remove Loader.", why: "Your library stays where it is.", done: "Loader is gone. Its settings are still in your stack's folder.",
			does:  "make folders, write file, compose up all",
			parts: []string{stop},
		},
		{
			name: "torrents went through it", before: wanted("keeper, sharer, tunnel", ""), app: "tunnel",
			title: "Remove Tunnel.", why: "Your films stay where they are. Sharer doesn't go through a VPN. A VPN hides you.", done: "Tunnel is gone. Its settings are still in your stack's folder.",
			does:  "make folders, settings sharer, move Sharer, write file, compose up all, keep its library folder, keep Sharer",
			parts: []string{take, stop},
			stops: "croft-sharer",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			known := linked(t)
			old := built(t, known, tt.before)
			next, leaving, err := old.Without("croft-"+tt.app, tt.now, known)
			if err != nil {
				t.Fatal(err)
			}
			now := running(&old)
			next.Settle(&old, now)
			if stops, err := next.Restarts(old); err != nil || strings.Join(stops, " ") != tt.stops {
				t.Errorf("Docker starts %q again, want %q (%v)", stops, tt.stops, err)
			}
			now.Read = func(string) ([]byte, error) { return nil, nil }
			w, err := next.Work(&old, now)
			if err != nil {
				t.Fatal(err)
			}
			if leaving.Title != tt.title || leaving.Why != tt.why || leaving.CanFinish != tt.can || leaving.Finishes != tt.finishes || w.Done != tt.done {
				t.Errorf("got %+v, and afterwards %q", leaving, w.Done)
			}
			// The choices go in croft.yaml, just before the Compose file changes.
			if got := told(w.Steps); got != strings.Replace(tt.does, "write file", "write file, write file", 1) {
				t.Errorf("Croft would\n%s, want\n%s", got, tt.does)
			}
			var want []string
			for _, part := range tt.parts {
				want = append(want, strings.Replace(part, "%s", strings.ToUpper(tt.app[:1])+tt.app[1:], 1))
			}
			if got := slices.Compact(leaving.Parts(w.Steps)); !slices.Equal(got, want) {
				t.Errorf("a person reads %q, want %q", got, want)
			}
		})
	}
}

func TestWithoutRefuses(t *testing.T) {
	for name, tt := range map[string]struct{ before, container, want string }{
		"another container":         {wanted("keeper, loader", ""), "stranger", "stranger isn't one"},
		"the only app":              {wanted("player", ""), "croft-player", "Player is the only app"},
		"the only download client":  {wanted("keeper, loader", ""), "croft-loader", "Keeper can't work without Loader. Add another app for that first"},
		"the last that takes films": {wanted("keeper, loader, sharer", "no_new_downloads: [loader]"), "croft-sharer", "Keeper can't work without Sharer"},
		"the only mount":            {wanted("streamer, mounter", ""), "croft-mounter", "Streamer can't work without Mounter"},
	} {
		for _, now := range []bool{false, true} {
			known := linked(t)
			old := built(t, known, tt.before)
			if _, _, err := old.Without(tt.container, now, known); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%s: got %v, want %q", name, err, tt.want)
			}
		}
	}
}

// What a person chose for a stack stays when only its apps change.
func TestWithKeepsTheRest(t *testing.T) {
	known := linked(t)
	old := built(t, known, wanted("keeper, loader, sharer, player", "open: [keeper, loader]\nno_new_downloads: [loader]\nspeed: light\n"))
	file := func(s setup.Stack, err error) string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		s.Settle(&old, running(&old))
		text, err := s.Compose()
		if err != nil {
			t.Fatal(err)
		}
		return string(text)
	}
	more := file(old.With([]string{"keeper", "loader", "sharer", "player", "tunnel"}, "", known))
	for _, want := range []string{"timezone: Europe/London", "speed: light", "no_new_downloads:\n    - loader\n", "open:\n    - keeper\n    - loader\n"} {
		if !strings.Contains(more, want) {
			t.Errorf("%q isn't in\n%s", want, more)
		}
	}
	less := file(old.With([]string{"keeper", "sharer", "player"}, "fastest", known))
	if strings.Contains(less, "no_new_downloads") || !strings.Contains(less, "open:\n    - keeper\n") || strings.Contains(less, "- loader") || !strings.Contains(less, "speed: fastest") {
		t.Errorf("without the loader, Croft wrote\n%s", less)
	}
}
