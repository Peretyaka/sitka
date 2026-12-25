package dns

import (
	"context"
	"encoding/binary"
	"io"
	"net/netip"
	"time"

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
var Address = netip.MustParseAddr("100.127.255.53")

const nic = 1

// Server answers DNS in packets that the host sends to Address.
type Server struct {
	Resolver
	cancel context.CancelFunc
	stack  *stack.Stack
	link   *channel.Endpoint
}

// NewServer starts a server. reply sends an IPv4 packet to the host; it must not
// keep the slice.
func NewServer(mtu int, reply func([]byte)) (*Server, error) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{cancel: cancel, link: channel.New(256, uint32(mtu), ""), stack: stack.New(stack.Options{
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
			if a := s.Answer(b[:n]); a != nil {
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
