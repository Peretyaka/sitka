package share

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	gip "gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

var peerAddr = netip.MustParseAddr("10.7.0.2")

// newPeer returns the network stack of a peer, connected to a share.
func newPeer(t *testing.T) *stack.Stack {
	peer, _ := newPeerOf(t)
	return peer
}

func newPeerOf(t *testing.T) (*stack.Stack, *Share) {
	peer := stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{gip.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})
	link := channel.New(queueLen, 1380, "")
	peer.CreateNIC(nic, link)
	peer.AddProtocolAddress(nic, tcpip.ProtocolAddress{Protocol: gip.ProtocolNumber, AddressWithPrefix: netip.PrefixFrom(peerAddr, 32)}, stack.AddressProperties{})
	peer.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nic}})
	s := New(1380, func(b []byte) {
		pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b)})
		link.InjectInbound(gip.ProtocolNumber, pkt)
		pkt.DecRef()
	})
	go func() {
		for pkt := link.ReadContext(t.Context()); pkt != nil; pkt = link.ReadContext(t.Context()) {
			s.Deliver(pkt.ToView().AsSlice())
			pkt.DecRef()
		}
	}()
	t.Cleanup(func() { s.Close(); peer.Close() })
	return peer, s
}

// hostIP returns an address of this host that is not loopback: the stack rightly
// refuses to let peers reach loopback.
func hostIP(t *testing.T) string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			return n.IP.String()
		}
	}
	t.Skip("this host has no network")
	return ""
}

func full(a net.Addr) tcpip.FullAddress {
	ap := netip.MustParseAddrPort(a.String())
	return tcpip.FullAddress{NIC: nic, Addr: ap.Addr(), Port: ap.Port()}
}

func TestTCP(t *testing.T) {
	peer := newPeer(t)
	ln, err := net.Listen("tcp4", hostIP(t)+":0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		c, err := ln.Accept()
		if err == nil {
			io.Copy(c, c)
			c.(*net.TCPConn).CloseWrite()
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	c, err := gonet.DialContextTCP(ctx, peer, full(ln.Addr()), gip.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Repeat([]byte("0123456789abcdef"), 1<<18) // 4 MB
	go func() {
		c.Write(want)
		c.CloseWrite()
	}()
	if got, err := io.ReadAll(c); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}

	ln.Close()
	start := time.Now()
	if _, err := gonet.DialContextTCP(ctx, peer, full(ln.Addr()), gip.ProtocolNumber); err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("a closed port: %v after %v", err, time.Since(start))
	}
}

func TestUDP(t *testing.T) {
	peer := newPeer(t)
	pc, err := net.ListenPacket("udp4", hostIP(t)+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	go func() {
		b := make([]byte, 5000)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			pc.WriteTo(b[:n], from)
		}
	}()
	to := full(pc.LocalAddr())
	c, err := gonet.DialUDP(peer, nil, &to, gip.ProtocolNumber)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	for _, size := range []int{5, 4000} { // the larger one travels in fragments
		msg, b := bytes.Repeat([]byte("x"), size), make([]byte, 5000)
		if _, err := c.Write(msg); err != nil {
			t.Fatal(err)
		}
		if n, err := c.Read(b); err != nil || !bytes.Equal(b[:n], msg) {
			t.Fatalf("got %d bytes, %v", n, err)
		}
	}
}

func TestPing(t *testing.T) {
	replies := make(chan []byte, 1)
	s := New(1380, func(b []byte) { replies <- bytes.Clone(b) })
	defer s.Close()
	ping := func(to [4]byte) {
		body, _ := (&icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: 77, Seq: 3, Data: []byte("hi")}}).Marshal(nil)
		b := make([]byte, 20+len(body))
		header.IPv4(b).Encode(&header.IPv4Fields{
			TotalLength: uint16(len(b)), TTL: 64, Protocol: 1, SrcAddr: peerAddr, DstAddr: netip.AddrFrom4(to),
		})
		copy(b[20:], body)
		s.Deliver(b)
	}
	ping(netip.MustParseAddr(hostIP(t)).As4())
	select {
	case b := <-replies:
		m, err := icmp.ParseMessage(1, b[20:])
		if err != nil || m.Type != ipv4.ICMPTypeEchoReply {
			t.Fatalf("got %+v, %v", m, err)
		}
		if e := m.Body.(*icmp.Echo); e.ID != 77 || e.Seq != 3 || string(e.Data) != "hi" || !header.IPv4(b).IsChecksumValid() || header.IPv4(b).DestinationAddress() != peerAddr {
			t.Fatalf("got %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no reply")
	}
}
