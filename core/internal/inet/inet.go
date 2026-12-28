// Package inet tells addresses of the internet from all others.
package inet

import (
	"net/netip"
	"slices"
)

// ExitDNS stands for the name server of the device that gives internet access.
var ExitDNS = netip.MustParseAddr("198.19.127.54")

var special = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"), // carriers and other VPNs
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), // tests of equipment, and ourselves
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("168.63.129.16/32"), // the host of virtual machines in Azure
}

// Public reports whether an IPv4 address belongs to the internet.
func Public(a netip.Addr) bool {
	return a.Is4() && a.IsGlobalUnicast() && !a.IsPrivate() &&
		!slices.ContainsFunc(special, func(p netip.Prefix) bool { return p.Contains(a) })
}

// Sites holds the addresses with which devices stand in for sites that are reached
// through them. Every such device of a network has a range of SitesBits.
var Sites = netip.MustParsePrefix("198.19.128.0/18")

const SitesBits = 22
