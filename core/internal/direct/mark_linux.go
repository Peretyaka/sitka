//go:build !android

package direct

import "golang.org/x/sys/unix"

// Mark tells the routing rules of the daemon to leave a socket alone.
const Mark = 0x51000000

func mark(fd int) error { return unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_MARK, Mark) }
