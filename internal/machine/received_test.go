package machine

import (
	"testing"
	"testing/fstest"
)

const devices = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999      10    0    0    0     0          0         0      999      10    0    0    0     0       0          0
  eth0:123456 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0
  eth1: 44 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0
  tun0: 1000 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0
br-1234: 1000 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0
`

func TestReceived(t *testing.T) {
	proc := fstest.MapFS{"7/net/dev": {Data: []byte(devices)}, "8/net/dev": {Data: []byte("a\nb\n    lo: 9 1\n")}, "9/net/dev": {Data: []byte("eth0: many")}}
	if got, err := received(proc, 7); got != 123500 || err != nil {
		t.Errorf("got %d, %v", got, err)
	}
	for _, pid := range []int{0, 8, 9} {
		if got, err := received(proc, pid); err == nil {
			t.Errorf("process %d received %d", pid, got)
		}
	}
}
