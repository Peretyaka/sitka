//go:build android

// Package mobile is the core as a phone app sees it, for gomobile.
package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/netip"
	"strings"

	"sitka/internal/daemon"
	"sitka/internal/direct"
)

// Host is the part of the app that talks to the system.
type Host interface {
	// Establish replaces the VPN interface as the configuration in JSON tells and
	// returns its file descriptor, or -1 if there must be none.
	Establish(config string) (int, error)
	// Protect keeps a socket out of the VPN.
	Protect(fd int) bool
}

// Core owns accounts, keys and tunnels.
type Core struct {
	d     *daemon.Daemon
	calls map[string]func(context.Context, daemon.Request) (any, error)
}

// Open starts the core with its state in dir. device is the name for others.
// insecure permits servers without TLS and exists for tests.
func Open(dir, device, nameservers string, insecure bool, host Host) (*Core, error) {
	direct.Protect(host.Protect)
	direct.SetNameservers(parse(nameservers))
	d, err := daemon.OpenVPN(dir, device, insecure, func(v daemon.VPN) (int, error) {
		config, err := json.Marshal(v)
		if err != nil {
			return -1, err
		}
		return host.Establish(string(config))
	})
	if err != nil {
		return nil, err
	}
	return &Core{d, d.Calls()}, nil
}

// Call performs a request of the local API, the same as the desktop app uses.
func (c *Core) Call(name, request string) (string, error) {
	f := c.calls[name]
	if f == nil {
		return "", errors.New("unknown call " + name)
	}
	var in daemon.Request
	if err := json.Unmarshal([]byte(request), &in); err != nil {
		return "", err
	}
	out, err := f(context.Background(), in)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// SetNameservers takes addresses separated by spaces whenever the phone changes
// its network.
func (c *Core) SetNameservers(list string) { c.d.SetNameservers(parse(list)) }

// Disconnect takes all networks down, after the system has taken the VPN away.
func (c *Core) Disconnect() {
	for _, s := range c.d.Status() {
		if err := c.d.Down(s.ID, s.Email); err != nil {
			slog.Error("disconnect", "network", s.Network, "err", err)
		}
	}
}

func (c *Core) Close() error { return c.d.Close() }

func parse(list string) (out []netip.AddrPort) {
	for s := range strings.FieldsSeq(list) {
		a, err := netip.ParseAddr(s)
		if err != nil {
			slog.Warn("name server", "err", err)
			continue
		}
		out = append(out, netip.AddrPortFrom(a, 53))
	}
	return out
}
