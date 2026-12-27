//go:build !android

package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"time"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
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
	r := &netlink.Route{LinkIndex: i.link.Attrs().Index, Dst: ipNet(p), Scope: netlink.SCOPE_LINK}
	if self.IsValid() {
		r.Src = self.AsSlice()
	}
	return r
}

func (i *linuxIface) device() tun.Device { return i.dev }
func (i *linuxIface) name() string       { return i.link.Attrs().Name }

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

func (i *linuxIface) addRoute(self netip.Addr, p netip.Prefix) error {
	return netlink.RouteReplace(i.route(self, p))
}

func (i *linuxIface) delRoute(self netip.Addr, p netip.Prefix) error {
	return netlink.RouteDel(i.route(self, p))
}

// setDNS configures systemd-resolved, which forgets it together with the interface.
func (i *linuxIface) setDNS(server netip.Addr, domains []string) error {
	run := func(args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "resolvectl", args...).CombinedOutput()
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("systemd-resolved is not available")
		}
		if err != nil {
			return fmt.Errorf("resolvectl %s: %w: %s", args[0], err, bytes.TrimSpace(out))
		}
		return nil
	}
	if len(domains) == 0 {
		return run("revert", i.name())
	}
	routing := []string{"domain", i.name()}
	for _, d := range domains {
		routing = append(routing, "~"+d) // only for lookups, not for completing names
	}
	// Domains go first: a server without them would get every query.
	return errors.Join(run(routing...), run("default-route", i.name(), "false"), run("dnssec", i.name(), "no"), run("dns", i.name(), server.String()))
}

func (i *linuxIface) occupied() ([]netip.Prefix, error) {
	// Other VPNs keep routes in tables of their own, which come before the main one.
	routes, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Table: unix.RT_TABLE_UNSPEC}, netlink.RT_FILTER_TABLE)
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
