//go:build !linux && !windows

package direct

import (
	"net"

	"golang.org/x/net/icmp"
)

func mark(int) error { return nil }

// ListenPing opens a socket for echo requests.
func ListenPing() (net.PacketConn, error) { return icmp.ListenPacket("udp4", "0.0.0.0") }
