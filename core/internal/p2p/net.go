package p2p

import (
	"context"
	"net"
	"net/netip"
	"strconv"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"

	"sitka/internal/direct"
)

// directNet makes ICE open its sockets outside of any exit node.
type directNet struct{ *stdnet.Net }

func newNet() (transport.Net, error) {
	n, err := stdnet.NewNet()
	return directNet{n}, err
}

func (directNet) ListenPacket(network, address string) (net.PacketConn, error) {
	return direct.ListenConfig().ListenPacket(context.Background(), network, address)
}

func (n directNet) ListenUDP(network string, local *net.UDPAddr) (transport.UDPConn, error) {
	address := ":0"
	if local != nil {
		address = local.String()
	}
	c, err := n.ListenPacket(network, address)
	if err != nil {
		return nil, err
	}
	return c.(*net.UDPConn), nil
}

func (directNet) Dial(network, address string) (net.Conn, error) {
	return direct.DialContext(context.Background(), network, address)
}

func (n directNet) DialUDP(network string, _, remote *net.UDPAddr) (transport.UDPConn, error) {
	c, err := n.Dial(network, remote.String())
	if err != nil {
		return nil, err
	}
	return c.(*net.UDPConn), nil
}

func (n directNet) DialTCP(network string, _, remote *net.TCPAddr) (transport.TCPConn, error) {
	c, err := n.Dial(network, remote.String())
	if err != nil {
		return nil, err
	}
	return c.(*net.TCPConn), nil
}

func resolve(network, address string) (a netip.AddrPort, err error) {
	host, service, err := net.SplitHostPort(address)
	if err != nil {
		return a, err
	}
	port, err := strconv.ParseUint(service, 10, 16)
	if err != nil {
		return a, err
	}
	kind := "ip"
	if last := network[len(network)-1]; last == '4' || last == '6' {
		kind += string(last)
	}
	ip, err := direct.Resolve(kind, host)
	return netip.AddrPortFrom(ip, uint16(port)), err
}

func (directNet) ResolveUDPAddr(network, address string) (*net.UDPAddr, error) {
	a, err := resolve(network, address)
	if err != nil {
		return nil, err
	}
	return net.UDPAddrFromAddrPort(a), nil
}

func (directNet) ResolveTCPAddr(network, address string) (*net.TCPAddr, error) {
	a, err := resolve(network, address)
	if err != nil {
		return nil, err
	}
	return net.TCPAddrFromAddrPort(a), nil
}
