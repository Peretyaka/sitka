package mux

import (
	"encoding/binary"
	"net/netip"
	"slices"
)

const (
	protoICMP = 1
	protoTCP  = 6
	protoUDP  = 17
)

// valid reports whether b is a complete IPv4 packet. IPv6 is not supported yet.
func valid(b []byte) bool {
	return header(b) && int(binary.BigEndian.Uint16(b[2:])) == len(b)
}

func header(b []byte) bool {
	return len(b) >= 20 && b[0]>>4 == 4 && headerLen(b) >= 20 && headerLen(b) <= len(b)
}

func headerLen(b []byte) int { return int(b[0]&0x0f) * 4 }

func addrs(b []byte) (src, dst netip.Addr) {
	return netip.AddrFrom4([4]byte(b[12:16])), netip.AddrFrom4([4]byte(b[16:20]))
}

// Translate moves an address from one prefix to the same host in another.
// Addresses outside from are returned unchanged.
func Translate(a netip.Addr, from, to netip.Prefix) netip.Addr {
	if !from.Contains(a) {
		return a
	}
	src, base := a.As4(), to.Addr().As4()
	mask := ^uint32(0) << (32 - to.Bits())
	v := binary.BigEndian.Uint32(base[:])&mask | binary.BigEndian.Uint32(src[:])&^mask
	return netip.AddrFrom4([4]byte(binary.BigEndian.AppendUint32(nil, v)))
}

type pair struct{ from, to netip.Prefix }

// mapping translates addresses; the first matching prefix applies.
type mapping []pair

func (m mapping) covers(a netip.Addr) bool {
	return slices.ContainsFunc(m, func(p pair) bool { return p.from.Contains(a) })
}

func (m mapping) translate(a netip.Addr) netip.Addr {
	for _, p := range m {
		if p.from.Contains(a) {
			return Translate(a, p.from, p.to)
		}
	}
	return a
}

func (m mapping) identity() bool {
	return !slices.ContainsFunc(m, func(p pair) bool { return p.from != p.to })
}

// rewrite translates both addresses of a valid packet and fixes checksums.
func rewrite(b []byte, m mapping) {
	if m.identity() {
		return
	}
	old := rewriteHeader(b, m)
	if binary.BigEndian.Uint16(b[6:])&0x1fff != 0 {
		return // a later fragment carries no transport header
	}
	body := b[headerLen(b):]
	switch b[9] {
	case protoTCP:
		if len(body) >= 18 {
			adjust(body[16:18], old[:], b[12:20])
		}
	case protoUDP:
		if len(body) >= 8 && (body[6] != 0 || body[7] != 0) { // zero means no checksum
			adjust(body[6:8], old[:], b[12:20])
			if body[6] == 0 && body[7] == 0 {
				body[6], body[7] = 0xff, 0xff
			}
		}
	case protoICMP:
		// Errors quote the packet that caused them. Fixing the quoted header
		// checksum keeps its sum constant, so the ICMP checksum stays right.
		if len(body) >= 8 && (body[0] == 3 || body[0] == 11 || body[0] == 12) && header(body[8:]) {
			rewriteHeader(body[8:], m)
		}
	}
}

func rewriteHeader(b []byte, m mapping) (old [8]byte) {
	copy(old[:], b[12:20])
	src, dst := addrs(b)
	s, d := m.translate(src).As4(), m.translate(dst).As4()
	copy(b[12:], s[:])
	copy(b[16:], d[:])
	adjust(b[10:12], old[:], b[12:20])
	return old
}

// adjust updates a checksum after old was replaced by new (RFC 1624).
func adjust(sum, old, new []byte) {
	c := uint32(^binary.BigEndian.Uint16(sum))
	for i := 0; i < len(old); i += 2 {
		c += uint32(^binary.BigEndian.Uint16(old[i:])) + uint32(binary.BigEndian.Uint16(new[i:]))
	}
	for c > 0xffff {
		c = c>>16 + c&0xffff
	}
	binary.BigEndian.PutUint16(sum, ^uint16(c))
}
