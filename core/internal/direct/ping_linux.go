package direct

import (
	"net"
	"os"

	"golang.org/x/sys/unix"
)

// ListenPing opens a socket for echo requests, which needs no privileges.
func ListenPing() (net.PacketConn, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, unix.IPPROTO_ICMP)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	f := os.NewFile(uintptr(fd), "ping")
	defer f.Close() // FilePacketConn has its own copy
	mark(fd)
	if err := unix.Bind(fd, &unix.SockaddrInet4{}); err != nil {
		return nil, os.NewSyscallError("bind", err)
	}
	return net.FilePacketConn(f)
}
