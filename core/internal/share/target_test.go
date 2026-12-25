package share

import (
	"net"
	"net/netip"
	"testing"
)

func TestTarget(t *testing.T) {
	list := []net.Addr{&net.IPNet{IP: net.IPv4(203, 0, 113, 5).To4(), Mask: net.CIDRMask(24, 32)}}
	interfaceAddrs = func() ([]net.Addr, error) { return list, nil }
	defer func() { interfaceAddrs = net.InterfaceAddrs }()
	for a, ok := range map[string]bool{
		"203.0.113.5:22":    false, // this host, behind its firewall
		"203.0.113.77:80":   false, // its neighbour
		"198.51.100.1:443":  true,
		"192.168.10.5:80":   true, // a shared subnet
		"100.127.255.54:80": false,
	} {
		if _, err := target(netip.MustParseAddrPort(a)); (err == nil) != ok {
			t.Errorf("%s: %v", a, err)
		}
	}
}
