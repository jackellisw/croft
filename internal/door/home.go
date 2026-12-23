package door

import (
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path"
	"strings"
)

// loopback is where Croft always listens. Only this machine can connect to it.
var loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})

// arrived returns the address of this machine that a request came in on.
func arrived(r *http.Request) netip.Addr {
	at, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	if !ok {
		return netip.Addr{}
	}
	return at.AddrPort().Addr().Unmap()
}

// atHome reports whether an address can't be on the internet.
func atHome(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback()
}

// A proxy can say with these for whom it asks. Anybody can send them, so they
// only ever give a reason to refuse.
var (
	clients = []string{"Forwarded", "X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip", "True-Client-Ip"}
	proxies = append([]string{"Via", "X-Forwarded-Host", "X-Forwarded-Proto"}, clients...)
)

// passedOn reports whether a proxy sent a request. Some say so only by speaking
// HTTP/1.0, which no browser does anymore. One that says nothing at all can't be
// told from a person here.
func passedOn(r *http.Request) bool {
	if !r.ProtoAtLeast(1, 1) {
		return true
	}
	for _, name := range proxies {
		if len(r.Header.Values(name)) > 0 {
			return true
		}
	}
	return false
}

// forStranger reports whether a proxy asks for somebody on the internet.
func forStranger(h http.Header) bool {
	for _, name := range clients {
		for _, value := range h.Values(name) {
			for _, word := range strings.FieldsFunc(value, func(r rune) bool { return strings.ContainsRune(` ,;="[]`, r) }) {
				a, err := netip.ParseAddr(word)
				if with, no := netip.ParseAddrPort(word); no == nil {
					a, err = with.Addr(), nil
				}
				if err == nil && !atHome(a) {
					return true
				}
			}
		}
	}
	return false
}

// Home returns the addresses of this machine on the home network. It leaves out
// a VPN, and the networks that containers and virtual machines have among
// themselves. Those are private too, and the people there aren't at home.
func Home() ([]netip.Addr, error) {
	links, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var found []netip.Addr
	for _, link := range links {
		if !leadsHome(os.DirFS("/sys/class/net"), link) {
			continue
		}
		addresses, err := link.Addrs()
		if err != nil {
			continue // It has just gone away.
		}
		for _, a := range addresses {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				found = append(found, p.Addr())
			}
		}
	}
	return found, nil
}

func leadsHome(sys fs.FS, link net.Interface) bool {
	const no = net.FlagLoopback | net.FlagPointToPoint
	if link.Flags&net.FlagUp == 0 || link.Flags&no != 0 || len(link.HardwareAddr) == 0 {
		return false
	}
	// Some VPNs look like a network port, but a program is at the other end.
	if _, err := fs.Stat(sys, path.Join(link.Name, "tun_flags")); err == nil {
		return false
	}
	_, err := fs.Stat(sys, path.Join(link.Name, "bridge"))
	return err != nil || real(sys, link.Name, 3)
}

// real reports whether there is a network port somewhere below a link.
func real(sys fs.FS, name string, deep int) bool {
	if _, err := fs.Stat(sys, path.Join(name, "device")); err == nil {
		return true
	}
	entries, _ := fs.ReadDir(sys, name)
	for _, e := range entries {
		if below, ok := strings.CutPrefix(e.Name(), "lower_"); ok && deep > 0 && real(sys, below, deep-1) {
			return true
		}
	}
	return false
}
