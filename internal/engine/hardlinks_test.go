package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

const keeperPack = `
format: 1
id: keeper
name: Keeper
job: film-manager
recognise: {images: [test/keeper]}
run:
  image: example.org/test/keeper
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
needs:
  - {folder: library, access: write, where: {call: folders, each: ., paths: path}}
api: {port: web, header: X-Key, value: "{key}", ask: Paste a key.}
calls:
  info: {get: /info, effect: none}
  folders: {get: /folders, effect: none}
  clients: {get: /clients, effect: none}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: Keeper answers., broken: Keeper isn't answering.}
links:
  - {job: download-client, call: clients, each: ., name: name, host: host, port: port}
`

const loaderPack = `
format: 1
id: loader
name: Loader
job: download-client
source: SOURCE
recognise: {images: [test/loader]}
run:
  image: example.org/test/loader
  version: "1"
  digest: sha256:0000000000000000000000000000000000000000000000000000000000000000
  ports: {web: PORT}
needs:
  - {folder: downloads, access: write, where: {call: folder, paths: .}}
api: {port: web, header: X-Key, value: "{key}", ask: Paste a key.}
calls:
  info: {get: /info, effect: none}
  folder: {get: /folder, effect: none, text: true}
checks:
  - {id: answers, call: info, must: {at: name, exists: true}, ok: Loader answers., broken: Loader isn't answering.}
`

// folders says where two apps keep their files. A mount is "from:to".
type folders struct {
	keeper, loader []string
	library        string // what the keeper answers
	downloads      string // what the loader answers
	table          []mounts.Entry
	// devices holds the filesystem of each folder that isn't on the main one.
	// An empty one means that Croft can't look there.
	devices map[string]string
	missing []string
	source  string
	unused  bool // the keeper doesn't use the loader
}

