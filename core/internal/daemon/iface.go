package daemon

import (
	"net/netip"

	"golang.zx2c4.com/wireguard/tun"
)

// mtu leaves room for WireGuard, the relay header and links such as PPPoE.
const mtu = 1380

// iface is the shared TUN interface as the operating system sees it.
type iface interface {
	device() tun.Device
	name() string
	add(self netip.Addr, prefix netip.Prefix) error
	remove(self netip.Addr, prefix netip.Prefix) error
	addRoute(self netip.Addr, prefix netip.Prefix) error
	delRoute(self netip.Addr, prefix netip.Prefix) error
	// setDNS makes the system ask server about domains, and only about them.
	setDNS(server netip.Addr, domains []string) error
	// checkExit reports what prevents setExit from working on this host.
	checkExit() error
	// setExit routes internet traffic into the interface, except for connections
	// made by the package direct. Without a source address nothing gets through.
	setExit(self netip.Addr) error
	clearExit() error
	// occupied lists prefixes that other interfaces already use.
	occupied() ([]netip.Prefix, error)
}
