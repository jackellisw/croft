package web_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/handoff"
	"github.com/jackellisw/croft/internal/hide"
	"github.com/jackellisw/croft/internal/pack"
)

// What a person gets to copy for their agent, about a problem and about a job.
func TestHandoffs(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	stopped := at.Add(-16 * time.Minute)
	report := stack()
	report.Results = slices.Clone(report.Results)
	change(&report, "rclone/running", func(r *engine.Result) {
		r.Status, r.Down, r.Say, r.Stopped = pack.Broken, true, "The mount died because rclone stopped.", &stopped
		r.Evidence = []string{"Container rclone stopped. Its last exit code was 137.", "It left a dead mount at /mnt/usenet."}
		r.Fix = &engine.Fix{Say: "Clear the dead mount, then start rclone again.", Command: "sudo umount -l /mnt/usenet && docker restart rclone", Steps: steps}
	})
	change(&report, "jellyfin/plays@rclone", func(r *engine.Result) { r.Status, r.BlockedBy, r.Played = engine.Blocked, "rclone/running", false })

	hider := hide.New([]string{"0123456789abcdef0123456789abcdef"}, []hide.Service{{Label: "[service 1]", Names: []string{"Example News"}}})
	facts := &engine.Facts{Hide: hider, Apps: []engine.Fact{
		{
			Container: "rclone", Image: "rclone/rclone:1.70.3", State: "stopped at 2026-12-21 21:14:00 with exit code 137", Networks: []string{"media"},
			Folders: []engine.Seen{{Here: "/mnt", Inside: "/mnt"}, {Here: "/srv/rclone", Inside: "/config/rclone", ReadOnly: true}},
			Log: []string{
				"2026-12-21T21:12:41.101Z INFO  : vfs cache: cleaned: objects 41 (was 41) in use 1",
				"2026-12-21T21:13:41.101Z INFO  : vfs cache: cleaned: objects 42 (was 42) in use 1",
				"2026-12-21T21:13:58.440Z ERROR : films: Failed to read: Get \"https://webdav:hunter2@news.example.com/films\": context deadline exceeded",
				"2026-12-21T21:14:00.002Z Killed",
			},
		},
		{
			Container: "jellyfin", Image: "jellyfin/jellyfin:10.11.5", State: "running", Networks: []string{"media"},
			Folders: []engine.Seen{{Here: "/srv/jellyfin", Inside: "/config"}, {Here: "/mnt", Inside: "/mnt", ReadOnly: true}},
			Log:     []string{"2026-12-21T21:15:12.300Z [ERR] Error processing request: Transport endpoint is not connected : '/mnt/usenet'"},
		},
	}}
	changes := []api.Event{{Title: "Update rclone from 1.70.2 to 1.70.3", Started: at.Add(-26 * time.Hour), Result: "worked", Say: "Updated."}}

	problem, err := handoff.OfProblem(report, "rclone/running", at)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile("tests/job-back.json")
	if err != nil {
		t.Fatal(err)
	}
	var back api.Job
	if err := json.Unmarshal(text, &back); err != nil {
		t.Fatal(err)
	}
	job, err := handoff.OfJob(back, &report, at.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]handoff.Case{"handoff-problem": problem, "handoff-job": job} {
		c.Facts, c.Hide, c.Changes = facts, hider, changes
		compare(t, name, api.Handoff{Text: c.Text()})
	}
}
