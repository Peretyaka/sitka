package daemon

import (
	"net/netip"

	"golang.zx2c4.com/wireguard/tun"
)

const mtu = 1420

// iface is the shared TUN interface as the operating system sees it.
type iface interface {
	device() tun.Device
	add(self netip.Addr, prefix netip.Prefix) error
	remove(self netip.Addr, prefix netip.Prefix) error
	// occupied lists prefixes that other interfaces already use.
	occupied() ([]netip.Prefix, error)
	// addresses lists host addresses at which peers may reach us.
	addresses() ([]netip.Addr, error)
}
