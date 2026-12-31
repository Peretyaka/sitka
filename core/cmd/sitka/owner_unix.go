//go:build !windows

package main

import (
	"os"
	"syscall"
)

func sameOwner(f *os.File, path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return nil // a new file
	}
	s := fi.Sys().(*syscall.Stat_t)
	if int(s.Uid) == os.Geteuid() && int(s.Gid) == os.Getegid() {
		return nil
	}
	return f.Chown(int(s.Uid), int(s.Gid))
}
