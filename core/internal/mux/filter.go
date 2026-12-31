package mux

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"sync"
	"time"

	"sitka/internal/inet"
)

// Allow lets connections from some peers pass to some addresses that this node answers for.
type Allow struct {
	Everyone bool // in the network; otherwise From
	From     []netip.Prefix
	// Everything includes sites and the internet; otherwise To, and the internet if set.
	Everything bool
	To         []netip.Prefix
	Internet   bool
	// Protocol is an IP protocol number, 0 for all. Ports has the first and last ports of
	// ranges, none for all.
	Protocol byte
	Ports    [][2]uint16
}

// Filter decides what may come to this node, to the subnets it shares, and to the devices
// attached to it. Answers to connections from there pass without a rule.
type Filter struct {
	everyone []*Allow
	hosts    map[netip.Addr][]*Allow
	subnets  []subnetRule
}

var nobody = NewFilter(nil)

type subnetRule struct {
	from  netip.Prefix
	allow *Allow
}

func NewFilter(rules []Allow) *Filter {
	f := &Filter{hosts: map[netip.Addr][]*Allow{}}
	for i := range rules {
		a := &rules[i]
		if a.Everyone {
			f.everyone = append(f.everyone, a)
			continue
		}
		for _, p := range a.From {
			if p.IsSingleIP() {
				f.hosts[p.Addr()] = append(f.hosts[p.Addr()], a)
			} else {
				f.subnets = append(f.subnets, subnetRule{p, a})
			}
		}
	}
	return f
}

// Allows reports whether a rule lets a connection pass.
func (f *Filter) Allows(src, dst netip.Addr, proto byte, port uint16) bool {
	return f.allows(src, dst, proto, port, true)
}

// allows checks a connection from one address to another. Without ok the port is unknown.
func (f *Filter) allows(src, dst netip.Addr, proto byte, port uint16, ok bool) bool {
	match := func(a *Allow) bool {
		return (a.Everything || contains(a.To, dst) || a.Internet && (inet.Public(dst) || dst == inet.ExitDNS)) &&
			(a.Protocol == 0 || a.Protocol == proto) &&
			(len(a.Ports) == 0 || ok && slices.ContainsFunc(a.Ports, func(r [2]uint16) bool { return r[0] <= port && port <= r[1] }))
	}
	return slices.ContainsFunc(f.everyone, match) || slices.ContainsFunc(f.hosts[src], match) ||
		slices.ContainsFunc(f.subnets, func(s subnetRule) bool { return s.from.Contains(src) && match(s.allow) })
}

const (
	udpIdle    = 3 * time.Minute
	closedIdle = 2 * time.Minute // after the first FIN or RST

	tcpFIN, tcpSYN, tcpRST, tcpACK = 1, 2, 4, 16
)

// connKey is a connection in the direction in which it was opened.
type connKey struct {
	src, dst         netip.Addr
	proto            byte
	fragment         bool // then srcPort is the identifier of the packet
	srcPort, dstPort uint16
}

func (k connKey) reverse() connKey {
	k.src, k.dst, k.srcPort, k.dstPort = k.dst, k.src, k.dstPort, k.srcPort
	return k
}

type conn struct {
	used time.Time
	idle time.Duration
}

// connTable forgets connections that are idle, and any of them when it is full.
type connTable struct {
	list  map[connKey]*conn
	swept time.Time
}

func (t *connTable) use(k connKey, now time.Time) *conn {
	c := t.list[k]
	if c == nil || now.Sub(c.used) > c.idle {
		return nil
	}
	c.used = now
	return c
}

func (t *connTable) add(k connKey, idle time.Duration, now time.Time) {
	if t.list == nil {
		t.list = map[connKey]*conn{}
	}
	if now.Sub(t.swept) > flowSweep {
		t.swept = now
		for k, c := range t.list {
			if now.Sub(c.used) > c.idle {
				delete(t.list, k)
			}
		}
	}
	if len(t.list) >= maxFlows {
		for k := range t.list {
			delete(t.list, k)
			break
		}
	}
	t.list[k] = &conn{now, idle}
}

