package engine_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

// storing describes an app by the shared folders that it needs.
func storing(t *testing.T, id, job string, folders ...string) pack.Pack {
	t.Helper()
	needs := ""
	for _, folder := range folders {
		needs += "  - {folder: " + folder + ", access: write}\n"
	}
	return parse(t, fmt.Sprintf(`
format: 1
id: %[1]s
name: %[1]s
%[2]s
recognise: {images: [test/%[1]s]}
run: {ports: {web: 80}, folders: {config: /config}}
api: {port: web}
checks:
  - {id: answers, listens: true, ok: It answers., broken: It doesn't.}
needs:
%[3]s`, id, job, needs))
}

func TestStorage(t *testing.T) {
	const usual = "tv=/data/library:/library:rslave,/data/streams:/streams:rslave sorter=/data:/data:rslave " +
		"getter=/data/downloads:/downloads provider=/data/streams:/streams:rshared"
	disk := mounts.Entry{Path: "/data", Type: "ext4", Device: "8:1"}
	stream := mounts.Entry{Path: "/data/streams/films", Type: "fuse.provider", Device: "0:9"}
	roomy := mounts.Space{Free: 60e9, Total: 100e9}
	tests := []struct {
		name string
		// stack has a container's name, and what it shares with this machine.
		stack  string
		table  []mounts.Entry
		spaces map[string]mounts.Space
		// states are for the paths that aren't live.
		states map[string]mounts.State
		disks  string
		want   []string
	}{
		{
			name: "a source on disk and one behind a mount", stack: usual, table: []mounts.Entry{disk, stream},
			disks: "[{/data 40000000000 60000000000}]",
			want: []string{
				"/data/library Library on /data: ok, Films and TV you keep [sorter tv]",
				"/data/downloads Downloads on /data: ok, Where new files arrive [getter sorter]",
				"/data/streams/films Streamed films on : ok, Uses no space on your disk [provider sorter tv]",
			},
		},
		{
			name: "a dead mount", stack: usual, table: []mounts.Entry{disk, stream}, states: map[string]mounts.State{stream.Path: mounts.Dead},
			disks: "[{/data 40000000000 60000000000}]",
			want: []string{
				"/data/library Library on /data: ok, Films and TV you keep [sorter tv]",
				"/data/downloads Downloads on /data: ok, Where new files arrive [getter sorter]",
				"/data/streams/films Streamed films on : broken, The mount died [provider sorter tv]",
			},
		},
		{
			name: "no mount", stack: usual, table: []mounts.Entry{disk},
			disks: "[{/data 40000000000 60000000000}]",
			want: []string{
				"/data/library Library on /data: ok, Films and TV you keep [sorter tv]",
				"/data/downloads Downloads on /data: ok, Where new files arrive [getter sorter]",
				"/data/streams Streamed films on : broken, Nothing is mounted here [provider sorter tv]",
			},
		},
		{
			name: "two libraries, and downloads on another disk that doesn't respond",
			// Only the TV app has the folder with fonts, so that is something else.
			stack: "tv=/films:/films,/shows:/shows,/opt/fonts:/fonts,/etc/localtime:/etc/localtime sorter=/films:/films,/new:/new,/etc/localtime:/etc/localtime other=/shows:/shows getter=/new:/new,/tmp/parts:/parts",
			table: []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}, {Path: "/new", Type: "nfs4", Device: "0:7"}}, states: map[string]mounts.State{"/new": mounts.Stuck},
			disks: "[{/ 40000000000 60000000000}]",
			want: []string{
				"/films Library (films) on /: ok, Films and TV you keep [sorter tv]",
				"/shows Library (shows) on /: ok, Films and TV you keep [other tv]",
				"/new Downloads on /new: broken, It doesn't respond [getter sorter]",
			},
		},
		{
			name: "one folder for everything, on a full disk", stack: "tv=/data:/data getter=/data:/data",
			table: []mounts.Entry{disk}, spaces: map[string]mounts.Space{"/data": {Free: 1, Total: 100e9}},
			disks: "[{/data 99999999999 1}]",
			want:  []string{"/data Library and downloads on /data: broken, The disk is full [getter tv]"},
		},
		{
			name: "two datasets in a pool, with little room", stack: "tv=/pool/library:/library sorter=/pool:/data getter=/pool/downloads:/downloads",
			table:  []mounts.Entry{{Path: "/pool", Type: "zfs", Device: "0:3", Pool: "pool"}, {Path: "/pool/library", Type: "zfs", Device: "0:1", Pool: "pool"}, {Path: "/pool/downloads", Type: "zfs", Device: "0:2", Pool: "pool"}},
			spaces: map[string]mounts.Space{"/pool/library": {Free: 5e9, Total: 95e9}, "/pool/downloads": {Free: 5e9, Total: 15e9}},
			disks:  "[{/pool 100000000000 5000000000}]",
			want: []string{
				"/pool/library Library on /pool: low, The disk is nearly full [sorter tv]",
				"/pool/downloads Downloads on /pool: ok, Where new files arrive [getter sorter]",
			},
		},
		{
			name: "a filesystem that streams must not be asked how big it is", stack: "tv=/cloud/films:/films",
			table: []mounts.Entry{{Path: "/cloud", Type: "fuse.other", Device: "0:5"}}, disks: "[]",
			want: []string{"/cloud/films Library on : ok, Films and TV you keep [tv]"},
		},
		{name: "nothing", stack: "getter=", disks: "[]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &stack{}
			for _, each := range strings.Fields(tt.stack) {
				name, folders, _ := strings.Cut(each, "=")
				shares := []object{{"Source": "/settings/" + name, "Destination": "/config", "RW": true}}
				for _, share := range strings.Split(folders, ",") {
					if part := append(strings.Split(share, ":"), ""); share != "" {
						shares = append(shares, object{"Source": part[0], "Destination": part[1], "Propagation": part[2], "RW": true})
					}
				}
				d.containers = append(d.containers, service(name, "test/"+name, object{"Mounts": shares, "Args": []string{"mount"}}))
			}
			state := func(path string) mounts.State {
				if s, ok := tt.states[path]; ok {
					return s
				}
				return mounts.Live
			}
			got, err := engine.StorageOf(t.Context(), engine.Config{
				Packs: []pack.Pack{
					parse(t, providerPack),
					storing(t, "tv", "job: media-server", "library", "streams"),
					storing(t, "other", "job: subtitles", "library"),
					storing(t, "sorter", "job: film-manager", "library", "downloads", "streams"),
					storing(t, "getter", "job: download-client\nsource: usenet-downloaded", "downloads"),
				},
				Docker:     docker.New(d.serveDocker(t)),
				HostMounts: func() ([]mounts.Entry, error) { return tt.table, nil },
				Probe:      func(_ context.Context, path string) mounts.State { return state(path) },
				Space: func(_ context.Context, path string) (mounts.Space, mounts.State) {
					if strings.HasPrefix(path, "/cloud") || strings.HasPrefix(path, "/data/streams") {
						t.Errorf("Croft asked %s how big it is", path)
					}
					if s, ok := tt.spaces[path]; ok {
						return s, state(path)
					}
					return roomy, state(path)
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var places []string
			for _, place := range got.Places {
				status := string(place.Status)
				if place.Low {
					status = "low"
				}
				places = append(places, fmt.Sprintf("%s %s on %s: %s, %s %v", place.Path, place.Name, place.Disk, status, place.Say, place.Containers))
			}
			if !slices.Equal(places, tt.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(places, "\n"), strings.Join(tt.want, "\n"))
			}
			if disks := fmt.Sprint(got.Disks); disks != tt.disks {
				t.Errorf("the disks are %s, want %s", disks, tt.disks)
			}
		})
	}
}
