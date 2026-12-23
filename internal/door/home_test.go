package door

import (
	"net"
	"testing"
	"testing/fstest"
)

func TestLeadsHome(t *testing.T) {
	file := &fstest.MapFile{}
	sys := fstest.MapFS{
		"eth0/device/vendor":    file,
		"br0/bridge/bridge_id":  file,
		"br0/lower_bond0/index": file, "br0/lower_tap3/index": file,
		"bond0/lower_eth0/index": file,
		"br-1f2e/bridge/id":      file, "br-1f2e/lower_veth7/index": file,
		"veth7/index":      file,
		"docker0/bridge/x": file,
		"zt1/tun_flags":    file,
	}
	const up = net.FlagUp | net.FlagBroadcast
	mac := net.HardwareAddr{2, 0, 0, 0, 0, 1}
	tests := []struct {
		about string
		link  net.Interface
		want  bool
	}{
		{"a network port", net.Interface{Name: "eth0", Flags: up, HardwareAddr: mac}, true},
		{"the port in a container of its own", net.Interface{Name: "veth7", Flags: up, HardwareAddr: mac}, true},
		{"a bridge on a network port", net.Interface{Name: "br0", Flags: up, HardwareAddr: mac}, true},
		{"a bridge between containers", net.Interface{Name: "br-1f2e", Flags: up, HardwareAddr: mac}, false},
		{"a bridge with nothing on it", net.Interface{Name: "docker0", Flags: up, HardwareAddr: mac}, false},
		{"a VPN", net.Interface{Name: "wg0", Flags: net.FlagUp | net.FlagPointToPoint}, false},
		{"a VPN that doesn't say so", net.Interface{Name: "tun0", Flags: up}, false},
		{"a VPN that looks like a network port", net.Interface{Name: "zt1", Flags: up, HardwareAddr: mac}, false},
		{"this machine", net.Interface{Name: "lo", Flags: net.FlagUp | net.FlagLoopback}, false},
		{"a port without a cable", net.Interface{Name: "eth0", HardwareAddr: mac}, false},
	}
	for _, tt := range tests {
		if got := leadsHome(sys, tt.link); got != tt.want {
			t.Errorf("%s: %t, want %t", tt.about, got, tt.want)
		}
	}
}
