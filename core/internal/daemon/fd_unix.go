//go:build !windows

package daemon

import (
	"os"
	"syscall"
)

// openFD makes reads end when the file is closed.
func openFD(fd int) (*os.File, error) {
	if err := syscall.SetNonblock(fd, true); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), "vpn"), nil
}
