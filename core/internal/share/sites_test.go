package share

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"gvisor.dev/gvisor/pkg/tcpip"
	"gvisor.dev/gvisor/pkg/tcpip/adapters/gonet"
	gip "gvisor.dev/gvisor/pkg/tcpip/network/ipv4"

	"sitka/internal/dns"
)

func TestSites(t *testing.T) {
	host := netip.MustParseAddr(hostIP(t))
	hosts := map[string]netip.Addr{
		"git.example.com.": host, "inner.example.com.": netip.MustParseAddr("192.168.77.1"),
		"self.example.com.": netip.MustParseAddr("127.0.0.1"), "crm.example.com.": netip.MustParseAddr("198.51.100.1"),
	}
	real := lookup
	defer func() { lookup = real }()
	lookup = func(_ context.Context, name string) ([]netip.Addr, error) {
		if a, ok := hosts[name+"."]; ok {
			return []netip.Addr{a}, nil
		}
		return nil, &net.DNSError{IsNotFound: true}
	}
	peer, s := newPeerOf(t)
	config := Sites{Range: netip.MustParsePrefix("198.19.128.0/22"), Domains: []string{"example.com"}, Private: []netip.Prefix{netip.PrefixFrom(host, 32)}}
	s.SetSites(config)

	ask := func(network, name string, kind dnsmessage.Type) (dnsmessage.RCode, netip.Addr) {
		t.Helper()
		q, err := (&dnsmessage.Message{Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}).Pack()
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		b := dns.Exchange(ctx, func(ctx context.Context, network string) (net.Conn, error) {
			server := tcpip.FullAddress{NIC: nic, Addr: config.server(), Port: 53}
			if network == "tcp" {
				return gonet.DialContextTCP(ctx, peer, server, gip.ProtocolNumber)
			}
			return gonet.DialUDP(peer, nil, &server, gip.ProtocolNumber)
		}, network, q)
		var m dnsmessage.Message
		if err := m.Unpack(b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(m.Answers) == 0 {
			return m.RCode, netip.Addr{}
		}
		return m.RCode, netip.AddrFrom4(m.Answers[0].Body.(*dnsmessage.AResource).A)
	}
	_, git := ask("udp", "git.example.com.", dnsmessage.TypeA)
	if !config.Range.Contains(git) || git == config.server() {
		t.Fatalf("the site is at %s", git)
	}
	if _, again := ask("tcp", "GIT.example.com.", dnsmessage.TypeA); again != git {
		t.Errorf("the site moved to %s", again)
	}
	for _, c := range []struct {
		name string
		kind dnsmessage.Type
		code dnsmessage.RCode
	}{
		{"none.example.com.", dnsmessage.TypeA, dnsmessage.RCodeSuccess},
		{"git.example.com.", dnsmessage.TypeAAAA, dnsmessage.RCodeSuccess},
		{"example.org.", dnsmessage.TypeA, dnsmessage.RCodeRefused},
	} {
		if code, a := ask("udp", c.name, c.kind); code != c.code || a.IsValid() {
			t.Errorf("%s: %v %s", c.name, code, a)
		}
	}

	ln, err := net.Listen("tcp4", host.String()+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			io.WriteString(c, "hello")
			c.Close()
		}
	}()
	port := netip.MustParseAddrPort(ln.Addr().String()).Port()
	open := func(a netip.Addr) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		c, err := gonet.DialContextTCP(ctx, peer, tcpip.FullAddress{NIC: nic, Addr: a, Port: port}, gip.ProtocolNumber)
		if err != nil {
			return "", err
		}
		defer c.Close()
		b, err := io.ReadAll(c)
		return string(b), err
	}
	if got, err := open(git); got != "hello" {
		t.Errorf("the site: %q, %v", got, err)
	}
	where := func(name string) string {
		_, a := ask("udp", name, dnsmessage.TypeA)
		to, err := s.targets(t.Context(), netip.AddrPortFrom(a, 443))
		return fmt.Sprint(to, err != nil)
	}
	if got := where("crm.example.com."); got != "[198.51.100.1:443] false" {
		t.Errorf("a site on the internet: %s", got)
	}
	for _, name := range []string{"inner.example.com.", "self.example.com."} { // not shared
		if got := where(name); got != "[] true" {
			t.Errorf("%s leads to %s", name, got)
		}
	}
	config.Domains = []string{"example.org"}
	s.SetSites(config)
	if got, err := open(git); err == nil {
		t.Errorf("a removed site still answers %q", got)
	}
}

func TestStandInsRunOut(t *testing.T) {
	s := &Share{}
	s.SetSites(Sites{Range: netip.MustParsePrefix("198.19.128.0/22"), Domains: []string{"example.com"}})
	const size = 1021
	first, seen := s.sites.give("0.example.com"), map[netip.Addr]bool{}
	for i := range size {
		seen[s.sites.give(fmt.Sprintf("%d.example.com", i))] = true
	}
	if len(seen) != size || seen[s.sites.get().server()] || seen[netip.MustParseAddr("198.19.128.0")] {
		t.Fatalf("%d addresses", len(seen))
	}
	s.sites.give("0.example.com") // still needed
	old := s.sites.give("1.example.com")
	for i := range size - 2 {
		s.sites.give(fmt.Sprintf("%d.example.com", i+2))
	}
	s.sites.give("0.example.com")
	if a := s.sites.give("more.example.com"); a != old {
		t.Errorf("%s was taken, not %s", a, old)
	}
	if name, err := s.sites.name(first); name != "0.example.com" || err != nil {
		t.Errorf("a used address went to %q, %v", name, err)
	}
}
