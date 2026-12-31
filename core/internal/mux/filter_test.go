package mux

import (
	"encoding/binary"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"
)

func ports(from, to uint16, rest ...byte) []byte {
	b := make([]byte, 20)
	binary.BigEndian.PutUint16(b, from)
	binary.BigEndian.PutUint16(b[2:], to)
	copy(b[4:], rest)
	return b
}

func tcp(src, dst string, from, to uint16, flags byte) []byte {
	b := ports(from, to)
	b[13] = flags
	return build(protoTCP, src, dst, b)
}

func udp(src, dst string, from, to uint16) []byte {
	return build(protoUDP, src, dst, ports(from, to))
}

func echo(src, dst string, kind byte) []byte {
	return build(protoICMP, src, dst, []byte{kind, 0, 0, 0, 0, 7, 0, 1})
}

func icmpError(src, dst string, quoted []byte) []byte {
	return build(protoICMP, src, dst, append([]byte{3, 3, 0, 0, 0, 0, 0, 0}, quoted[:28]...))
}

// fragment cuts a packet: the first part has the ports, the second one does not.
func fragment(b []byte, second bool) []byte {
	b = append([]byte{}, b...)
	b[4], b[5] = 1, 2
	if b[6] = 0x20; second {
		b[6], b[7] = 0, 1
	}
	return b
}

func hosts(list ...string) (out []netip.Prefix) {
	for _, a := range list {
		out = append(out, netip.PrefixFrom(addr(a), 32))
	}
	return
}

