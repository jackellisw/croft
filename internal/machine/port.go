package machine

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// words is the most room for each list of speeds. Linux needs 4 today.
const words = 16

// linkSettings is ethtool_link_settings in Linux's ethtool.h, which is what the
// ethtool program shows.
type linkSettings struct {
	command, speed uint32
	_              [7]uint8
	words          int8
	_              [4]uint8
	_              [7]uint32
	// masks holds the speeds that the port can do, then the ones that it offers.
	masks [3 * words]uint32
}

// request is ifreq in Linux's if.h.
type request struct {
	name [unix.IFNAMSIZ]byte
	data unsafe.Pointer
	_    [16]byte
}

// speeds has the bit of each speed over an ordinary network cable.
var speeds = map[int]int{4: 1000, 5: 1000, 12: 10000, 47: 2500, 48: 5000}

// fastest returns the fastest speed that a port offers over an ordinary cable,
// in Mbit/s, or 0. It asks the driver, and changes nothing.
func fastest(name string) int {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = unix.Close(socket) }()
	settings := &linkSettings{command: unix.ETHTOOL_GLINKSETTINGS}
	// The first answer says how long the lists are, as a number below zero.
	if !ask(socket, name, settings) || settings.words >= 0 || settings.words < -words {
		return 0
	}
	count := int(-settings.words)
	*settings = linkSettings{command: unix.ETHTOOL_GLINKSETTINGS, words: int8(count)} //nolint:gosec // It is at most words.
	if !ask(socket, name, settings) || int(settings.words) != count {
		return 0
	}
	return best(settings.masks[count : 2*count])
}

func ask(socket int, name string, settings *linkSettings) bool {
	r := request{data: unsafe.Pointer(settings)} //nolint:gosec // Linux reads and fills it during the call.
	if len(name) >= len(r.name) {
		return false
	}
	copy(r.name[:], name)
	_, _, failed := unix.Syscall(unix.SYS_IOCTL, uintptr(socket), unix.SIOCETHTOOL, uintptr(unsafe.Pointer(&r))) //nolint:gosec // The same.
	runtime.KeepAlive(settings)
	return failed == 0
}

func best(offered []uint32) int {
	most := 0
	for bit, speed := range speeds {
		if bit/32 < len(offered) && offered[bit/32]&(1<<(bit%32)) != 0 {
			most = max(most, speed)
		}
	}
	return most
}
