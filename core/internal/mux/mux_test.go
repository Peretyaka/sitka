package mux

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/tun/tuntest"
)

var (
	office = netip.MustParsePrefix("10.7.0.0/24")
	mapped = netip.MustParsePrefix("100.64.3.0/24")
	addr   = netip.MustParseAddr
)

func sum(b []byte, c uint32) uint16 {
	for i := 0; i+1 < len(b); i += 2 {
		c += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	if len(b)%2 == 1 {
		c += uint32(b[len(b)-1]) << 8
	}
	for c > 0xffff {
		c = c>>16 + c&0xffff
	}
	return ^uint16(c)
}

// transport computes the checksum over body; a correct packet yields zero.
func transport(b []byte) uint16 {
	body := b[headerLen(b):]
	if b[9] == protoICMP {
		return sum(body, 0)
	}
	var c uint32
	for i := 12; i < 20; i += 2 {
		c += uint32(binary.BigEndian.Uint16(b[i:]))
	}
	return sum(body, c+uint32(b[9])+uint32(len(body)))
}

func build(proto byte, src, dst string, body []byte) []byte {
	b := make([]byte, 20, 20+len(body))
	b[0], b[8], b[9] = 0x45, 64, proto
	binary.BigEndian.PutUint16(b[2:], uint16(20+len(body)))
	s, d := addr(src).As4(), addr(dst).As4()
	copy(b[12:], s[:])
	copy(b[16:], d[:])
	binary.BigEndian.PutUint16(b[10:], sum(b, 0))
	b = append(b, body...)
	at := map[byte]int{protoTCP: 16, protoUDP: 6, protoICMP: 2}[proto]
	b[20+at], b[21+at] = 0, 0
	c := transport(b)
	if proto == protoUDP && c == 0 {
		c = 0xffff // zero means no checksum
	}
	binary.BigEndian.PutUint16(b[20+at:], c)
	return b
}

func TestRewriteKeepsChecksumsValid(t *testing.T) {
	for range 2000 {
		for _, proto := range []byte{protoTCP, protoUDP, protoICMP} {
			body := make([]byte, 20+rand.IntN(50))
			for i := range body {
				body[i] = byte(rand.Uint32())
			}
			if proto == protoICMP { // an error quoting a packet in the other direction
				body = append([]byte{3, 3, 0, 0, 0, 0, 0, 0}, build(protoUDP, "10.7.0.9", "10.7.0.1", body)[:28]...)
			}
			b := build(proto, "10.7.0.1", "10.7.0.9", body)
			orig := bytes.Clone(b)
			rewrite(b, mapping{{office, mapped}})
			if s, d := addrs(b); s != addr("100.64.3.1") || d != addr("100.64.3.9") {
				t.Fatalf("addresses: %v %v", s, d)
			}
			if sum(b[:20], 0) != 0 || transport(b) != 0 {
				t.Fatalf("bad checksum, protocol %d", proto)
			}
			if proto == protoICMP {
				if s, d := addrs(b[28:]); s != addr("100.64.3.9") || d != addr("100.64.3.1") || sum(b[28:48], 0) != 0 {
					t.Fatalf("quoted header: %v %v", s, d)
				}
			}
			rewrite(b, mapping{{mapped, office}})
			if !bytes.Equal(b, orig) {
				t.Fatalf("round trip changed the packet, protocol %d", proto)
			}
		}
	}
}

func TestOverlappingNetworksStaySeparate(t *testing.T) {
	host := tuntest.NewChannelTUN()
	defer host.TUN().Close()
	m := New(host.TUN())
	attach := func(self string, local netip.Prefix) *Port {
		t.Helper()
		p, err := m.Attach(addr(self), office, local)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := attach("10.7.0.1", office), attach("10.7.0.2", mapped)
	if _, err := m.Attach(addr("10.7.0.3"), office, office); err == nil {
		t.Fatal("overlapping local prefixes were accepted")
	}

	read := func(p *Port) []byte {
		t.Helper()
		ch := make(chan []byte, 1)
		go func() {
			buf, sizes := make([]byte, 2000), make([]int, 1)
			if n, _ := p.Read([][]byte{buf}, sizes, 16); n == 1 {
				ch <- buf[16 : 16+sizes[0]]
			}
		}()
		select {
		case pkt := <-ch:
			return pkt
		case <-time.After(5 * time.Second):
			t.Fatal("no packet")
			return nil
		}
	}
	udp := make([]byte, 12)

	// Wrong source and unknown destination are dropped; the next packets arrive.
	host.Outbound <- build(protoUDP, "192.168.0.5", "100.64.3.9", udp)
	host.Outbound <- build(protoUDP, "10.7.0.1", "8.8.8.8", udp)
	host.Outbound <- build(protoUDP, "10.7.0.1", "10.7.0.9", udp)
	host.Outbound <- build(protoUDP, "100.64.3.2", "100.64.3.9", udp)
	if got := read(a); !bytes.Equal(got, build(protoUDP, "10.7.0.1", "10.7.0.9", udp)) {
		t.Fatalf("network a got %x", got)
	}
	if got := read(b); !bytes.Equal(got, build(protoUDP, "10.7.0.2", "10.7.0.9", udp)) {
		t.Fatalf("network b got %x", got)
	}

	write := func(p *Port, pkt []byte) {
		if _, err := p.Write([][]byte{append(make([]byte, 16), pkt...)}, 16); err != nil {
			t.Error(err)
		}
	}
	go func() {
		write(b, build(protoUDP, "10.7.0.9", "10.7.0.1", udp))    // not our address
		write(b, build(protoUDP, "192.168.0.1", "10.7.0.2", udp)) // foreign source
		write(b, build(protoUDP, "10.7.0.9", "10.7.0.2", udp))
	}()
	select {
	case got := <-host.Inbound:
		if !bytes.Equal(got, build(protoUDP, "100.64.3.9", "100.64.3.2", udp)) {
			t.Fatalf("host got %x", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no packet on the host")
	}

	b.Close()
	if _, err := b.Read([][]byte{make([]byte, 2000)}, make([]int, 1), 16); err == nil {
		t.Fatal("read from a closed port succeeded")
	}
	attach("10.7.0.2", mapped).Close() // the prefix is free again
}

func TestRoutes(t *testing.T) {
	host := tuntest.NewChannelTUN()
	defer host.TUN().Close()
	m := New(host.TUN())
	p, err := m.Attach(addr("10.7.0.1"), office, office)
	if err != nil {
		t.Fatal(err)
	}
	q, err := m.Attach(addr("10.7.0.1"), office, mapped)
	if err != nil {
		t.Fatal(err)
	}
	prefix := netip.MustParsePrefix
	lan, lanLocal := prefix("192.168.1.0/24"), prefix("100.64.9.0/24")
	delivered := make(chan []byte, 1)
	if err := p.SetRoutes(Routes{
		Remote:  []Route{{lan, lanLocal}},
		Transit: []netip.Prefix{prefix("10.7.0.50/32")},
		Shared:  []netip.Prefix{prefix("172.20.0.0/16")},
		Deliver: func(b []byte) { delivered <- bytes.Clone(b) },
	}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Route{{lan, lanLocal}, {lan, mapped}, {office, prefix("100.64.10.0/24")}} {
		if err := q.SetRoutes(Routes{Remote: []Route{bad}}); err == nil {
			t.Errorf("%v was accepted", bad)
		}
	}

	udp := make([]byte, 12)
	queued := func(want []byte) {
		t.Helper()
		select {
		case pkt := <-p.queue:
			if !bytes.Equal(pkt.b[:pkt.n], want) {
				t.Fatalf("queued %x", pkt.b[:pkt.n])
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no packet")
		}
	}
	host.Outbound <- build(protoUDP, "10.7.0.1", "100.64.9.7", udp)
	queued(build(protoUDP, "10.7.0.1", "192.168.1.7", udp))

	write := func(src, dst string) {
		p.Write([][]byte{append(make([]byte, 16), build(protoUDP, src, dst, udp)...)}, 16)
	}
	write("10.7.0.9", "10.7.0.50") // to a peer behind this node, and back
	queued(build(protoUDP, "10.7.0.9", "10.7.0.50", udp))
	write("10.7.0.50", "192.168.1.7")
	queued(build(protoUDP, "10.7.0.50", "192.168.1.7", udp))
	write("10.7.0.9", "10.7.0.8")    // this node is not a way between other peers
	write("10.7.0.9", "192.168.1.7") // nor to subnets of other nodes
	write("10.7.0.50", "8.8.8.8")
	write("8.8.8.8", "172.20.0.5")
	if len(p.queue)+len(delivered) != 0 {
		t.Fatal("a packet passed that should not")
	}
	write("10.7.0.9", "172.20.0.5")
	if got := <-delivered; !bytes.Equal(got, build(protoUDP, "10.7.0.9", "172.20.0.5", udp)) {
		t.Fatalf("delivered %x", got)
	}
	go write("192.168.1.7", "10.7.0.1")
	if got := <-host.Inbound; !bytes.Equal(got, build(protoUDP, "100.64.9.7", "10.7.0.1", udp)) {
		t.Fatalf("host got %x", got)
	}
}
