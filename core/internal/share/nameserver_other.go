//go:build !windows

package share

import (
	"errors"
	"net/netip"
	"os"
	"strings"
)

// nameserver is what this host uses to look up names.
func nameserver() (netip.AddrPort, error) {
	b, err := os.ReadFile("/etc/resolv.conf")
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil && a.Is4() {
				return netip.AddrPortFrom(a, 53), nil
			}
		}
	}
	return netip.AddrPort{}, errors.Join(errors.New("this host has no IPv4 name server"), err)
}
