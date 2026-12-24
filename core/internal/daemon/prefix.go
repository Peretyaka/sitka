package daemon

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"slices"
)

// pool supplies local prefixes for networks that collide with something else.
var pool = netip.MustParsePrefix("100.64.0.0/10")

// chooseLocal picks the prefix under which the host sees a network: the previous
// one if still free, else the real one, else the first free block in the pool.
func chooseLocal(real, previous netip.Prefix, used []netip.Prefix) (netip.Prefix, error) {
	free := func(p netip.Prefix) bool { return !slices.ContainsFunc(used, p.Overlaps) }
	if previous.IsValid() && previous.Bits() == real.Bits() && free(previous) {
		return previous, nil
	}
	if free(real) {
		return real, nil
	}
	if real.Bits() >= pool.Bits() {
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
