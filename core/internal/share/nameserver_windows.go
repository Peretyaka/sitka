package share

import (
	"errors"
	"net/netip"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// nameserver is what this host uses to look up names: the server of the adapter
// that leads to the internet.
func nameserver() (netip.AddrPort, error) {
	adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_INET, winipcfg.GAAFlagIncludeGateways)
	for _, a := range adapters {
		if a.OperStatus != winipcfg.IfOperStatusUp || a.FirstGatewayAddress == nil {
			continue
		}
		for s := a.FirstDNSServerAddress; s != nil; s = s.Next {
			if ip, ok := netip.AddrFromSlice(s.Address.IP()); ok && ip.Unmap().Is4() {
				return netip.AddrPortFrom(ip.Unmap(), 53), nil
			}
		}
	}
	return netip.AddrPort{}, errors.Join(errors.New("this host has no IPv4 name server"), err)
}
