package engine_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/docker"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/mounts"
	"github.com/jackellisw/croft/internal/pack"
)

func lotsOfRoom(context.Context, string) (mounts.Space, mounts.State) {
	return mounts.Space{Free: 500e9, Total: 1e12}, mounts.Live
}

// The keeper and the loader both save on a disk at /srv. Their settings are on
// the machine's main disk, unless a test says otherwise.
func TestFullDisk(t *testing.T) {
	const (
		full  = "loader/room@/srv broken The disk at /srv is full."
		waits = "keeper/room@/srv blocked Croft can't check this until another problem is fixed."
		main  = "loader/room@/ ok The disk at / has 500 GB of 1 TB free."
		runs  = "keeper/running ok Keeper is running."
	)
	roomy := map[string]mounts.Space{"/": {Free: 500e9, Total: 1e12}, "/srv": {Free: 90e9, Total: 4e12}}
	with := func(path string, s mounts.Space) map[string]mounts.Space {
		return map[string]mounts.Space{"/": roomy["/"], "/srv": roomy["/srv"], path: s}
	}
	crashed := map[string]any{"Running": false, "ExitCode": 137}
	tests := []struct {
		name  string
		space map[string]mounts.Space
		// keeper is the state of its container, if it doesn't run.
		keeper map[string]any
		table  []mounts.Entry
		// readOnly makes every share read-only.
		readOnly bool
		want     []string
		evidence string
		remark   string
	}{
		{name: "room everywhere", want: []string{main, "loader/room@/srv ok The disk at /srv has 90 GB of 4 TB free.", runs}},
		{name: "not much", space: with("/srv", mounts.Space{Free: 40e9, Total: 4e12}), remark: "That isn't much. One large film can take 50 GB.",
			want: []string{main, "loader/room@/srv ok The disk at /srv has 40 GB of 4 TB free.", runs}},
		{name: "nothing left", space: with("/srv", mounts.Space{Total: 4e12}), want: []string{main, full, waits, runs},
			evidence: "It has 0 bytes of 4 TB free. | Loader and Keeper save files on it."},
		{name: "less than a film needs", space: with("/srv", mounts.Space{Free: 60e6, Total: 4e12}), want: []string{main, full, waits, runs},
			evidence: "It has 60 MB of 4 TB free. | Loader and Keeper save files on it."},
		{name: "a small disk with a little left", space: with("/srv", mounts.Space{Free: 60e6, Total: 256e6}),
			want: []string{main, "loader/room@/srv ok The disk at /srv has 60 MB of 256 MB free.", runs}},
		{name: "too many files", space: with("/srv", mounts.Space{Free: 1.5e12, Total: 4e12, NoMoreFiles: true}), want: []string{main, full, waits, runs},
			evidence: "It has 1.5 TB of 4 TB free, but it can't hold any more files, however small. | Loader and Keeper save files on it."},
		{name: "nobody can tell", space: map[string]mounts.Space{"/": roomy["/"]},
			want: []string{main, "loader/room@/srv unknown Croft can't tell how much room is left on the disk at /srv.", runs}, evidence: "/srv is stuck."},
		{name: "an app stopped because its settings can't be saved", space: with("/", mounts.Space{Total: 1e12}), keeper: crashed,
			want: []string{
				"loader/room@/ broken The disk at / is full.", "keeper/room@/ blocked Croft can't check this until another problem is fixed.",
				"loader/room@/srv ok The disk at /srv has 90 GB of 4 TB free.", "keeper/running blocked Keeper stopped, and the disk with its settings is full.",
			}, evidence: "It has 0 bytes of 1 TB free. | Loader and Keeper save files on it."},
		{name: "an app stopped, but only the films' disk is full", space: with("/srv", mounts.Space{Total: 4e12}), keeper: crashed,
			want: []string{main, full, waits, "keeper/running broken Keeper stopped."}, evidence: "It has 0 bytes of 4 TB free. | Loader and Keeper save files on it."},
		{name: "somebody stopped an app", space: with("/", mounts.Space{Total: 1e12}), keeper: map[string]any{"Running": false},
			want: []string{
				"loader/room@/ broken The disk at / is full.", "keeper/room@/ blocked Croft can't check this until another problem is fixed.",
				"loader/room@/srv ok The disk at /srv has 90 GB of 4 TB free.", "keeper/running broken Keeper stopped.",
			}, evidence: "It has 0 bytes of 1 TB free. | Loader and Keeper save files on it."},
		{name: "a full pool with two folders", space: map[string]mounts.Space{"/": {Total: 1e12}, "/srv": {Total: 1e12}},
			table: []mounts.Entry{{Path: "/", Type: "zfs", Device: "0:30", Pool: "tank"}, {Path: "/srv", Type: "zfs", Device: "0:31", Pool: "tank"}},
			want: []string{
				"loader/room@/ broken The disk at / is full.", "keeper/room@/ blocked Croft can't check this until another problem is fixed.",
				"loader/room@/srv blocked Croft can't check this until another problem is fixed.", waits, runs,
			}, evidence: "It has 0 bytes of 1 TB free. | Loader and Keeper save files on it."},
		{name: "films come through a mount", space: with("/srv", mounts.Space{}), table: []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}, {Path: "/srv", Type: "fuse.stream", Device: "0:50"}},
			want: []string{main, runs}},
		{name: "nobody saves anything", space: with("/srv", mounts.Space{}), readOnly: true, want: []string{runs}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.space == nil {
				tt.space = roomy
			}
			if tt.table == nil {
				tt.table = []mounts.Entry{{Path: "/", Type: "ext4", Device: "8:1"}, {Path: "/srv", Type: "xfs", Device: "8:17"}}
			}
			app := &stack{answers: map[string]string{"/info": `{"name":"app"}`, "/folder": "/downloads", "/folders": "[]", "/clients": "[]"}}
			port := app.serveApp(t)
			at := func(name string) map[string]any {
				c := onNetwork(name, "media")
				c["Mounts"] = []map[string]any{
					{"Source": "/opt/" + name, "Destination": "/config", "RW": !tt.readOnly},
					{"Source": "/srv/" + name, "Destination": "/films", "RW": !tt.readOnly},
				}
				return c
			}
			keeper := at("keeper")
			if tt.keeper != nil {
				keeper["State"] = tt.keeper
			}
			d := &stack{containers: []map[string]any{keeper, at("loader")}}
			withSettings := strings.NewReplacer("ports: {web: PORT}", "ports: {web: "+port+"}\n  folders: {config: /config}", "SOURCE", "torrents")
			report, err := engine.Check(t.Context(), engine.Config{
				Packs:      []pack.Pack{parse(t, withSettings.Replace(keeperPack)), parse(t, withSettings.Replace(loaderPack))},
				Docker:     docker.New(d.serveDocker(t)),
				Keys:       map[string]string{"keeper": "right", "loader": "right"},
				HostMounts: func() ([]mounts.Entry, error) { return tt.table, nil },
				Dial:       func(context.Context, string) error { return nil },
				Space: func(_ context.Context, path string) (mounts.Space, mounts.State) {
					if s, ok := tt.space[path]; ok {
						return s, mounts.Live
					}
					return mounts.Space{}, mounts.Stuck
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			evidence, remark := "", ""
			for _, r := range report.Results {
				if r.ID != "keeper/running" && !strings.Contains(r.ID, "/room@") {
					continue
				}
				remark += r.Remark
				got = append(got, r.ID+" "+string(r.Status)+" "+r.Say)
				if strings.Contains(r.ID, "/room@") && r.Status != pack.OK && r.Status != engine.Blocked {
					evidence = strings.Join(r.Evidence, " | ")
				}
			}
			slices.Sort(got)
			slices.Sort(tt.want)
			if !slices.Equal(got, tt.want) {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if remark != tt.remark {
				t.Errorf("remark %q, want %q", remark, tt.remark)
			}
			if evidence != tt.evidence {
				t.Errorf("evidence %q, want %q", evidence, tt.evidence)
			}
		})
	}
}
