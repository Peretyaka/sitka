//go:build !windows

package main

import "context"

// Elsewhere the service manager runs an ordinary program.
func asService() bool { return false }

func runService(ctx context.Context) error { return run(ctx) }
