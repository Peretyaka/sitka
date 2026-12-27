package direct

import (
	"encoding/binary"
	"errors"
	"net"
)

// Exit nodes are not supported on Windows yet, so there is no tunnel to avoid.
func mark(int) error { return nil }

// ListenPing opens a socket for echo requests. Windows has only raw ones, which
// need an administrator and see every ICMP packet of the host.
func ListenPing() (net.PacketConn, error) {
	c, err := net.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return nil, err
	}
	return &pingConn{PacketConn: c}, nil
}

// pingConn passes on only answers to its last request, like a ping socket elsewhere.
type pingConn struct {
	net.PacketConn
	to   net.IP
	echo uint32 // identifier and sequence number
}

func (c *pingConn) WriteTo(b []byte, to net.Addr) (int, error) {
	a, ok := to.(*net.UDPAddr)
	if !ok || len(b) < 8 {
		return 0, errors.New("not an echo request")
	}
	c.to, c.echo = a.IP, binary.BigEndian.Uint32(b[4:])
	return c.PacketConn.WriteTo(b, &net.IPAddr{IP: a.IP})
}

func (c *pingConn) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, from, err := c.PacketConn.ReadFrom(b)
		if err != nil {
			return n, from, err
		}
		if a, ok := from.(*net.IPAddr); ok && a.IP.Equal(c.to) && n >= 8 && b[0] == 0 && binary.BigEndian.Uint32(b[4:]) == c.echo {
			return n, from, nil
		}
	}
}
