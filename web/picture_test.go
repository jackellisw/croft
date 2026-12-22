package web_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/overview"
	"github.com/jackellisw/croft/internal/pack"
	"github.com/jackellisw/croft/packs"
)

// The new pages' tests use these. Each is one state of the same stack of 9 apps.
func TestPicture(t *testing.T) {
	at := time.Date(2026, 12, 21, 21, 30, 0, 0, time.UTC)
	stopped := at.Add(-16 * time.Minute)
	all, err := pack.Load(packs.FS)
	if err != nil {
		t.Fatal(err)
	}
	paint := func(name string, faults ...func(*engine.Report)) {
		r := richStack(t, all)
		for _, fault := range faults {
			fault(&r)
		}
		compare(t, "picture-"+name, overview.Paint(r, "media", at))
	}

	untested := func(r *engine.Report) {
		change(r, "jellyfin/plays-a-file@rclone", func(res *engine.Result) {
			res.Status, res.NeedsYes, res.Played = pack.Unknown, true, false
			res.Say = "Croft hasn't tested whether Jellyfin can play from the mount. The test reads part of a real file, which can use data from your provider."
		})
	}
	deadMount := func(r *engine.Report) {
		change(r, "rclone/running", func(res *engine.Result) {
			res.Status, res.Down, res.Say, res.Short, res.Stopped = pack.Broken, true, "The mount died because rclone stopped.", "rclone stopped", &stopped
			res.Evidence = []string{"Container rclone stopped. Its last exit code was 137.", "It left a dead mount at /srv/media/streams."}
			res.Fix = &engine.Fix{Say: "Clear the dead mount, then start rclone again.", Command: "sudo umount -l /srv/media/streams && docker restart rclone", Steps: []engine.Step{
				{Do: engine.Unmount, Container: "rclone", Image: "sha256:1f2e", Path: "/srv/media/streams"},
				{Do: engine.Start, Container: "rclone"},
			}}
		})
		wait(r, "rclone/running", "rclone/mount", "jellyfin/sees-mount@rclone", "jellyfin/plays-a-file@rclone", "radarr/sees-mount@rclone", "sonarr/sees-mount@rclone")
		cannotRestart(r, "rclone", "jellyfin", "radarr", "sonarr")
	}
	stoppedApp := func(r *engine.Report) {
		change(r, "sabnzbd/running", func(res *engine.Result) {
			res.Status, res.Down, res.Say, res.Stopped = pack.Broken, true, "SABnzbd stopped.", &stopped
			res.Evidence = []string{"Container sabnzbd stopped. Its last exit code was 0."}
			res.Fix = &engine.Fix{Say: "Start it again.", Command: "docker start sabnzbd", Steps: []engine.Step{{Do: engine.Start, Container: "sabnzbd"}}}
		})
		wait(r, "sabnzbd/running", "sabnzbd/answers", "radarr/reaches-download-client@sabnzbd", "sonarr/reaches-download-client@sabnzbd", "radarr/download-clients", "sonarr/download-clients")
		cannotRestart(r, "sabnzbd")
	}
	keyless := func(r *engine.Report) {
		for i := range r.Results {
			if res := &r.Results[i]; res.Container == "jellyfin" && (strings.Contains(res.ID, "/library-folders") || strings.Contains(res.ID, "/plays-a-file")) {
				res.Status, res.NeedsKey, res.Played = pack.Unknown, true, false
				res.Say, res.Short = "Croft needs a key for Jellyfin.", "Jellyfin needs an API key"
				res.Evidence = []string{"Jellyfin answered with HTTP status 401."}
				res.Fix = &engine.Fix{Say: "Make a key in Jellyfin's Dashboard, under API Keys."}
			}
		}
	}
	site := func(r *engine.Report) {
		const said = "Indexers unavailable due to failures for more than 6 hours: NZB One"
		for container, note := range map[string]string{"prowlarr": said, "radarr": said + " (Prowlarr)", "sonarr": said + " (Prowlarr)"} {
			warn(t, all, r, container, "indexers", note)
		}
	}
	small := func(r *engine.Report) {
		warn(t, all, r, "radarr", "other-warnings", "New update is available")
		warn(t, all, r, "sonarr", "other-warnings", "New update is available")
	}

	paint("working", small)
	paint("untested", small, untested)
	paint("broken", deadMount)
	paint("stopped", stoppedApp)
	paint("keyless", keyless)
	paint("warning", small, site)
	paint("many", small, deadMount, stoppedApp, keyless, site, func(r *engine.Report) {
		warn(t, all, r, "bazarr", "own-warnings", "Radarr: Invalid path mapping for /films")
		r.NotChecked = []string{"backup", "dns", "homepage", "photos", "watchtower"}
	})
	compare(t, "picture-nothing", overview.Paint(engine.Report{NotChecked: []string{"homepage"}}, "media", at))
}

// wait blocks results until the one called cause is fixed.
func wait(r *engine.Report, cause string, ids ...string) {
	for _, id := range ids {
		change(r, id, func(res *engine.Result) {
			res.Status, res.BlockedBy, res.Say, res.Short, res.Played = engine.Blocked, cause, engine.Waits, "", false
		})
	}
}

func cannotRestart(r *engine.Report, containers ...string) {
	for i := range r.Apps {
		if slices.Contains(containers, r.Apps[i].Container) {
			r.Apps[i].Restart = nil
		}
	}
}

