package mux

import (
	"encoding/binary"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxFlows  = 1 << 16
	flowSweep = time.Minute
	flowIdle  = 2 * time.Hour // as long as systems keep idle TCP connections
)

// flows remembers connections that the host started from its address in another
// network. Not every system lets a route name its source address, and then it picks
// one of the interface. Such packets leave with the right address, and the answers
// must come back to the one that the program uses.
type flows struct {
	some  atomic.Bool
	mu    sync.Mutex
	list  map[flowKey]*flow
	swept time.Time
}

// flowKey is a connection as the host sees it, without its own address.
type flowKey struct {
	remote       netip.Addr
	proto        byte
	fragment     bool // then the port is the identifier of the packet
	ours, theirs uint16
}

type flow struct {
	self netip.Addr
	used time.Time
}

// flowPorts finds what tells connections apart. first and second are the ports in the
// order of the packet.
func flowPorts(proto byte, body []byte) (first, second uint16, ok bool) {
	if len(body) < 8 {
		return
	}
	switch proto {
	case protoTCP, protoUDP:
		return binary.BigEndian.Uint16(body), binary.BigEndian.Uint16(body[2:]), true
	case protoICMP:
		if body[0] == 0 || body[0] == 8 { // echo
			id := binary.BigEndian.Uint16(body[4:])
			return id, id, true
		}
	}
	return
}

// keyOf describes a valid packet to (out) or from the remote side.
func keyOf(b []byte, out bool) (k flowKey, ok bool) {
	src, dst := addrs(b)
	k.proto, k.remote = b[9], src
	if out {
		k.remote = dst
	}
	if binary.BigEndian.Uint16(b[6:])&0x1fff != 0 {
		return fragmentKey(k, b), true
	}
	first, second, ok := flowPorts(k.proto, b[headerLen(b):])
	if k.ours, k.theirs = second, first; out {
		k.ours, k.theirs = first, second
	}
	return k, ok
}

func fragmentKey(k flowKey, b []byte) flowKey {
	return flowKey{remote: k.remote, proto: k.proto, fragment: true, ours: binary.BigEndian.Uint16(b[4:])}
}

func moreFragments(b []byte) bool { return b[6]&0x20 != 0 }

func only(a, b netip.Addr) mapping {
	return mapping{{netip.PrefixFrom(a, 32), netip.PrefixFrom(b, 32)}}
}

// leave replaces the source of a packet from the host with self. It reports whether
// answers will find the way back.
func (f *flows) leave(b []byte, self netip.Addr) bool {
	k, ok := keyOf(b, true)
	if !ok {
		return false
	}
	src, _ := addrs(b)
	if !k.fragment && !f.remember(k, src) {
		return false
	}
	rewrite(b, only(src, self))
	return true
}

func (f *flows) remember(k flowKey, self netip.Addr) bool {
	now := time.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	if old := f.list[k]; old != nil {
		old.self, old.used = self, now
		return true
	}
	if now.Sub(f.swept) > flowSweep {
		f.swept = now
		for k, v := range f.list {
			if idle := now.Sub(v.used); idle > flowIdle || idle > flowSweep && (k.fragment || k.proto != protoTCP) {
				delete(f.list, k)
			}
		}
	}
	if len(f.list) >= maxFlows {
		return false
	}
	if f.list == nil {
		f.list = map[flowKey]*flow{}
	}
	f.list[k] = &flow{self, now}
	f.some.Store(true)
	return true
}

// enter gives a packet for self, as the host sees it, the address that the
// connection started from.
func (f *flows) enter(b []byte, self netip.Addr) {
	if !f.some.Load() {
		return
	}
	k, ok := keyOf(b, false)
	if !ok {
		// An error quotes a packet of ours.
		body := b[headerLen(b):]
		if b[9] != protoICMP || len(body) < 8 || !header(body[8:]) {
			return
		}
		if k, ok = keyOf(body[8:], true); !ok {
			return
		}
	}
	f.mu.Lock()
	v := f.list[k]
	var to netip.Addr
	if v != nil {
		v.used, to = time.Now(), v.self
	}
	f.mu.Unlock()
	if v == nil {
		return
	}
	if !k.fragment && moreFragments(b) {
		f.remember(fragmentKey(k, b), to) // the rest carries no ports
	}
	rewrite(b, only(self, to))
}
