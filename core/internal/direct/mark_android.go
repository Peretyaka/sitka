package direct

import (
	"errors"
	"sync/atomic"
)

var protect atomic.Pointer[func(fd int) bool]

// Protect sets how the system is asked to keep a socket out of the VPN.
func Protect(f func(fd int) bool) { protect.Store(&f) }

func mark(fd int) error {
	if f := protect.Load(); f != nil && !(*f)(fd) {
		return errors.New("the system did not let a socket out of the VPN")
	}
	return nil
}