func TestGuard(t *testing.T) {
	const me, ann, ben = "10.7.0.1", "10.7.0.2", "10.7.0.3"
	f := NewFilter([]Allow{
		{From: hosts(ann), To: hosts(me), Protocol: protoTCP, Ports: [][2]uint16{{22, 22}, {8000, 8100}}},
		{From: hosts(ann), To: hosts(me), Protocol: protoUDP, Ports: [][2]uint16{{53, 53}}},
		{From: []netip.Prefix{netip.MustParsePrefix("192.168.1.0/24")}, To: hosts(me)},
	})
	none := NewFilter(nil)
	type step struct {
		what   string
		packet []byte
		in     *Filter // nil: leaves
		want   bool
	}
	for name, steps := range map[string][]step{
		"rules": {
			{"port 22", tcp(ann, me, 5000, 22, tcpSYN), f, true},
			{"in a range", tcp(ann, me, 5000, 8050, tcpSYN), f, true},
			{"another port", tcp(ann, me, 5000, 80, tcpSYN), f, false},
			{"another protocol", udp(ann, me, 5000, 22), f, false},
			{"another peer", tcp(ben, me, 5000, 22, tcpSYN), f, false},
			{"another address", tcp(ann, "10.7.0.9", 5000, 22, tcpSYN), f, false},
			{"ping", echo(ann, me, 8), f, false},
			{"a subnet", echo("192.168.1.9", me, 8), f, true},
			{"too short for ports", build(protoUDP, ann, me, make([]byte, 6+2))[:26], f, false},
		},
		"our TCP": {
			{"answer before", tcp(ben, me, 80, 5000, tcpSYN|tcpACK), f, false},
			{"open", tcp(me, ben, 5000, 80, tcpSYN), nil, true},
			{"answer", tcp(ben, me, 80, 5000, tcpSYN|tcpACK), f, true},
			{"other port", tcp(ben, me, 80, 5001, tcpACK), f, false},
			{"other peer", tcp(ann, me, 80, 5000, tcpACK), f, false},
			{"error", icmpError(ann, me, tcp(me, ben, 5000, 80, tcpACK)), f, true},
			{"error about nothing", icmpError(ann, me, tcp(me, ben, 5009, 80, tcpACK)), f, false},
			{"error about others", icmpError(ann, me, tcp(ann, ben, 5000, 80, tcpACK)), f, false},
		},
		"their TCP ends with the rule": {
			{"open", tcp(ann, me, 5000, 22, tcpSYN), f, true},
			{"answer", tcp(me, ann, 22, 5000, tcpSYN|tcpACK), nil, true},
			{"data", tcp(me, ann, 22, 5000, tcpACK), nil, true},
			{"without the rule", tcp(ann, me, 5000, 22, tcpACK), none, false},
			{"error about an answer", icmpError(ben, me, tcp(me, ann, 22, 5000, tcpACK)), f, true},
			{"the same without the rule", icmpError(ben, me, tcp(me, ann, 22, 5000, tcpACK)), none, false},
		},
		"their UDP ends with the rule": {
			{"ask", udp(ann, me, 5000, 53), f, true},
			{"answer", udp(me, ann, 53, 5000), nil, true},
			{"without the rule", udp(ann, me, 5000, 53), none, false},
			{"answer again", udp(me, ann, 53, 5000), nil, true},
			{"still without", udp(ann, me, 5000, 53), none, false},
		},
		"our UDP": {
			{"ask", udp(me, ben, 5000, 53), nil, true},
			{"answer", udp(ben, me, 53, 5000), none, true},
			{"other port", udp(ben, me, 54, 5000), none, false},
		},
		"our ping": {
			{"ask", echo(me, ben, 8), nil, true},
			{"answer", echo(ben, me, 0), f, true},
			{"their ping", echo(ben, me, 8), f, false},
			{"our answer", echo(me, ann, 0), nil, true},
			{"does not open", echo(ann, me, 0), f, false},
		},
		"fragments": {
			{"second alone", fragment(tcp(ann, me, 5000, 22, tcpSYN), true), f, false},
			{"first", fragment(tcp(ann, me, 5000, 22, tcpSYN), false), f, true},
			{"second", fragment(tcp(ann, me, 5000, 22, tcpSYN), true), f, true},
			{"first to a closed port", fragment(tcp(ben, me, 5000, 22, tcpSYN), false), f, false},
			{"its second", fragment(tcp(ben, me, 5000, 22, tcpSYN), true), f, false},
		},
		"other protocols": {
			{"closed", build(47, ben, me, make([]byte, 20)), f, false},
			{"ours", build(47, me, ben, make([]byte, 20)), nil, true},
			{"answer", build(47, ben, me, make([]byte, 20)), f, true},
		},
	} {
		g := &guard{}
		for _, s := range steps {
			if s.in == nil {
				g.leaving(s.packet)
			} else if got := g.admits(s.in, s.packet); got != s.want {
				t.Errorf("%s, %s: passes %v", name, s.what, got)
			}
		}
	}
}

func TestConnectionsAreForgotten(t *testing.T) {
	var table connTable
	now := time.Now()
	key := func(i int) connKey {
		return connKey{proto: protoUDP, srcPort: uint16(i), dstPort: uint16(i >> 16)}
	}
	table.add(key(0), time.Minute, now)
	if table.use(key(0), now.Add(50*time.Second)) == nil || table.use(key(0), now.Add(100*time.Second)) == nil || table.use(key(0), now.Add(200*time.Second)) != nil {
		t.Error("idle time is counted wrongly")
	}
	for i := range maxFlows + 100 {
		table.add(key(i), time.Minute, now)
	}
	if len(table.list) != maxFlows || table.use(key(maxFlows+99), now) == nil {
		t.Errorf("%d connections, the newest must stay", len(table.list))
	}
	table.add(key(0), time.Minute, now.Add(time.Hour))
	if len(table.list) != 1 {
		t.Errorf("%d connections are left", len(table.list))
	}
}

