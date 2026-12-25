// Package direct opens connections that never go through an exit node. Sitka's
// own traffic must use them, or the tunnel would run through itself.
package direct

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

const (
	dialTimeout   = 10 * time.Second
	lookupTimeout = 4 * time.Second
)

func control(_, _ string, c syscall.RawConn) error {
	// Without the privilege there is no tunnel to avoid, so errors do not matter.
	return c.Control(func(fd uintptr) { mark(int(fd)) })
}

func dialer() *net.Dialer {
	return &net.Dialer{Timeout: dialTimeout, Control: control, Resolver: resolver}
}

var resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
	return (&net.Dialer{Control: control}).DialContext(ctx, network, address)
}}

// ListenConfig opens direct listening sockets.
func ListenConfig() *net.ListenConfig { return &net.ListenConfig{Control: control} }

// While an exit node is in use, name lookups go through it. If it is gone, its
// server could not be found again, so remember where servers were.
var (
	mu      sync.Mutex
	known   = map[string]netip.Addr{}
	learned func(map[string]netip.Addr)
)

// Remember sets the addresses known from before and who to tell about new ones.
func Remember(addresses map[string]netip.Addr, changed func(map[string]netip.Addr)) {
	mu.Lock()
	defer mu.Unlock()
	known, learned = map[string]netip.Addr{}, changed
	for h, a := range addresses {
		known[h] = a
	}
}

func learn(host string, a netip.Addr) {
	mu.Lock()
	defer mu.Unlock()
	if a = a.Unmap(); known[host] == a {
		return
	}
	known[host] = a
	if learned != nil {
		c := map[string]netip.Addr{}
		for h, a := range known {
			c[h] = a
		}
		learned(c)
	}
}

func recall(host string) (netip.Addr, bool) {
	mu.Lock()
	defer mu.Unlock()
	a, ok := known[host]
	return a, ok
}

// DialContext connects to host:port.
func DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return dialer().DialContext(ctx, network, address)
	}
	short, cancel := context.WithTimeout(ctx, lookupTimeout)
	_, err = resolver.LookupNetIP(short, "ip", host)
	cancel()
	if err != nil {
		if a, ok := recall(host); ok {
			return dialer().DialContext(ctx, network, net.JoinHostPort(a.String(), port))
		}
		return nil, err
	}
	c, err := dialer().DialContext(ctx, network, address)
	if err == nil {
		if a, e := netip.ParseAddrPort(c.RemoteAddr().String()); e == nil {
			learn(host, a.Addr())
		}
	}
	return c, err
}

// Resolve finds the address of a host. network is "ip4", "ip6" or "ip".
func Resolve(network, host string) (netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return a, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
	defer cancel()
	found, err := resolver.LookupNetIP(ctx, network, host)
	if err == nil && len(found) > 0 {
		return found[0].Unmap(), nil
	}
	if a, ok := recall(host); ok && (network == "ip" || a.Is4() == (network == "ip4")) {
		return a, nil
	}
	return netip.Addr{}, err
}
