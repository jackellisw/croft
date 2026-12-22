package machine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
)

// Received counts the bytes that came in over the network that a process sees,
// since that network is there.
func Received(pid int) (int64, error) { return received(os.DirFS("/proc"), pid) }

// inner starts the names of links that carry what another link brought in
// already. With the network of this machine, a container sees them all.
var inner = []string{"lo", "docker", "br-", "veth", "tun", "wg"}

// received reads the table that https://man7.org/linux/man-pages/man5/proc_pid_net.5.html describes.
func received(proc fs.FS, pid int) (int64, error) {
	text, err := fs.ReadFile(proc, fmt.Sprintf("%d/net/dev", pid))
	if err != nil {
		return 0, err
	}
	total, links := int64(0), 0
next:
	for line := range strings.Lines(string(text)) {
		name, counts, found := strings.Cut(line, ":")
		fields := strings.Fields(counts)
		if !found || len(fields) == 0 {
			continue
		}
		for _, start := range inner {
			if strings.HasPrefix(strings.TrimSpace(name), start) {
				continue next
			}
		}
		n, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil {
			return 0, err
		}
		total += n
		links++
	}
	if links == 0 {
		return 0, errors.New("there is no network link to count")
	}
	return total, nil
}