// A gateway answers for the devices attached to it, and for the subnets it shares.
func TestFilterOfGateway(t *testing.T) {
	const self, router, second, peer = "10.7.0.1", "10.7.0.50", "10.7.0.51", "10.7.0.9"
	host := tuntest.NewChannelTUN()
	defer host.TUN().Close()
	m := New(host.TUN())
	p, err := m.Attach(addr(self), office, office)
	if err != nil {
		t.Fatal(err)
	}
	delivered := 0
	lan := netip.MustParsePrefix("172.20.0.0/16")
	if err := p.SetRoutes(Routes{Transit: hosts(router, second), Shared: []netip.Prefix{lan}, Deliver: func([]byte) { delivered++ }}); err != nil {
		t.Fatal(err)
	}
	p.SetFilter(NewFilter([]Allow{
		{From: hosts(peer), To: hosts(router), Protocol: protoTCP, Ports: [][2]uint16{{80, 80}}},
		{From: hosts(peer), To: []netip.Prefix{lan}, Protocol: protoTCP, Ports: [][2]uint16{{443, 443}}},
	}))
	passed := func() bool {
		select {
		case pkt := <-p.queue:
			packets.Put(pkt)
			return true
		default:
			return false
		}
	}
	for _, c := range []struct {
		what   string
		packet []byte
		want   bool
	}{
		{"allowed", tcp(peer, router, 5000, 80, tcpSYN), true},
		{"answer of the router", tcp(router, peer, 80, 5000, tcpSYN|tcpACK), true},
		{"another port", tcp(peer, router, 5000, 22, tcpSYN), false},
		{"the router connects itself, the peer decides", tcp(router, peer, 6000, 22, tcpSYN), true},
		{"answer to it", tcp(peer, router, 22, 6000, tcpSYN|tcpACK), true},
		{"to another router", tcp(router, second, 6000, 22, tcpSYN), false},
	} {
		p.Write([][]byte{append(make([]byte, headroom), c.packet...)}, headroom)
		if got := passed(); got != c.want {
			t.Errorf("%s: passes %v", c.what, got)
		}
	}
	for _, port := range []uint16{443, 80} {
		p.Write([][]byte{append(make([]byte, headroom), tcp(peer, "172.20.0.5", 5000, port, tcpSYN)...)}, headroom)
	}
	if delivered != 1 {
		t.Errorf("%d packets came to the shared subnet", delivered)
	}

	// The gateway itself needs a rule as well, because a router does not check.
	if m.send(tcp(self, router, 7000, 80, tcpSYN)); passed() {
		t.Error("the gateway reaches the router without a rule")
	}
	if m.send(tcp(self, peer, 7000, 80, tcpSYN)); !passed() {
		t.Error("a connection to a peer is for the peer to refuse")
	}
	p.SetFilter(NewFilter([]Allow{{Everyone: true, Everything: true}}))
	if m.send(tcp(self, router, 7000, 80, tcpSYN)); !passed() {
		t.Error("a rule does not work for the gateway")
	}

	// A peer that leads to the internet may bring only answers from there.
	p.SetRoutes(Routes{Default: true})
	arrives := func(b []byte) bool {
		done := make(chan struct{})
		go func() { p.Write([][]byte{append(make([]byte, headroom), b...)}, headroom); close(done) }()
		select {
		case <-host.Inbound:
			<-done
			return true
		case <-done:
			return false
		}
	}
	if arrives(tcp("203.0.113.10", self, 443, 7001, tcpSYN)) {
		t.Error("the internet connects to a closed network")
	}
	if m.send(tcp(self, "203.0.113.10", 7001, 443, tcpSYN)); !passed() || !arrives(tcp("203.0.113.10", self, 443, 7001, tcpSYN|tcpACK)) {
		t.Error("no answer from the internet")
	}
}

func BenchmarkGuard(b *testing.B) {
	g, f := &guard{}, NewFilter([]Allow{{From: hosts("10.7.0.2"), To: hosts("10.7.0.1"), Protocol: protoTCP, Ports: [][2]uint16{{22, 22}}}})
	in := tcp("10.7.0.2", "10.7.0.1", 5000, 22, tcpACK)
	out := tcp("10.7.0.1", "10.7.0.2", 22, 5000, tcpACK)
	for b.Loop() {
		g.admits(f, in)
		g.leaving(out)
	}
}
