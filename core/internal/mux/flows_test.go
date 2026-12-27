package mux

import (
	"bytes"
	"encoding/binary"
	"testing"

	"golang.zx2c4.com/wireguard/tun/tuntest"
)

// The host talks to network q from its address in network p, as Windows does.
func TestSourceOfAnotherNetwork(t *testing.T) {
	host := tuntest.NewChannelTUN()
	defer host.TUN().Close()
	m := New(host.TUN())
	p, err := m.Attach(addr("10.7.0.1"), office, office)
	if err != nil {
		t.Fatal(err)
	}
	q, err := m.Attach(addr("10.7.0.2"), office, mapped)
	if err != nil {
		t.Fatal(err)
	}
	ports := func(from, to uint16, proto byte) []byte {
		b := make([]byte, 40)
		if proto == protoICMP {
			b[0] = 8
			if from > to {
				b[0] = 0
			}
			binary.BigEndian.PutUint16(b[4:], 7)
			return b
		}
		binary.BigEndian.PutUint16(b, from)
		binary.BigEndian.PutUint16(b[2:], to)
		b[7] = 40
		return b
	}
	sent := func(want []byte) {
		t.Helper()
		pkt := <-q.queue
		if !bytes.Equal(pkt.b[:pkt.n], want) {
			t.Fatalf("sent %x, want %x", pkt.b[:pkt.n], want)
		}
	}
	got := func(in, want []byte) {
		t.Helper()
		go q.Write([][]byte{append(make([]byte, 16), in...)}, 16)
		if b := <-host.Inbound; !bytes.Equal(b, want) {
			t.Fatalf("host got %x, want %x", b, want)
		}
	}
	for _, proto := range []byte{protoTCP, protoUDP, protoICMP} {
		there, back := ports(5000, 8080, proto), ports(8080, 5000, proto)
		host.Outbound <- build(proto, "10.7.0.1", "100.64.3.9", there)
		sent(build(proto, "10.7.0.2", "10.7.0.9", there))
		got(build(proto, "10.7.0.9", "10.7.0.2", back), build(proto, "100.64.3.9", "10.7.0.1", back))
	}

	// An error about such a packet, and a connection that has nothing to do with it.
	there := ports(5000, 8080, protoUDP)
	quote := func(b []byte) []byte {
		b[26], b[27] = 0, 0 // the quoted checksum is not kept right, nobody looks at it
		return append([]byte{3, 3, 0, 0, 0, 0, 0, 0}, b[:28]...)
	}
	got(build(protoICMP, "10.7.0.9", "10.7.0.2", quote(build(protoUDP, "10.7.0.2", "10.7.0.9", there))),
		build(protoICMP, "100.64.3.9", "10.7.0.1", quote(build(protoUDP, "10.7.0.1", "100.64.3.9", there))))
	other := ports(8080, 5001, protoUDP)
	got(build(protoUDP, "10.7.0.9", "10.7.0.2", other), build(protoUDP, "100.64.3.9", "100.64.3.2", other))

	// Later fragments follow the first one, in both directions.
	fragment := func(src, dst string, offset uint16, body []byte) []byte {
		b := build(protoUDP, src, dst, body)
		binary.BigEndian.PutUint16(b[4:], 99)
		binary.BigEndian.PutUint16(b[6:], offset)
		b[10], b[11] = 0, 0
		binary.BigEndian.PutUint16(b[10:], sum(b[:20], 0))
		return b
	}
	back := ports(8080, 5000, protoUDP)
	got(fragment("10.7.0.9", "10.7.0.2", 0x2000, back), fragment("100.64.3.9", "10.7.0.1", 0x2000, back))
	same := func(b []byte) bool {
		s, d := addrs(b)
		return s == addr("100.64.3.9") && d == addr("10.7.0.1") && sum(b[:20], 0) == 0
	}
	go q.Write([][]byte{append(make([]byte, 16), fragment("10.7.0.9", "10.7.0.2", 5, back)...)}, 16)
	if b := <-host.Inbound; !same(b) {
		t.Fatalf("the second fragment is %x", b)
	}

	// A network that is down has no addresses of ours.
	p.Close()
	host.Outbound <- build(protoUDP, "10.7.0.1", "100.64.3.9", there)
	host.Outbound <- build(protoUDP, "100.64.3.2", "100.64.3.9", there)
	sent(build(protoUDP, "10.7.0.2", "10.7.0.9", there))
	if len(q.queue) != 0 {
		t.Fatal("a packet from an old address was sent")
	}
}