func (f *folders) check(t *testing.T) engine.Result {
	t.Helper()
	loader := &stack{answers: map[string]string{"/info": `{"name":"loader"}`, "/folder": f.downloads}}
	loaderPort := loader.serveApp(t)
	keeper := &stack{answers: map[string]string{"/info": `{"name":"keeper"}`, "/folders": f.library, "/clients": `[{"name":"Loader","host":"loader","port":` + loaderPort + `}]`}}
	if f.unused {
		keeper.answers["/clients"] = "[]"
	}
	at := func(name string, shares []string) map[string]any {
		c := onNetwork(name, "media")
		var list []map[string]any
		for _, share := range shares {
			from, to, _ := strings.Cut(share, ":")
			list = append(list, map[string]any{"Source": from, "Destination": to, "RW": true})
		}
		c["Mounts"] = list
		return c
	}
	d := &stack{containers: []map[string]any{at("keeper", f.keeper), at("loader", f.loader)}}
	source := f.source
	if source == "" {
		source = "torrents"
	}
	report, err := engine.Check(t.Context(), engine.Config{
		Space: lotsOfRoom,
		Packs: []pack.Pack{
			parse(t, strings.ReplaceAll(keeperPack, "PORT", keeper.serveApp(t))),
			parse(t, strings.NewReplacer("PORT", loaderPort, "SOURCE", source).Replace(loaderPack)),
		},
		Docker:     docker.New(d.serveDocker(t)),
		Keys:       map[string]string{"keeper": "right", "loader": "right"},
		HostMounts: func() ([]mounts.Entry, error) { return f.table, nil },
		Dial:       func(context.Context, string) error { return nil },
		Owner: func(_ context.Context, path string) (mounts.Owner, mounts.State) {
			for _, gone := range f.missing {
				if path == gone {
					return mounts.Owner{}, mounts.Missing
				}
			}
			device := "1"
			for folder, on := range f.devices {
				if path == folder || strings.HasPrefix(path, folder+"/") {
					device = on
				}
			}
			if device == "" {
				return mounts.Owner{}, mounts.Denied
			}
			return mounts.Owner{Device: device}, mounts.Live
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return find(report, "keeper/hardlinks@loader")
}

func TestHardLinks(t *testing.T) {
	const (
		copies = "broken Keeper copies what Loader downloads, so each file takes up space twice."
		links  = "ok Keeper can link what Loader downloads, so a file takes up space once."
		unsure = "unknown Croft can't tell whether Keeper can link what Loader downloads."
	)
	tests := []struct {
		name   string
		change func(*folders)
		want   string
		// evidence and fix are parts of what it says.
		evidence, fix string
	}{
		{"one share", func(*folders) {}, links, "", ""},
		{
			"two filesystems", func(f *folders) { f.devices = map[string]string{"/srv/data/library": "2"} }, copies,
			"/srv/data/downloads and /srv/data/library/films are on different filesystems", "Move one of them",
		},
		{
			"two shares of one disk", func(f *folders) {
				f.keeper = []string{"/srv/data/library:/library", "/srv/data/downloads:/downloads"}
				f.loader = []string{"/srv/data/downloads:/downloads"}
				f.library, f.downloads = `[{"path":"/library/films"}]`, "/downloads"
			}, copies,
			"Container keeper has /downloads and /library as two separate shares", "Share /srv/data with both containers",
		},
		{
			"two shares with nothing in common", func(f *folders) {
				f.keeper = []string{"/library:/library", "/downloads:/downloads"}
				f.loader = []string{"/downloads:/downloads"}
				f.library, f.downloads = `[{"path":"/library"}]`, "/downloads"
			}, copies,
			"two separate shares", "Put both folders inside one folder",
		},
		{
			"one of two libraries", func(f *folders) {
				f.library = `[{"path":"/data/library/films"},{"path":"/data/other"}]`
				f.devices = map[string]string{"/srv/data/other": "2"}
			}, copies, "/srv/data/other", "",
		},
		{
			"another disk mounted inside the share", func(f *folders) {
				f.table = append(f.table, mounts.Entry{Path: "/srv/data/library", Type: "ext4", Device: "8:1"})
			}, copies, "is mounted separately", "",
		},
		{
			"the same files at another path", func(f *folders) {
				f.loader = []string{"/srv/data/downloads:/downloads"}
				f.downloads = "/downloads"
			}, links, "", "",
		},
		{
			"the keeper has no way to the downloads", func(f *folders) {
				f.keeper = []string{"/srv/data/library:/data/library"}
			}, unsure, "Container keeper doesn't share the folder", "",
		},
		{"downloads that never leave the container", func(f *folders) { f.loader = nil }, unsure, "isn't shared with this machine", ""},
		{"a folder that Croft can't look at", func(f *folders) { f.devices = map[string]string{"/srv/data/library": ""} }, unsure, "", ""},
		{"a filesystem that may not have links", func(f *folders) { f.table[0].Type = "fuse.mergerfs" }, unsure, "fuse.mergerfs", ""},
		{"a filesystem with rules that Croft can't see, but with links", func(f *folders) { f.table[0].Type = "zfs" }, links, "", ""},
		{"nothing downloaded yet", func(f *folders) { f.missing = []string{"/srv/data/downloads"} }, links, "", ""},
		{"no answer", func(f *folders) { f.library = "?" }, "unknown Croft didn't get an answer from Keeper.", "", ""},
		{"no library folder", func(f *folders) { f.library = "[]" }, "", "", ""},
		{"the keeper doesn't use it", func(f *folders) { f.unused = true }, "", "", ""},
		// Those files are moved, and nothing has to keep the first one.
		{"from Usenet", func(f *folders) { f.source = "usenet-downloaded" }, "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &folders{
				keeper: []string{"/srv/data:/data"}, loader: []string{"/srv/data:/data"},
				library: `[{"path":"/data/library/films"}]`, downloads: "/data/downloads",
				table: []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}},
			}
			tt.change(f)
			got := f.check(t)
			if brief(got) != tt.want {
				t.Errorf("got %q, want %q", brief(got), tt.want)
			}
			if !strings.Contains(strings.Join(got.Evidence, " "), tt.evidence) {
				t.Errorf("evidence %q doesn't have %q", got.Evidence, tt.evidence)
			}
			if got.Status == pack.Broken && (got.Down || got.Fix == nil || got.Fix.Command != "" || got.Fix.Steps != nil || !strings.Contains(got.Fix.Say, tt.fix)) {
				t.Errorf("advice %+v", got.Fix)
			}
		})
	}
}

// One dead download client is one problem.
func TestHardLinksWaitForTheirCause(t *testing.T) {
	p := &pair{client: `{"name":"Fetcher","on":true,"host":"fetcher","port":PORT}`, asker: onNetwork("asker", "media"), fetcher: onNetwork("fetcher", "media")}
	if got, ok := p.check(t)["asker/hardlinks@fetcher"]; ok {
		t.Errorf("packs that don't say where their folders are get no answer: %+v", got)
	}
}
