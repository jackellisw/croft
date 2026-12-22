package pages

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/jackellisw/croft/internal/api"
	"github.com/jackellisw/croft/internal/engine"
	"github.com/jackellisw/croft/internal/machine"
	"github.com/jackellisw/croft/internal/pack"
)

// An Allowance is how many connections a person says that their plan allows.
type Allowance struct {
	Host        string `json:"host"`
	Connections int    `json:"connections"`
}

// What a server needs. The fastest keeps up to 50 GB of films and leaves 20 GB
// free, and the lightest is for a server with little of either.
const (
	fastMemory, littleMemory = 10, 6 // in GB
	fastRoom, littleRoom     = 100e9, 30e9
)

// Fits returns the pace that suits a server, or "" if Croft can't tell. free is
// the room on its disk, or 0 if nobody knows.
func Fits(m machine.Machine, free uint64) pack.Pace {
	memory := m.Gigabytes()
	card := strings.Contains(m.Disk, "SD card") || strings.Contains(m.Disk, "eMMC")
	switch {
	case memory == 0:
		return ""
	case memory < littleMemory, card, free > 0 && free < littleRoom:
		return pack.Light
	case memory >= fastMemory && !strings.Contains(m.Disk, "Hard disk") && (free == 0 || free >= fastRoom):
		return pack.Fastest
	default:
		return pack.Balanced
	}
}

// Describe says in a sentence what a server has. It is empty if Croft can't tell.
func Describe(m machine.Machine) string {
	var has []string
	if at := strings.LastIndex(m.Processor, ", "); at >= 0 {
		has = append(has, m.Processor[at+2:])
	}
	if m.Memory != "" {
		has = append(has, m.Memory+" of memory")
	}
	switch m.Disk {
	case "NVMe", "SSD", "NVMe and SSD":
		has = append(has, "a fast disk")
	case "Hard disk":
		has = append(has, "a hard disk")
	case "SD card":
		has = append(has, "an SD card")
	}
	switch last := len(has) - 1; {
	case last < 0:
		return ""
	case last == 0:
		return "This server has " + has[0] + "."
	default:
		return "This server has " + strings.Join(has[:last], ", ") + " and " + has[last] + "."
	}
}

// closest is the pace that a stack is on. If what Croft can change is the same at
// several, the settings that Croft can only read decide, and then the server.
func closest(now engine.Speeds, fits pack.Pace) pack.Pace {
	points := func(pace pack.Pace) int {
		n := 0
		for _, r := range now.Rows {
			if slices.Contains(r.Fits, pace) {
				n += 2
			}
		}
		if pace == fits {
			n++
		}
		return n
	}
	return slices.MaxFunc(now.Paces, func(a, b pack.Pace) int { return cmp.Compare(points(a), points(b)) })
}

// speed describes the speed settings. It is nil without any.
func speed(now engine.Speeds, m machine.Machine) *api.Speed {
	if len(now.Rows) == 0 {
		return nil
	}
	fits := Fits(m, now.Free)
	s := &api.Speed{Fits: string(fits), Changes: now.Changes, Rows: []api.SpeedRow{}}
	switch {
	case !now.Changes, len(now.Unseen) > 0:
	case len(now.Paces) == 0:
		s.Now = api.CustomPace
	default:
		s.Now = string(closest(now, fits))
	}
	for _, r := range now.Rows {
		row := api.SpeedRow{Pack: r.Pack, App: r.App, Container: r.Container, Name: r.Name, Now: r.Now, Why: r.Why, Wants: map[string]string{}, Fits: []string{}}
		for pace, value := range r.Wants {
			row.Wants[string(pace)] = value
		}
		for _, pace := range r.Fits {
			row.Fits = append(row.Fits, string(pace))
		}
		s.Rows = append(s.Rows, row)
	}
	return s
}

// moreConnections is a tip for each usenet provider whose plan could allow more
// than the apps use. No app says how many it allows, so only the person knows.
func (p Pages) moreConnections(ctx context.Context, now engine.Speeds) []api.Tip {
	var allowed []Allowance
	if p.Allowances != nil {
		var err error
		if allowed, err = p.Allowances(ctx); err != nil {
			log.Print("croft can't tell how many connections a plan allows: ", err)
		}
	}
	var hosts []string
	for _, u := range now.Providers {
		if !slices.Contains(hosts, u.Host) {
			hosts = append(hosts, u.Host)
		}
	}
	var tips []api.Tip
	for _, host := range hosts {
		var apps []string
		total, can, name, pack := 0, true, "", ""
		for _, u := range now.Providers {
			if u.Host != host {
				continue
			}
			total, can, name = total+u.Connections, can && u.Why == "", cmp.Or(name, u.Name)
			pack = cmp.Or(pack, u.Pack)
			if !slices.Contains(apps, u.App) {
				apps = append(apps, u.App)
			}
		}
		i := slices.IndexFunc(allowed, func(a Allowance) bool { return a.Host == host })
		if !can || i >= 0 && total >= allowed[i].Connections {
			continue
		}
		uses := " uses "
		if len(apps) > 1 {
			uses = " use "
		}
		title := strings.Join(apps, " and ") + uses + fmt.Sprintf("%d connections", total)
		if len(hosts) > 1 {
			title += " to " + name
		}
		tips = append(tips, api.Tip{ID: "connections-" + host, Title: title, Line: "Your plan may allow more", Helps: "Skip and fetch", Provider: host, Name: name, Pack: pack})
	}
	return tips
}
