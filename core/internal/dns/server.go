package dns

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"sync/atomic"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"gvisor.dev/gvisor/pkg/buffer"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	"gvisor.dev/gvisor/pkg/tcpip/header"
	"gvisor.dev/gvisor/pkg/tcpip/link/channel"
	"gvisor.dev/gvisor/pkg/tcpip/network/ipv4"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
	"gvisor.dev/gvisor/pkg/tcpip/transport/tcp"
	"gvisor.dev/gvisor/pkg/tcpip/transport/udp"
)

// Address is where the host finds the server. It exists only behind the VPN
// interface, so no port is opened on the host itself.
var Address = netip.MustParseAddr("198.19.127.53")

const (
	nic             = 1
	maxForwards     = 256
	forwardTimeout  = 5 * time.Second
	forwardRetry    = time.Second
	forwardAttempts = 3
	// Programs often wait for 5 seconds. They should hear that a site is out of reach.
	siteTimeout = 4 * time.Second
)

// Server answers DNS in packets that the host sends to Address.
type Server struct {
	Resolver
	upstream atomic.Pointer[[]Dial] // for names that are not ours
	sites    atomic.Pointer[[]Site]
	busy     chan struct{}
	cancel   context.CancelFunc
	stack    *stack.Stack
	link     *channel.Endpoint
}

// NewServer starts a server. reply sends an IPv4 packet to the host; it must not
// keep the slice.
func NewServer(mtu int, reply func([]byte)) (*Server, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{cancel: cancel, busy: make(chan struct{}, maxForwards), link: channel.New(256, uint32(mtu), ""), stack: stack.New(stack.Options{
		NetworkProtocols:   []stack.NetworkProtocolFactory{ipv4.NewProtocol},
		TransportProtocols: []stack.TransportProtocolFactory{tcp.NewProtocol, udp.NewProtocol},
	})}
	s.stack.CreateNIC(nic, s.link)
	s.stack.AddProtocolAddress(nic, tcpip.ProtocolAddress{Protocol: ipv4.ProtocolNumber, AddressWithPrefix: netip.PrefixFrom(Address, 32)}, stack.AddressProperties{})
	s.stack.SetRouteTable([]tcpip.Route{{Destination: header.IPv4EmptySubnet, NIC: nic}})
	local := tcpip.FullAddress{NIC: nic, Addr: Address, Port: 53}
	pc, err := gonet.DialUDP(s.stack, &local, nil, ipv4.ProtocolNumber)
	if err != nil {
		cancel()
		return nil, err
	}
	ln, err := gonet.ListenTCP(s.stack, local, ipv4.ProtocolNumber)
	if err != nil {
		cancel()
		return nil, err
	}
	go func() {
		for pkt := s.link.ReadContext(ctx); pkt != nil; pkt = s.link.ReadContext(ctx) {
			v := pkt.ToView()
			reply(v.AsSlice())
			v.Release()
			pkt.DecRef()
		}
	}()
	go func() {
		b := make([]byte, 4096)
		for {
			n, from, err := pc.ReadFrom(b)
			if err != nil {
				return
			}
			a, later := s.handle("udp", bytes.Clone(b[:n]))
			if later != nil {
				select {
				case s.busy <- struct{}{}:
				default:
					continue // the system asks again
				}
				go func() {
					defer func() { <-s.busy }()
					if a := later(); a != nil {
						pc.WriteTo(a, from)
					}
				}()
			} else if a != nil {
				pc.WriteTo(a, from)
			}
		}
	}()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go ServeTCP(c, func(q []byte) []byte {
				a, later := s.handle("tcp", q)
				if later != nil {
					a = later()
				}
				return a
			})
		}
	}()
	return s, nil
}

// ServeTCP answers queries that come over a connection until it is idle or an answer
// is nil, and closes it.
func ServeTCP(c net.Conn, answer func(query []byte) []byte) {
	defer c.Close()
	for {
		c.SetDeadline(time.Now().Add(10 * time.Second))
		var size [2]byte
		if _, err := io.ReadFull(c, size[:]); err != nil {
			return
		}
		q := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		a := answer(q)
		if a == nil {
			return
		}
		c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
	}
}

// Dial connects to a name server over "udp" or "tcp".
type Dial func(ctx context.Context, network string) (net.Conn, error)

// Forward sets who answers queries that are not about our networks, the preferred
// server first. Without any they are refused.
func (s *Server) Forward(to ...Dial) { s.upstream.Store(&to) }

func (s *Server) forwards(answer []byte) bool {
	u := s.upstream.Load()
	return u != nil && len(*u) > 0 && len(answer) > 3 && dnsmessage.RCode(answer[3]&15) == dnsmessage.RCodeRefused
}

func (s *Server) ask(network string, q []byte) []byte {
	return ask(*s.upstream.Load(), network, q, forwardTimeout)
}

// ask passes a query on. It returns nil if there is no answer. Packets get lost and
// servers may be silent, so every forwardRetry it also asks the next server.
func ask(servers []Dial, network string, q []byte, timeout time.Duration) []byte {
	if len(servers) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	attempts := max(len(servers), forwardAttempts)
	answers := make(chan []byte, attempts)
	next := time.NewTicker(forwardRetry)
	defer next.Stop()
	for sent, failed := 0, 0; ; {
		if sent < attempts {
			dial := servers[sent%len(servers)]
			go func() { answers <- Exchange(ctx, dial, network, q) }()
			sent++
		}
		select {
		case a := <-answers:
			if failed++; a != nil || failed == attempts {
				return a
			}
		case <-next.C:
		case <-ctx.Done():
			return nil
		}
	}
}

// Exchange asks one server. It returns nil if there is no answer.
func Exchange(ctx context.Context, dial Dial, network string, q []byte) []byte {
	c, err := dial(ctx, network)
	if err != nil {
		return nil
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })() // another server was faster
	if network == "tcp" {
		if _, err := c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(q))), q...)); err != nil {
			return nil
		}
		var size [2]byte
		if _, err := io.ReadFull(c, size[:]); err != nil {
			return nil
		}
		a := make([]byte, binary.BigEndian.Uint16(size[:]))
		if _, err := io.ReadFull(c, a); err != nil {
			return nil
		}
		return a
	}
	if _, err := c.Write(q); err != nil {
		return nil
	}
	a := make([]byte, 65535)
	for {
		n, err := c.Read(a)
		if err != nil {
			return nil
		}
		if n > 2 && a[0] == q[0] && a[1] == q[1] {
			return a[:n]
		}
	}
}

// Deliver handles a packet from the host. It copies the packet.
func (s *Server) Deliver(b []byte) {
	pkt := stack.NewPacketBuffer(stack.PacketBufferOptions{Payload: buffer.MakeWithData(b)})
	s.link.InjectInbound(header.IPv4ProtocolNumber, pkt)
	pkt.DecRef()
}

func (s *Server) Close() {
	s.cancel()
	s.stack.Close()
}
