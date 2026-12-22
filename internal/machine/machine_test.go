package machine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ryzen = `processor	: 0
model name	: AMD Ryzen 5 5600U with Radeon Graphics
physical id	: 0
core id		: 0
processor	: 1
model name	: AMD Ryzen 5 5600U with Radeon Graphics
physical id	: 0
core id		: 0
processor	: 2
model name	: AMD Ryzen 5 5600U with Radeon Graphics
physical id	: 0
core id		: 1
`

const route = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

// made builds the files of a machine. A value that starts with "->" is a link.
func made(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		at := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
			t.Fatal(err)
		}
		if to, link := strings.CutPrefix(text, "->"); link {
			err = os.Symlink(filepath.Join(root, to), at)
		} else {
			err = os.WriteFile(at, []byte(text), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestLook(t *testing.T) {
	const pci = "sys/devices/pci0/"
	cable := func(name, metric string) string {
		return route + "eth9\t0000A8C0\t00000000\t0001\t0\t0\t1\t00FFFFFF\t0\t0\t0\n" + name + "\t00000000\t0100A8C0\t0003\t0\t0\t" + metric + "\t00000000\t0\t0\t0\n"
	}
	tests := []struct {
		name    string
		files   map[string]string
		devices []string
		want    Machine
	}{
		{"nothing to read", nil, []string{"8:1"}, Machine{}},
		{"a mini PC", map[string]string{
			"proc/cpuinfo": ryzen, "proc/meminfo": "MemTotal:       12155904 kB\nMemFree: 1 kB\n",
			"sys/dev/block/259:1":                          "->" + pci + "nvme/nvme0/nvme0n1/nvme0n1p1",
			pci + "nvme/nvme0/nvme0n1/nvme0n1p1/partition": "1",
			pci + "nvme/nvme0/nvme0n1/queue/rotational":    "0",
			"proc/net/route":                               cable("eth0", "100"),
			"sys/class/net/eth0":                           "->" + pci + "net/eth0",
			pci + "net/eth0/speed":                         "1000",
			pci + "net/eth0/device":                        "->" + pci + "card",
			pci + "card/driver":                            "->sys/bus/pci/drivers/igc",
			"sys/bus/pci/drivers/igc/bind":                 "",
		}, []string{"259:1", "0:55"}, Machine{Processor: "AMD Ryzen 5 5600U, 2 cores", Memory: "12 GB", Disk: "NVMe", Network: Network{Speed: 1000, Port: 2500}}},
		{"an old Intel PC", map[string]string{
			"proc/cpuinfo": "processor : 0\nmodel name : Intel(R) Core(TM) i5-4590 CPU @ 3.30GHz\n",
		}, nil, Machine{Processor: "Intel Core i5-4590, 1 core"}},
		{"a small board", map[string]string{
			"proc/cpuinfo": "processor : 0\nBogoMIPS : 108.00\n\nprocessor : 1\n", "sys/firmware/devicetree/base/model": "Raspberry Pi 5 Model B Rev 1.0\x00",
			"sys/dev/block/179:2": "->" + pci + "mmc/mmcblk0/mmcblk0p2", pci + "mmc/mmcblk0/mmcblk0p2/partition": "2", pci + "mmc/mmcblk0/device/type": "SD",
		}, []string{"179:2"}, Machine{Processor: "Raspberry Pi 5 Model B Rev 1.0, 2 cores", Disk: "SD card"}},
		{"a volume on two disks", map[string]string{
			"sys/dev/block/253:0": "->sys/devices/virtual/block/dm-0", "sys/devices/virtual/block/dm-0/slaves/sda1": "->" + pci + "sda/sda1", "sys/devices/virtual/block/dm-0/slaves/sdb": "->" + pci + "sdb",
			pci + "sda/sda1/partition": "1", pci + "sda/queue/rotational": "1", pci + "sdb/queue/rotational": "0",
		}, []string{"253:0"}, Machine{Disk: "Hard disk and SSD"}},
		{"a disk behind USB that says it turns", map[string]string{
			"sys/dev/block/8:0": "->" + pci + "usb1/sda", pci + "usb1/sda/queue/rotational": "1",
		}, []string{"8:0"}, Machine{}},
		{"a virtual machine", map[string]string{
			"sys/dev/block/8:0": "->" + pci + "sda", pci + "sda/queue/rotational": "1", pci + "sda/device/vendor": "QEMU    ",
			"sys/dev/block/252:0": "->" + pci + "vda", pci + "vda/queue/rotational": "1",
			"proc/net/route": cable("ens18", "0"), "sys/class/net/ens18": "->" + pci + "net/ens18", pci + "net/ens18/speed": "10000",
			pci + "net/ens18/device": "->" + pci + "card", pci + "card/driver": "->sys/bus/virtio/drivers/virtio_net", "sys/bus/virtio/drivers/virtio_net/bind": "",
		}, []string{"8:0", "252:0"}, Machine{}},
		{"Wi-Fi", map[string]string{
			"proc/net/route": cable("wlan0", "600"), "sys/class/net/wlan0": "->" + pci + "net/wlan0", pci + "net/wlan0/wireless/x": "", pci + "net/wlan0/device/x": "",
		}, nil, Machine{Network: Network{Wireless: true}}},
		{"a bridge on a port", map[string]string{
			"proc/net/route": cable("br0", "0"), "sys/class/net/br0": "->sys/devices/virtual/net/br0", "sys/devices/virtual/net/br0/speed": "10000",
			"sys/devices/virtual/net/br0/lower_eth0": "->" + pci + "net/eth0", "sys/devices/virtual/net/br0/lower_veth1": "->sys/devices/virtual/net/veth1",
			"sys/devices/virtual/net/veth1/speed": "10000", "sys/class/net/veth1": "->sys/devices/virtual/net/veth1",
			"sys/class/net/eth0": "->" + pci + "net/eth0", pci + "net/eth0/speed": "2500", pci + "net/eth0/device/x": "",
		}, nil, Machine{Network: Network{Speed: 2500, Port: 2500}}},
		{"a cable that is out", map[string]string{
			"proc/net/route": cable("eth0", "0"), "sys/class/net/eth0": "->" + pci + "net/eth0", pci + "net/eth0/speed": "-1", pci + "net/eth0/device/x": "",
		}, nil, Machine{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := made(t, tt.files)
			got := look(os.DirFS(root), root, tt.devices, func(string) int { return 2500 })
			if got != tt.want {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestBest(t *testing.T) {
	bits := func(list ...int) []uint32 {
		found := make([]uint32, 4)
		for _, bit := range list {
			found[bit/32] |= 1 << (bit % 32)
		}
		return found
	}
	for want, offered := range map[int][]uint32{0: bits(0, 1, 2, 3), 1000: bits(3, 5), 2500: bits(5, 47), 10000: bits(5, 12, 47, 48)} {
		if got := best(offered); got != want {
			t.Errorf("got %d, want %d", got, want)
		}
	}
	if got := best(nil); got != 0 {
		t.Errorf("no list gave %d", got)
	}
	// This one has no speed, and must not make Croft stumble.
	if got := fastest("lo"); got != 0 {
		t.Errorf("the loopback port gave %d", got)
	}
}
