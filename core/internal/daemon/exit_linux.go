//go:build !android

package daemon

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"sitka/internal/direct"
	"sitka/internal/inet"
)

const (
	exitTable    = 20852
	exitPriority = 5280 // before the main table and after other VPNs
)

// checkExit explains in advance why the host could not use an exit.
func (i *linuxIface) checkExit() error {
	read := func(path string) string { b, _ := os.ReadFile(path); return strings.TrimSpace(string(b)) }
	const dir = "/proc/sys/net/ipv4/conf/"
	files, _ := filepath.Glob(dir + "*/rp_filter")
	all := read(dir + "all/rp_filter")
	for _, f := range files {
		name := filepath.Base(filepath.Dir(f))
		if name == "all" || name == "default" || name == "lo" || name == i.name() {
			continue
		}
		// The stricter setting is 1, but the kernel uses the greater number.
		if max(all, read(f)) == "1" {
			return fmt.Errorf("strict reverse path filtering on %s would cut this device off, allow it with: sysctl net.ipv4.conf.all.rp_filter=2", name)
		}
	}
	return nil
}

// exitRules send everything but our own sockets to exitTable, unless the main
// table knows more than a default route.
func exitRules() (rules []*netlink.Rule) {
	families := []int{unix.AF_INET}
	if _, err := os.Stat("/proc/net/if_inet6"); err == nil {
		families = append(families, unix.AF_INET6)
	}
	for _, f := range families {
		local := netlink.NewRule()
		local.Family, local.Priority, local.Table, local.SuppressPrefixlen = f, exitPriority, unix.RT_TABLE_MAIN, 0
		rest := netlink.NewRule()
		rest.Family, rest.Priority, rest.Table, rest.Mark, rest.Invert = f, exitPriority+1, exitTable, direct.Mark, true
		rules = append(rules, local, rest)
	}
	return rules
}

func blocked(family int) *netlink.Route {
	zero := &net.IPNet{IP: net.IPv4zero.To4(), Mask: net.CIDRMask(0, 32)}
	if family == unix.AF_INET6 {
		zero = &net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)}
	}
	return &netlink.Route{Family: family, Dst: zero, Table: exitTable, Type: unix.RTN_UNREACHABLE, Priority: 1 << 20}
}

// setExit sends internet traffic into the interface with the given source address.
// Without one it goes nowhere. IPv6 is blocked, because exits do not carry it.
func (i *linuxIface) setExit(self netip.Addr) error {
	var errs error
	in := i.route(self, everything)
	in.Table = exitTable
	rules := exitRules()
	// The blocking route stays behind if we crash. While we run, the one into the
	// interface always exists: without it, reverse path filtering would also drop
	// answers to our own sockets.
	for _, r := range []*netlink.Route{blocked(unix.AF_INET), in} {
		errs = errors.Join(errs, netlink.RouteReplace(r))
	}
	if len(rules) > 2 {
		errs = errors.Join(errs, netlink.RouteReplace(blocked(unix.AF_INET6)))
	}
	names := i.route(self, netip.PrefixFrom(inet.ExitDNS, 32))
	if self.IsValid() {
		errs = errors.Join(errs, netlink.RouteReplace(names))
	}
	if errs != nil {
		return fmt.Errorf("add exit routes: %w", errs)
	}
	for _, r := range rules {
		if err := netlink.RuleAdd(r); err != nil && !errors.Is(err, unix.EEXIST) {
			return fmt.Errorf("add exit rule: %w", err)
		}
	}
	return nil
}

func (i *linuxIface) clearExit() (errs error) {
	for _, r := range exitRules() {
		if err := netlink.RuleDel(r); err != nil && !errors.Is(err, unix.ENOENT) {
			errs = errors.Join(errs, fmt.Errorf("remove exit rule: %w", err))
		}
	}
	for _, f := range []int{unix.AF_INET, unix.AF_INET6} {
		routes, _ := netlink.RouteListFiltered(f, &netlink.Route{Table: exitTable}, netlink.RT_FILTER_TABLE)
		for _, r := range routes {
			netlink.RouteDel(&r) // harmless without the rules
		}
	}
	netlink.RouteDel(i.route(netip.Addr{}, netip.PrefixFrom(inet.ExitDNS, 32)))
	return errs
}
