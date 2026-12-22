// Package machine says what this server is made of. It only reads what Linux
// shows to every user, and leaves out what it can't tell.
package machine

import (
	"cmp"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// A Machine is what Croft could find out. An empty field is something that it can't tell.
type Machine struct {
	Processor string
	Memory    string
	Disk      string
	Network   Network
}

// Gigabytes is the memory as a number. It is 0 if Croft can't tell.
func (m Machine) Gigabytes() int {
	var n int
	_, _ = fmt.Sscanf(m.Memory, "%d GB", &n)
	return n
}

// A Network is the link that leads to the internet. Speeds are in Mbit/s.
type Network struct {
	Wireless bool
	// Speed is what the link runs at. It is 0 if the hardware doesn't say.
	Speed int
	// Port is the fastest speed that the port offers. It is 0 if Croft can't
	// tell, and always for a port that takes no ordinary network cable.
	Port int
}

// Read looks at this machine. devices are the numbers of the disks that
// matter, such as "8:1".
func Read(devices []string) Machine {
	return look(os.DirFS("/"), "/", devices, fastest)
}

// look reads the machine from files. root is the folder that they are in, and
// port asks a network port how fast it can be.
func look(files fs.FS, root string, devices []string, port func(string) int) Machine {
	h := host{files, root}
	return Machine{Processor: h.processor(), Memory: h.memory(), Disk: h.disks(devices), Network: h.network(port)}
}

type host struct {
	files fs.FS
	root  string
}

func (h host) read(name string) string {
	text, err := fs.ReadFile(h.files, name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.Trim(string(text), "\x00"))
}

// follow returns where a folder in /sys really is, or "".
func (h host) follow(name string) string {
	at, err := filepath.EvalSymlinks(filepath.Join(h.root, name))
	if err != nil {
		return ""
	}
	inside, err := filepath.Rel(h.root, at)
	if err != nil {
		return ""
	}
	return inside
}

func (h host) names(folder string) []string {
	entries, err := fs.ReadDir(h.files, folder)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var (
	marks = regexp.MustCompile(`\((?i:r|tm|c)\)`)
	extra = regexp.MustCompile(`(?i)\s+(@.*|with .*|w/ .*|[\w-]+-core processor.*|cpu\b|processor\b)`)
)

func (h host) processor() string {
	model, threads := "", 0
	cores := map[string]bool{}
	socket := ""
	for line := range strings.Lines(h.read("proc/cpuinfo")) {
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimSpace(value)
		switch strings.TrimSpace(name) {
		case "processor":
			threads++
		case "model name":
			model = cmp.Or(model, value)
		case "physical id":
			socket = value
		case "core id":
			cores[socket+"/"+value] = true
		}
	}
	// A small ARM board has its name somewhere else.
	model = cmp.Or(model, h.read("sys/firmware/devicetree/base/model"))
	model = strings.Join(strings.Fields(extra.ReplaceAllString(" "+marks.ReplaceAllString(printable(model), ""), "")), " ")
	count := cmp.Or(len(cores), threads)
	switch count {
	case 0:
		return model
	case 1:
		return strings.TrimPrefix(model+", 1 core", ", ")
	default:
		return strings.TrimPrefix(fmt.Sprintf("%s, %d cores", model, count), ", ")
	}
}

func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, text)
}

func (h host) memory() string {
	for line := range strings.Lines(h.read("proc/meminfo")) {
		var kilobytes float64
		if _, err := fmt.Sscanf(line, "MemTotal: %f kB", &kilobytes); err == nil {
			return fmt.Sprintf("%d GB", max(1, int(math.Round(kilobytes/(1<<20)))))
		}
	}
	return ""
}

// disks names the kinds of disk, each once.
func (h host) disks(devices []string) string {
	var kinds []string
	for _, device := range devices {
		if at := h.follow("sys/dev/block/" + device); at != "" {
			kinds = append(kinds, h.kinds(at)...)
		}
	}
	slices.Sort(kinds)
	return strings.Join(slices.Compact(kinds), " and ")
}

// kinds says what a device in /sys is. A device that Linux builds from others
// is what those are.
func (h host) kinds(at string) []string {
	if h.read(path.Join(at, "partition")) != "" {
		at = path.Dir(at)
	}
	var kinds []string
	for _, below := range h.names(path.Join(at, "slaves")) {
		if real := h.follow(path.Join(at, "slaves", below)); real != "" {
			kinds = append(kinds, h.kinds(real)...)
		}
	}
	name, turns := path.Base(at), h.read(path.Join(at, "queue/rotational"))
	switch {
	case kinds != nil:
		return kinds
	case strings.Contains(at, "devices/virtual/") && !strings.HasPrefix(name, "nvme"), strings.HasPrefix(name, "vd"), strings.HasPrefix(name, "xvd"), h.pretends(at):
		return nil // The machine is a virtual one, and doesn't know its disks.
	case strings.HasPrefix(name, "nvme"):
		return []string{"NVMe"}
	case strings.HasPrefix(name, "mmcblk"):
		if h.read(path.Join(at, "device/type")) == "SD" {
			return []string{"SD card"}
		}
		return []string{"eMMC"}
	case turns == "0":
		return []string{"SSD"}
	case turns == "1" && !strings.Contains(at, "/usb"): // Behind USB, an SSD can also say this.
		return []string{"Hard disk"}
	default:
		return nil
	}
}

// pretends reports whether a virtual machine made up the disk.
func (h host) pretends(at string) bool {
	maker := strings.ToLower(h.read(path.Join(at, "device/vendor")) + " " + h.read(path.Join(at, "device/model")))
	return slices.ContainsFunc([]string{"qemu", "vbox", "vmware", "virtual", "msft"}, func(name string) bool { return strings.Contains(maker, name) })
}

func (h host) network(port func(string) int) Network {
	name := h.port()
	if name == "" {
		return Network{}
	}
	at := "sys/class/net/" + name
	if slices.Contains(h.names(at), "wireless") {
		return Network{Wireless: true} // Its speed changes all the time.
	}
	driver := path.Base(h.follow(at + "/device/driver"))
	if slices.Contains([]string{"virtio_net", "vmxnet3", "hv_netvsc", "vif", "ena"}, driver) {
		return Network{} // The number of a virtual port means nothing.
	}
	speed, err := strconv.Atoi(h.read(at + "/speed"))
	if err != nil || speed <= 0 {
		return Network{}
	}
	return Network{Speed: speed, Port: port(name)}
}

// port returns the network port behind the way to the internet, or "".
func (h host) port() string {
	way, best := "", math.MaxInt
	for line := range strings.Lines(h.read("proc/net/route")) {
		// Iface Destination Gateway Flags RefCnt Use Metric Mask ...
		f := strings.Fields(line)
		if len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		if metric, err := strconv.Atoi(f[6]); err == nil && metric < best {
			way, best = f[0], metric
		}
	}
	// A bridge or a virtual LAN stands on the real port.
	for range 3 {
		if way == "" || slices.Contains(h.names("sys/class/net/"+way), "device") {
			return way
		}
		var real []string
		for _, name := range h.names("sys/class/net/" + way) {
			below, ok := strings.CutPrefix(name, "lower_")
			if ok && len(h.names("sys/class/net/"+below+"/device"))+len(h.lowers(below)) > 0 {
				real = append(real, below)
			}
		}
		if len(real) != 1 {
			return ""
		}
		way = real[0]
	}
	return ""
}

func (h host) lowers(name string) []string {
	return slices.DeleteFunc(h.names("sys/class/net/"+name), func(n string) bool { return !strings.HasPrefix(n, "lower_") })
}