// guard applies a Filter and remembers connections, so that answers can pass.
type guard struct {
	mu sync.Mutex
	// ours were opened from this side. theirs are UDP exchanges that a rule has let in: what
	// we send there is an answer, and must not keep them open once the rule is gone.
	ours, theirs connTable
	fragments    connTable // let in; only the first fragment of a packet carries ports
}

// parts describes a valid packet. Without ok it has no ports that could be read.
func parts(b []byte) (k connKey, body []byte, ok bool) {
	k.src, k.dst = addrs(b)
	k.proto, body = b[9], b[headerLen(b):]
	if binary.BigEndian.Uint16(b[6:])&0x1fff != 0 {
		k.fragment, k.srcPort = true, binary.BigEndian.Uint16(b[4:])
		return k, body, false
	}
	k.srcPort, k.dstPort, ok = flowPorts(k.proto, body)
	return k, body, ok
}

// portless protocols, such as GRE, are told apart by addresses only.
func portless(proto byte) bool { return proto != protoTCP && proto != protoUDP && proto != protoICMP }

func tcpFlags(k connKey, body []byte) byte {
	if k.proto != protoTCP || len(body) < 14 {
		return 0
	}
	return body[13]
}

func (c *conn) follow(flags byte) {
	if flags&(tcpFIN|tcpRST) != 0 {
		c.idle = closedIdle
	}
}

// leaving notes a packet that this side sends.
func (g *guard) leaving(b []byte) {
	k, body, ok := parts(b)
	if k.fragment || !ok && !portless(k.proto) {
		return
	}
	now, flags := time.Now(), tcpFlags(k, body)
	g.mu.Lock()
	defer g.mu.Unlock()
	opens, idle := true, udpIdle
	switch k.proto {
	case protoTCP:
		opens, idle = flags&(tcpSYN|tcpACK) == tcpSYN, flowIdle
	case protoICMP:
		opens = body[0] == 8
	}
	if opens && k.proto == protoTCP {
		g.ours.add(k, idle, now) // the ports may have been used before
	} else if c := g.ours.use(k, now); c != nil {
		c.follow(flags)
	} else if opens && g.theirs.use(k.reverse(), now) == nil {
		g.ours.add(k, idle, now)
	}
}

// admits reports whether a packet may come to this side.
func (g *guard) admits(f *Filter, b []byte) bool {
	k, body, ok := parts(b)
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	if k.fragment {
		return g.fragments.use(k, now) != nil || f.allows(k.src, k.dst, k.proto, 0, false)
	}
	if !g.passes(f, k, body, ok, now) {
		return false
	}
	if moreFragments(b) {
		g.fragments.add(connKey{src: k.src, dst: k.dst, proto: k.proto, fragment: true, srcPort: binary.BigEndian.Uint16(b[4:])}, flowSweep, now)
	}
	return true
}

func (g *guard) passes(f *Filter, k connKey, body []byte, ok bool, now time.Time) bool {
	// An echo request is never an answer.
	if (ok || portless(k.proto)) && !(k.proto == protoICMP && body[0] == 8) {
		if c := g.ours.use(k.reverse(), now); c != nil {
			c.follow(tcpFlags(k, body))
			return true
		}
	}
	if f.allows(k.src, k.dst, k.proto, k.dstPort, ok) {
		if (ok || portless(k.proto)) && k.proto != protoTCP && k.proto != protoICMP {
			if g.theirs.use(k, now) == nil {
				g.theirs.add(k, udpIdle, now)
			}
		}
		return true
	}
	// An error is about a packet that this side has sent, and quotes it.
	if k.proto != protoICMP || len(body) < 8 || !slices.Contains([]byte{3, 11, 12}, body[0]) || !header(body[8:]) {
		return false
	}
	sent, _, ok := parts(body[8:])
	if sent.src != k.dst || sent.fragment || !ok && !portless(sent.proto) {
		return false
	}
	return g.ours.use(sent, now) != nil || f.allows(sent.dst, sent.src, sent.proto, sent.srcPort, ok)
}

// SetFilter limits what may come through this port. nil lets everything pass.
func (p *Port) SetFilter(f *Filter) { p.filter.Store(f) }
