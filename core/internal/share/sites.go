package share

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"

	"sitka/internal/direct"
	"sitka/internal/dns"
	"sitka/internal/inet"
)

// Sites lets peers reach domains through this node. They ask our name server, the
// first address of Range, and it gives them another one from there. Connections to
// that address go to the site, which this node finds by name.
type Sites struct {
	Range   netip.Prefix
	Domains []string // with everything below them
	// Private subnets where sites may be. Elsewhere a name that points into the
	// network of this node, by mistake or on purpose, leads nowhere.
	Private []netip.Prefix
}

const lookupTimeout = 3 * time.Second // less than clients wait, see dns.Server

type sites struct {
	mu     sync.Mutex
	config Sites
	byName map[string]*standIn
	byAddr map[netip.Addr]*standIn
	clock  uint64
}

type standIn struct {
	name string
	addr netip.Addr
	used uint64
}

// SetSites replaces the domains. Addresses given before stay.
func (s *Share) SetSites(c Sites) {
	t := &s.sites
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.config.Range != c.Range || t.byName == nil {
		t.byName, t.byAddr = map[string]*standIn{}, map[netip.Addr]*standIn{}
	}
	t.config = c
}

func (c Sites) covers(name string) bool {
	return slices.ContainsFunc(c.Domains, func(d string) bool { return dns.Within(name, d) })
}

func (t *sites) get() Sites {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.config
}

// server is the address of our name server.
func (c Sites) server() netip.Addr { return c.Range.Masked().Addr().Next() }

// give returns the address that stands for a name. The same name mostly gets the
// same one, also after a restart.
func (t *sites) give(name string) netip.Addr {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clock++
	if e := t.byName[name]; e != nil {
		e.used = t.clock
		return e.addr
	}
	const reserved = 2 // the range itself and the name server
	size := uint32(1)<<(32-t.config.Range.Bits()) - reserved - 1
	h := fnv.New32a()
	h.Write([]byte(name))
	first := t.config.Range.Masked().Addr().As4()
	at := func(i uint32) netip.Addr {
		n := uint32(first[2])<<8 | uint32(first[3])
		n += reserved + (h.Sum32()+i)%size
		return netip.AddrFrom4([4]byte{first[0], first[1], byte(n >> 8), byte(n)})
	}
	addr := at(0)
	if uint32(len(t.byAddr)) >= size { // take the one that was not needed for longest
		var oldest *standIn
		for _, e := range t.byAddr {
			if oldest == nil || e.used < oldest.used {
				oldest = e
			}
		}
		delete(t.byName, oldest.name)
		delete(t.byAddr, oldest.addr)
		addr = oldest.addr
	}
	for i := uint32(1); t.byAddr[addr] != nil; i++ {
		addr = at(i)
	}
	e := &standIn{name, addr, t.clock}
	t.byName[name], t.byAddr[addr] = e, e
	return addr
}

// name returns what an address stands for, if that is still allowed.
func (t *sites) name(a netip.Addr) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.byAddr[a]
	if e == nil || !t.config.covers(e.name) {
		return "", fmt.Errorf("%s does not stand for any site", a)
	}
	t.clock++
	e.used = t.clock
	return e.name, nil
}

func dialNameserver(ctx context.Context, network string) (net.Conn, error) {
	a, err := nameserver()
	if err != nil {
		return nil, err
	}
	return direct.DialContext(ctx, network, a.String())
}

// lookup finds a site as this host does. A variable for tests.
var lookup = func(ctx context.Context, name string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	r := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialNameserver(ctx, network)
	}}
	return r.LookupNetIP(ctx, "ip4", name+".")
}

// targets returns where connections to an address may go, best first.
func (s *Share) targets(ctx context.Context, a netip.AddrPort) ([]netip.AddrPort, error) {
	c := s.sites.get()
	if !c.Range.IsValid() || !c.Range.Contains(a.Addr()) {
		to, err := target(a)
		return []netip.AddrPort{to}, err
	}
	name, err := s.sites.name(a.Addr())
	if err != nil {
		return nil, err
	}
	found, err := lookup(ctx, name)
	if err != nil {
		return nil, err
	}
	var out []netip.AddrPort
	for _, ip := range found {
		ip = ip.Unmap()
		if inet.Public(ip) && !near(ip) || slices.ContainsFunc(c.Private, func(p netip.Prefix) bool { return p.Contains(ip) }) {
			out = append(out, netip.AddrPortFrom(ip, a.Port()))
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s is at %v, which this device does not share", name, found)
	}
	return out, nil
}

// dial connects to what an address of a peer's connection stands for.
func (s *Share) dial(network string, a netip.AddrPort) (net.Conn, error) {
	list, err := s.targets(s.ctx, a)
	if err != nil {
		return nil, err
	}
	for _, to := range list {
		c, e := direct.DialContext(s.ctx, network, to.String())
		if e == nil {
			return c, nil
		}
		err = errors.Join(err, e)
	}
	return nil, err
}

// names reports whether a connection is for our name server.
func (s *Share) names(a netip.AddrPort) bool {
	c := s.sites.get()
	return c.Range.IsValid() && a == netip.AddrPortFrom(c.server(), 53)
}

// answer handles a query of a peer about a site.
func (s *Share) answer(network string, q []byte) []byte {
	question, ok := dns.Question(q)
	if !ok {
		return nil
	}
	name := strings.TrimSuffix(strings.ToLower(question.Name.String()), ".")
	if !s.sites.get().covers(name) {
		return dns.Respond(q, dnsmessage.RCodeRefused, netip.Addr{})
	}
	const svcb, https = 64, 65
	switch question.Type {
	case dnsmessage.TypeA:
		_, err := lookup(s.ctx, name)
		if e := (*net.DNSError)(nil); errors.As(err, &e) && e.IsNotFound {
			// Other kinds of records may exist, so do not deny the name itself.
			return dns.Respond(q, dnsmessage.RCodeSuccess, netip.Addr{})
		}
		if err != nil {
			slog.Debug("share", "site", name, "err", err)
			return dns.Respond(q, dnsmessage.RCodeServerFailure, netip.Addr{})
		}
		return dns.Respond(q, dnsmessage.RCodeSuccess, s.sites.give(name))
	case dnsmessage.TypeAAAA, dnsmessage.TypeALL, svcb, https:
		// They hold addresses, with which a program would go past this node.
		return dns.Respond(q, dnsmessage.RCodeSuccess, netip.Addr{})
	}
	ctx, cancel := context.WithTimeout(s.ctx, lookupTimeout)
	defer cancel()
	return dns.Exchange(ctx, dialNameserver, network, q)
}

// serveNames answers queries that come from one port of a peer.
func (s *Share) serveNames(c net.Conn) {
	defer c.Close()
	defer context.AfterFunc(s.ctx, func() { c.Close() })()
	b := make([]byte, 4096)
	for {
		c.SetReadDeadline(time.Now().Add(10 * time.Second))
		n, err := c.Read(b)
		if err != nil {
			return
		}
		if a := s.answer("udp", b[:n]); a != nil {
			c.Write(a)
		}
	}
}
