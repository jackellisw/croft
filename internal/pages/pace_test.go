package pages

import (
	"context"
	"strings"
	"testing"

	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/pack"
)

func TestFits(t *testing.T) {
	tests := []struct {
		memory, disk string
		free         uint64
		want         pack.Pace
	}{
		{"12 GB", "NVMe", 400e9, pack.Fastest},
		{"32 GB", "", 0, pack.Fastest},
		{"12 GB", "Hard disk", 400e9, pack.Balanced},
		{"12 GB", "NVMe", 60e9, pack.Balanced},
		{"8 GB", "SSD", 400e9, pack.Balanced},
		{"64 GB", "NVMe", 12e9, pack.Light},
		{"8 GB", "SD card", 100e9, pack.Light},
		{"4 GB", "SSD", 400e9, pack.Light},
		{"", "NVMe", 400e9, ""},
	}
	for _, tt := range tests {
		if got := Fits(machine.Machine{Memory: tt.memory, Disk: tt.disk}, tt.free); got != tt.want {
			t.Errorf("%s, %s and %d free: got %q, want %q", tt.memory, tt.disk, tt.free, got, tt.want)
		}
	}
}

func TestDescribe(t *testing.T) {
	for want, m := range map[string]machine.Machine{
		"This server has 6 cores, 12 GB of memory and a fast disk.": {Processor: "AMD Ryzen 5 5600U, 6 cores", Memory: "12 GB", Disk: "NVMe"},
		"This server has 4 GB of memory and an SD card.":            {Processor: "Raspberry Pi 5", Memory: "4 GB", Disk: "SD card"},
		"This server has 1 core.":                                   {Processor: "A, 1 core"},
		"":                                                          {},
	} {
		if got := Describe(m); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestSpeedOnThePage(t *testing.T) {
	row := engine.SpeedRow{App: "Mounter", Name: "Read ahead", Now: "64 MB", Wants: map[pack.Pace]string{pack.Light: "32 MB"}}
	locked := row
	locked.Why, locked.Fits = "Set it in your Compose file", []pack.Pace{pack.Light}
	tests := []struct {
		name string
		now  engine.Speeds
		want string
	}{
		{"no app has a setting", engine.Speeds{}, "none"},
		{"one pace", engine.Speeds{Rows: []engine.SpeedRow{row}, Changes: true, Paces: []pack.Pace{pack.Light}}, "light"},
		{"several, and one suits the server", engine.Speeds{Rows: []engine.SpeedRow{row}, Changes: true, Paces: []pack.Pace{pack.Fastest, pack.Balanced}}, "balanced"},
		{"several, and one is what Croft can only read", engine.Speeds{Rows: []engine.SpeedRow{locked}, Changes: true, Paces: pack.Paces}, "light"},
		{"values of a person's own", engine.Speeds{Rows: []engine.SpeedRow{row}, Changes: true}, "custom"},
		{"an app that doesn't answer", engine.Speeds{Rows: []engine.SpeedRow{row}, Changes: true, Unseen: []string{"Mounter"}}, ""},
		{"nothing that Croft can change", engine.Speeds{Rows: []engine.SpeedRow{row}}, ""},
	}
	for _, tt := range tests {
		p := Pages{
			Speeds:  func(context.Context) (engine.Speeds, error) { return tt.now, nil },
			Machine: func([]string) machine.Machine { return machine.Machine{Memory: "8 GB"} },
		}
		got := "none"
		if s := answerFor(t, p, streaming).Speed; s != nil {
			got = s.Now
			if s.Fits != "balanced" || s.Rows[0].Wants["light"] != "32 MB" || s.Changes != tt.now.Changes {
				t.Errorf("%s: got %+v", tt.name, s)
			}
		}
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestConnectionsTip(t *testing.T) {
	first := engine.Provider{App: "Streamer", Name: "Main", Host: "news.example.test", Connections: 10}
	second := engine.Provider{App: "Loader", Name: "Main", Host: "news.example.test", Connections: 8}
	backup := engine.Provider{App: "Streamer", Name: "Backup", Host: "other.example.test", Connections: 5}
	locked := first
	locked.Why = "The container sets this itself"
	tests := []struct {
		name    string
		users   []engine.Provider
		allowed []Allowance
		want    string
	}{
		{"one app", []engine.Provider{first}, nil, "Streamer uses 10 connections"},
		{"two apps", []engine.Provider{first, second}, nil, "Streamer and Loader use 18 connections"},
		{"two providers", []engine.Provider{first, backup}, nil, "Streamer uses 10 connections to Main|Streamer uses 5 connections to Backup"},
		{"all of the plan", []engine.Provider{first, second}, []Allowance{{Host: "news.example.test", Connections: 18}}, ""},
		{"less than the plan", []engine.Provider{first}, []Allowance{{Host: "news.example.test", Connections: 50}}, "Streamer uses 10 connections"},
		{"a number that Croft can't change", []engine.Provider{locked}, nil, ""},
		{"no provider", nil, nil, ""},
	}
	for _, tt := range tests {
		p := Pages{
			Speeds:     func(context.Context) (engine.Speeds, error) { return engine.Speeds{Providers: tt.users}, nil },
			Allowances: func(context.Context) ([]Allowance, error) { return tt.allowed, nil },
		}
		var got []string
		for _, tip := range answerFor(t, p, streaming).Tips {
			got = append(got, tip.Title)
			if tip.Line != "Your plan may allow more" || tip.Provider == "" || tip.Name == "" {
				t.Errorf("%s: got %+v", tt.name, tip)
			}
		}
		if strings.Join(got, "|") != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
