package daemon

import (
	"errors"
	"fmt"
	"net"
	"net/netip"

	"github.com/vishvananda/netlink"
	"golang.zx2c4.com/wireguard/tun"
)

type linuxIface struct {
	dev  tun.Device
	link netlink.Link
}

func openIface() (iface, error) {
	dev, err := tun.CreateTUN("sitka0", mtu)
	if err != nil {
		return nil, fmt.Errorf("create interface (root is required): %w", err)
	}
	link, err := netlink.LinkByName("sitka0")
	if err == nil {
		err = netlink.LinkSetUp(link)
	}
	if err != nil {
		dev.Close()
		return nil, err
	}
	return &linuxIface{dev, link}, nil
}

func ipNet(p netip.Prefix) *net.IPNet {
	return &net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())}
}

func prefix(n *net.IPNet) (netip.Prefix, bool) {
	if n == nil {
		return netip.Prefix{}, false
	}
	a, ok := netip.AddrFromSlice(n.IP)
	bits, _ := n.Mask.Size()
	return netip.PrefixFrom(a.Unmap(), bits), ok
}

func (i *linuxIface) addr(self netip.Addr) *netlink.Addr {
	return &netlink.Addr{IPNet: ipNet(netip.PrefixFrom(self, 32))}
}

func (i *linuxIface) route(self netip.Addr, p netip.Prefix) *netlink.Route {
	return &netlink.Route{LinkIndex: i.link.Attrs().Index, Dst: ipNet(p), Src: self.AsSlice(), Scope: netlink.SCOPE_LINK}
}

func (i *linuxIface) device() tun.Device { return i.dev }

func (i *linuxIface) add(self netip.Addr, p netip.Prefix) error {
	if err := netlink.AddrReplace(i.link, i.addr(self)); err != nil {
		return fmt.Errorf("add address %s: %w", self, err)
	}
	if err := netlink.RouteReplace(i.route(self, p)); err != nil {
		netlink.AddrDel(i.link, i.addr(self))
		return fmt.Errorf("add route %s: %w", p, err)
	}
	return nil
}

func (i *linuxIface) remove(self netip.Addr, p netip.Prefix) error {
	return errors.Join(netlink.RouteDel(i.route(self, p)), netlink.AddrDel(i.link, i.addr(self)))
}

func (i *linuxIface) occupied() ([]netip.Prefix, error) {
	routes, err := netlink.RouteList(nil, netlink.FAMILY_V4)
	if err != nil {
		return nil, err
	}
	var out []netip.Prefix
	for _, r := range routes {
		// Very wide routes are default routes in disguise, not networks.
		if p, ok := prefix(r.Dst); ok && r.LinkIndex != i.link.Attrs().Index && p.Bits() >= 8 {
			out = append(out, p)
		}
	}
	return out, nil
}

func (i *linuxIface) addresses() ([]netip.Addr, error) {
	links, err := netlink.LinkList()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, l := range links {
		if l.Attrs().Index == i.link.Attrs().Index || l.Attrs().Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := netlink.AddrList(l, netlink.FAMILY_ALL)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			if p, ok := prefix(a.IPNet); ok && p.Addr().IsGlobalUnicast() {
				out = append(out, p.Addr())
			}
		}
	}
	return out, nil
}
