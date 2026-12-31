//go:build !linux

package main

import "sitka/internal/daemon"

// Browsers use the certificates of the system.
func syncBrowsers([]daemon.Authority) error { return nil }
