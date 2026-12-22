package web_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
)

var update = flag.Bool("update", false, "write the answers that the page's tests use")

// The page's tests use these answers. They come from the real code, so the page
// can't be tested against something that Croft never says.
func TestAnswers(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	stopped := at.Add(-16 * time.Minute)

	broken := stack()
	change(&broken, "rclone/running", func(r *engine.Result) {
		r.Status, r.Down, r.Say, r.Stopped = pack.Broken, true, "The mount died because rclone stopped.", &stopped
		r.Evidence = []string{"Container rclone stopped. Its last exit code was 137.", "It left a dead mount at /mnt/usenet."}
		r.Fix = &engine.Fix{Say: "Clear the dead mount, then start rclone again.", Command: "sudo umount -l /mnt/usenet && docker restart rclone"}
	})
	change(&broken, "jellyfin/plays@rclone", func(r *engine.Result) { r.Status, r.BlockedBy, r.Played = engine.Blocked, "rclone/running", false })

	untested := stack()
	change(&untested, "jellyfin/plays@rclone", func(r *engine.Result) { r.Status, r.NeedsYes, r.Played = pack.Unknown, true, false })

	fetch := stack()
	change(&fetch, "infinidysk/running", func(r *engine.Result) {
		r.Status, r.Down, r.Say = pack.Broken, true, "InfiniDysk isn't answering."
	})

	keyless := stack()
	for _, check := range []string{"folders", "warnings"} {
		keyless.Results = append(keyless.Results, engine.Result{
			ID: "sonarr/" + check, Container: "sonarr", App: "Sonarr", Status: pack.Unknown, Say: "Croft needs a key for Sonarr.",
			Evidence: []string{"It answered with HTTP status 401."}, Fix: &engine.Fix{Say: "Copy the API key from Sonarr's settings."},
		})
	}

	many := stack()
	many.Results = slices.Clone(broken.Results)
	change(&many, "sonarr/running", func(r *engine.Result) { r.Notes = []string{"An update is available"} })
	many.NotChecked = []string{"backup", "dns", "homepage", "photos", "watchtower"}

	for name, report := range map[string]engine.Report{
		"working": stack(), "broken": broken, "untested": untested, "many": many,
		"fetch": fetch, "keyless": keyless,
		"nothing": {NotChecked: []string{"homepage"}},
	} {
		got, err := json.MarshalIndent(overview.Build(report, at), "", "\t")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, '\n')
		file := "tests/" + name + ".json"
		if *update {
			if err := os.WriteFile(file, got, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(file) //nolint:gosec // The names are above.
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is out of date. Run go test ./web -update, then the page's tests.", file)
		}
	}
}

// stack is a working stack with one source on disk and one behind a mount.
func stack() engine.Report {
	r := engine.Report{
		Apps: []engine.App{
			{Container: "seerr", Name: "Seerr", Job: pack.RequestManager},
			{Container: "sonarr", Name: "Sonarr", Job: pack.SeriesManager},
			{Container: "radarr", Name: "Radarr", Job: pack.FilmManager},
			{Container: "prowlarr", Name: "Prowlarr", Job: pack.IndexerManager},
			{Container: "infinidysk", Name: "InfiniDysk", Job: pack.DownloadClient, Source: pack.UsenetStreamed},
			{Container: "sabnzbd", Name: "SABnzbd", Job: pack.DownloadClient, Source: pack.UsenetDownloaded},
			{Container: "rclone", Name: "rclone", Job: pack.StreamMount},
			{Container: "jellyfin", Name: "Jellyfin", Job: pack.MediaServer},
		},
		NotChecked: []string{"homepage", "watchtower"},
	}
	for _, a := range r.Apps {
		r.Results = append(r.Results, engine.Result{ID: a.Container + "/running", Container: a.Container, App: a.Name, Status: pack.OK, Say: a.Name + " is running."})
	}
	for id, place := range map[string]string{"jellyfin/plays": engine.Disk, "jellyfin/plays@rclone": "rclone"} {
		r.Results = append(r.Results, engine.Result{ID: id, Container: "jellyfin", App: "Jellyfin", Status: pack.OK, Say: "Jellyfin can read Example Film (2020).", Place: place, Played: true})
	}
	slices.SortFunc(r.Results[len(r.Apps):], func(a, b engine.Result) int { return len(a.ID) - len(b.ID) })
	return r
}

func change(r *engine.Report, id string, f func(*engine.Result)) {
	f(&r.Results[slices.IndexFunc(r.Results, func(res engine.Result) bool { return res.ID == id })])
}
