// Package share gives peers access to a subnet next to this node, or to the
// internet through it.
//
// Connections are terminated in a userspace network stack and opened again from
// this host. That needs no forwarding, firewall or NAT rules in the operating
// system, and hosts in the subnet need no route back.
package share

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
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
	"gvisor.dev/gvisor/pkg/waiter"

	"sitka/internal/direct"
	"sitka/internal/inet"
)

const (
	nic         = 1
	queueLen    = 1024
	maxPending  = 1024 // TCP connections being opened
	maxUDP      = 4096
	maxPings    = 64
	udpIdle     = 2 * time.Minute
	pingTimeout = 5 * time.Second
)

// Share is safe for concurrent use.
type Share struct {
	ctx    context.Context
	cancel context.CancelFunc
	stack  *stack.Stack
	link   *channel.Endpoint
	reply  func([]byte)
	udp    chan struct{} // limits of simultaneous work
	pings  chan struct{}
}

// New starts a share. reply sends an IPv4 packet back to a peer; it must not keep
// the slice.
func New(mtu int, reply func([]byte)) *Share {
	s := &Share{
		stack: stack.New(stack.Options{
			NetworkProtocols:   []stack.NetworkProtocolFactory{gip.NewProtocol},
			TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
		}),
		link: channel.New(queueLen, uint32(mtu), ""), reply: reply,
		udp: make(chan struct{}, maxUDP), pings: make(chan struct{}, maxPings),
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	sack := tcpip.TCPSACKEnabled(true)
	s.stack.SetTransportProtocolOption(tcp.ProtocolNumber, &sack)
	s.stack.CreateNIC(nic, s.link)
	// Accept packets for any address and answer from it.
	s.stack.SetPromiscuousMode(nic, true)
	s.stack.SetSpoofing(nic, true)
	s.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nic}})
	s.stack.SetTransportProtocolHandler(tcp.ProtocolNumber, tcp.NewForwarder(s.stack, 0, maxPending, s.tcp).HandlePacket)
	s.stack.SetTransportProtocolHandler(udp.ProtocolNumber, udp.NewForwarder(s.stack, s.openUDP).HandlePacket)
	go func() {
		for {
			pkt := s.link.ReadContext(s.ctx)
			if pkt == nil {
				return
			}
			v := pkt.ToView()
			reply(v.AsSlice())
			v.Release()
			pkt.DecRef()
		}
	}()
	return s
}

func (s *Share) Close() {
	s.cancel()
	s.stack.Close()
}

// Deliver handles a valid IPv4 packet from a peer. It copies the packet.
func (s *Share) Deliver(b []byte) {
	if b[9] == byte(header.ICMPv4ProtocolNumber) {
		s.ping(b)
		return
	}
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b)})
	s.link.InjectInbound(header.IPv4ProtocolNumber, pkt)
	pkt.DecRef()
}

// target decides where a connection to a really goes. The caller lets through only
// shared subnets, which are private, and the internet.
func target(a netip.AddrPort) (netip.AddrPort, error) {
	if a.Addr() == inet.ExitDNS {
		if a.Port() != 53 {
			return a, errors.New("only names are served")
		}
		return nameserver()
	}
	if inet.Public(a.Addr()) && near(a.Addr()) {
		return a, fmt.Errorf("%s is next to this device, not on the internet", a.Addr())
	}
	return a, nil
}

var interfaceAddrs = net.InterfaceAddrs

// near reports addresses of this host and of networks it is connected to. Its
// firewall would not stop connections that it makes to itself.
func near(a netip.Addr) bool {
	list, err := interfaceAddrs()
	return err != nil || slices.ContainsFunc(list, func(n net.Addr) bool {
		p, err := netip.ParsePrefix(n.String())
		return err == nil && p.Contains(a)
	})
}

// nameserver is what this host uses to look up names.
func nameserver() (netip.AddrPort, error) {
	b, err := os.ReadFile("/etc/resolv.conf")
	for line := range strings.Lines(string(b)) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil && a.Is4() {
				return netip.AddrPortFrom(a, 53), nil
			}
		}
	}
	return netip.AddrPort{}, errors.Join(errors.New("this host has no IPv4 name server"), err)
}

