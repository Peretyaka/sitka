package daemon

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
)

// pools supply local prefixes for networks that collide with something else, best
// first. They avoid the defaults of popular products:
//   - 198.18.0.0/15 is for tests of equipment. Clash and sing-box hand out fake
//     addresses from its start, OrbStack uses its end; the middle is free.
//   - 10.112.0.0/12 is for large networks. It lies between services of Kubernetes
//     (10.96.0.0/12) and Google Cloud with OpenShift (from 10.128.0.0).
//   - 100.64.0.0/10 belongs to Tailscale, NetBird, WARP and some providers, so it
//     only serves hosts where nothing else uses it, see occupied.
var pools = []netip.Prefix{
	netip.MustParsePrefix("198.19.0.0/17"),
	netip.MustParsePrefix("10.112.0.0/12"),
	shared,
}

var shared = netip.MustParsePrefix("100.64.0.0/10")

// chooseLocal picks the prefix under which the host sees a network: the previous
// one if still free, else the real one, else the first free block in the pools.
func chooseLocal(real, previous netip.Prefix, used []netip.Prefix) (netip.Prefix, error) {
	free := func(p netip.Prefix) bool { return !slices.ContainsFunc(used, p.Overlaps) }
	if previous.IsValid() && previous.Bits() == real.Bits() && free(previous) {
		return previous, nil
	}
	if free(real) {
		return real, nil
	}
	for _, pool := range pools {
		if real.Bits() < pool.Bits() {
			continue
		}
		base := pool.Addr().As4()
		step := uint32(1) << (32 - real.Bits())
		for i := range uint32(1) << (real.Bits() - pool.Bits()) {
			a := binary.BigEndian.AppendUint32(nil, binary.BigEndian.Uint32(base[:])+i*step)
			if p := netip.PrefixFrom(netip.AddrFrom4([4]byte(a)), real.Bits()); free(p) {
				return p, nil
			}
		}
	}
	return netip.Prefix{}, fmt.Errorf("%s conflicts with another network and no replacement range is free", real)
}