// warn gives a result a note, the way the engine does it.
func warn(t *testing.T, all []pack.Pack, r *engine.Report, container, check, note string) {
	t.Helper()
	i := slices.IndexFunc(r.Apps, func(a engine.App) bool { return a.Container == container })
	p := packOf(t, all, r.Apps[i].Pack)
	k := p.Checks[slices.IndexFunc(p.Checks, func(k pack.Check) bool { return k.ID == check })]
	change(r, container+"/"+check, func(res *engine.Result) {
		res.Say, res.Short, res.Notes, res.Minor = k.OK, k.Short.Note, []string{note}, k.Note.Minor
	})
}

func packOf(t *testing.T, all []pack.Pack, id string) pack.Pack {
	t.Helper()
	i := slices.IndexFunc(all, func(p pack.Pack) bool { return p.ID == id })
	if i < 0 {
		t.Fatalf("there is no pack %s", id)
	}
	return all[i]
}

// richStack is a stack where everything works, with one source behind a mount
// and one on disk. The checks and their words come from the packs.
func richStack(t *testing.T, all []pack.Pack) engine.Report {
	t.Helper()
	const media = "/srv/media/"
	r := engine.Report{NotChecked: []string{"homepage", "watchtower"}}
	for _, a := range []struct {
		pack, container, version string
		folders                  []engine.Shared
		uses                     []string
		streams                  bool // It sees the mount.
	}{
		{"seerr", "seerr", "3.5.2", nil, []string{"radarr", "sonarr", "jellyfin"}, false},
		{"radarr", "radarr", "7.0.2.10733", []engine.Shared{{Path: media + "library/films", What: "Films"}, {Path: media + "streams", What: "Streamed films"}}, []string{"sabnzbd", "infinidysk", "prowlarr"}, true},
		{"sonarr", "sonarr", "4.0.17.2952", []engine.Shared{{Path: media + "library/tv", What: "TV"}, {Path: media + "streams", What: "Streamed films"}}, []string{"sabnzbd", "infinidysk", "prowlarr"}, true},
		{"prowlarr", "prowlarr", "3.1.0.5799", nil, []string{"radarr", "sonarr"}, false},
		{"infinidysk-v1", "infinidysk", "1.9.2", nil, nil, false},
		{"sabnzbd", "sabnzbd", "4.5.5", []engine.Shared{{Path: media + "downloads/usenet", What: "Downloads"}}, nil, false},
		{"rclone", "rclone", "1.72.0", []engine.Shared{{Path: media + "streams", What: "Streamed films"}}, nil, false},
		{"jellyfin", "jellyfin", "10.11.4", []engine.Shared{{Path: media + "library", What: "Library"}, {Path: media + "streams", What: "Streamed films"}}, nil, true},
		{"bazarr", "bazarr", "1.5.4", []engine.Shared{{Path: media + "library", What: "Library"}}, []string{"radarr", "sonarr"}, false},
	} {
		p := packOf(t, all, a.pack)
		app := engine.App{Container: a.container, Pack: p.ID, Version: a.version, Name: p.Name, Job: p.Job, Source: p.Source, About: engine.About{
			What: p.What, Group: p.Group(), Restart: []engine.Step{{Do: engine.Restart, Container: a.container}},
			Folders: append(slices.Clone(a.folders), engine.Shared{Path: media + "settings/" + a.container, What: "Settings"}),
		}}
		if p.Run != nil {
			app.Port = p.Run.Ports[pack.Page]
		}
		r.Apps = append(r.Apps, app)
		fine := func(check string, topic pack.Topic, say, short string, change func(*engine.Result)) {
			res := engine.Result{ID: a.container + "/" + check, Container: a.container, App: p.Name, Status: pack.OK, Topic: topic, Say: say, Short: short}
			if change != nil {
				change(&res)
			}
			r.Results = append(r.Results, res)
		}
		fine("running", pack.Running, p.Name+" is running.", "", nil)
		if len(p.Provides) > 0 {
			fine("mount", pack.Storage, "The mount works.", "", nil)
		}
		if a.streams {
			fine("sees-mount@rclone", pack.Storage, p.Name+" sees the same mount as this machine.", p.Name+" sees the streamed films", func(res *engine.Result) { res.Place = "rclone" })
		}
		for _, to := range a.uses {
			other := packOf(t, all, strings.Replace(to, "infinidysk", "infinidysk-v1", 1))
			link := pack.Link{Job: other.Job}
			fine(link.ReachID()+"@"+to, pack.Connections, p.Name+" can reach "+other.Name+".", "", func(res *engine.Result) { res.Peer = to })
		}
		for _, k := range p.Checks {
			if k.Read != "" {
				for id, place := range map[string]string{k.ID: engine.Disk, k.ID + "@rclone": "rclone"} {
					fine(id, pack.Playback, p.Name+" can read Example Film (2020).", "", func(res *engine.Result) { res.Place, res.Played = place, true })
				}
				continue
			}
			say, short := k.OK, k.Short.OK
			if k.Empty != nil && k.Empty.Status == pack.OK {
				say, short = k.Empty.Say, k.Short.Empty
			}
			fine(k.ID, p.TopicOf(k), say, short, nil)
		}
	}
	// The map above has no order.
	at := func(id string) int {
		return slices.IndexFunc(r.Results, func(res engine.Result) bool { return res.ID == id })
	}
	if disk, mount := at("jellyfin/plays-a-file"), at("jellyfin/plays-a-file@rclone"); disk > mount {
		r.Results[disk], r.Results[mount] = r.Results[mount], r.Results[disk]
	}
	return r
}