func (s *Share) tcp(r *tcp.ForwarderRequest) {
	to, err := target(r.ID().Local)
	var out net.Conn
	if err == nil {
		out, err = direct.DialContext(s.ctx, "tcp4", to.String())
	}
	if err != nil {
		slog.Debug("share", "err", err)
		r.Complete(true) // the peer sees a refused connection
		return
	}
	defer out.Close()
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	r.Complete(terr != nil)
	if terr != nil {
		return
	}
	ep.SocketOptions().SetKeepAlive(true) // notices peers that disappeared
	in := gonet.NewTCPConn(&wq, ep)
	defer in.Close()
	defer context.AfterFunc(s.ctx, func() { in.Close(); out.Close() })()
	var wg sync.WaitGroup
	wg.Go(func() { io.Copy(out, in); out.(*net.TCPConn).CloseWrite() })
	wg.Go(func() { io.Copy(in, out); in.CloseWrite() })
	wg.Wait()
}

func (s *Share) openUDP(r *udp.ForwarderRequest) bool {
	select {
	case s.udp <- struct{}{}:
	default:
		return true // too many: drop
	}
	var wq waiter.Queue
	ep, terr := r.CreateEndpoint(&wq)
	if terr != nil {
		<-s.udp
		return true
	}
	in := gonet.NewUDPConn(&wq, ep)
	go func() {
		defer func() { <-s.udp }()
		defer in.Close()
		to, err := target(r.ID().Local)
		if err != nil {
			return
		}
		out, err := direct.DialContext(s.ctx, "udp4", to.String())
		if err != nil {
			return
		}
		defer out.Close()
		defer context.AfterFunc(s.ctx, func() { in.Close(); out.Close() })()
		// Traffic in either direction keeps both alive.
		idle := time.AfterFunc(udpIdle, func() { in.Close(); out.Close() })
		defer idle.Stop()
		pipe := func(dst, src net.Conn) {
			defer func() { in.Close(); out.Close() }()
			b := make([]byte, 65535)
			for {
				n, err := src.Read(b)
				if err != nil {
					return
				}
				idle.Reset(udpIdle)
				dst.Write(b[:n])
			}
		}
		var wg sync.WaitGroup
		wg.Go(func() { pipe(out, in) })
		wg.Go(func() { pipe(in, out) })
		wg.Wait()
	}()
	return true
}

// ping repeats an echo request from this host, so that ping shows whether the
// real target answers.
func (s *Share) ping(b []byte) {
	ihl := int(b[0]&15) * 4
	m, err := icmp.ParseMessage(1, b[ihl:])
	if err != nil || m.Type != ipv4.ICMPTypeEcho || binary.BigEndian.Uint16(b[6:])&0x3fff != 0 {
		return
	}
	select {
	case s.pings <- struct{}{}:
	default:
		return
	}
	src, dst := [4]byte(b[12:16]), [4]byte(b[16:20])
	if a := netip.AddrFrom4(dst); a == inet.ExitDNS || inet.Public(a) && near(a) {
		<-s.pings
		return
	}
	echo := m.Body.(*icmp.Echo) // ParseMessage copies the data
	go func() {
		defer func() { <-s.pings }()
		c, err := direct.ListenPing()
		if err != nil {
			slog.Debug("share", "err", err)
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(pingTimeout))
		out, _ := m.Marshal(nil)
		if _, err := c.WriteTo(out, &net.UDPAddr{IP: dst[:]}); err != nil {
			return
		}
		buf := make([]byte, 2048)
		for {
			n, _, err := c.ReadFrom(buf)
			if err != nil {
				return
			}
			r, err := icmp.ParseMessage(1, buf[:n])
			if err != nil || r.Type != ipv4.ICMPTypeEchoReply {
				continue
			}
			body, _ := (&icmp.Message{Type: ipv4.ICMPTypeEchoReply, Body: &icmp.Echo{ID: echo.ID, Seq: echo.Seq, Data: r.Body.(*icmp.Echo).Data}}).Marshal(nil)
			p := make([]byte, header.IPv4MinimumSize+len(body))
			h := header.IPv4(p)
			h.Encode(&header.IPv4Fields{
				TotalLength: uint16(len(p)), TTL: 64, Protocol: uint8(header.ICMPv4ProtocolNumber),
				SrcAddr: netip.AddrFrom4(dst), DstAddr: netip.AddrFrom4(src),
			})
			h.SetChecksum(^h.CalculateChecksum())
			copy(p[header.IPv4MinimumSize:], body)
			s.reply(p)
			return
		}
	}()
}
