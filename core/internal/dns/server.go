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
	nic            = 1
	maxForwards    = 256
	forwardTimeout = 5 * time.Second
)

// Server answers DNS in packets that the host sends to Address.
type Server struct {
	Resolver
	upstream atomic.Pointer[Dial] // for names that are not ours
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
			a := s.Answer(b[:n])
			if s.forwards(a) {
				q := bytes.Clone(b[:n])
				select {
				case s.busy <- struct{}{}:
				default:
					continue // the system asks again
				}
				go func() {
					defer func() { <-s.busy }()
					if a := s.ask("udp", q); a != nil {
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
			go func() {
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
					a := s.Answer(q)
					if s.forwards(a) {
						a = s.ask("tcp", q)
					}
					if a == nil {
						return
					}
					c.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(a))), a...))
				}
			}()
		}
	}()
	return s, nil
}

// Dial connects to a name server over "udp" or "tcp".
type Dial func(ctx context.Context, network string) (net.Conn, error)

// Forward sets who answers queries that are not about our networks. Without it
// they are refused.
func (s *Server) Forward(to Dial) {
	if to == nil {
		s.upstream.Store(nil)
	} else {
		s.upstream.Store(&to)
	}
}

func (s *Server) forwards(answer []byte) bool {
	return s.upstream.Load() != nil && len(answer) > 3 && dnsmessage.RCode(answer[3]&15) == dnsmessage.RCodeRefused
}

// ask passes a query on. It returns nil if there is no answer.
func (s *Server) ask(network string, q []byte) []byte {
	dial := s.upstream.Load()
	if dial == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), forwardTimeout)
	defer cancel()
	c, err := (*dial)(ctx, network)
	if err != nil {
		return nil
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(forwardTimeout))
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
