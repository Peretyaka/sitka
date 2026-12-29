package dns

import (
	"context"
	"io"
	"net"
	"net/netip"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func query(t *testing.T, name string, kind dnsmessage.Type) []byte {
	t.Helper()
	b, err := (&dnsmessage.Message{Header: dnsmessage.Header{ID: 7}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(name), Type: kind, Class: dnsmessage.ClassINET}}}).Pack()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSites(t *testing.T) {
	// device answers every question with one address.
	device := func(addr string) Dial {
		return func(context.Context, string) (net.Conn, error) {
			here, there := net.Pipe()
			go func() {
				defer there.Close()
				b := make([]byte, 512)
				n, err := there.Read(b)
				if err == nil {
					there.Write(Respond(b[:n], dnsmessage.RCodeSuccess, netip.MustParseAddr(addr)))
				}
			}()
			return here, nil
		}
	}
	gone := func(context.Context, string) (net.Conn, error) { return nil, io.EOF }
	real, local := netip.MustParsePrefix("198.19.128.0/22"), netip.MustParsePrefix("198.19.4.0/22")
	s := &Server{}
	s.Set([]Zone{{"office", "acme", map[string]netip.Addr{"git": netip.MustParseAddr("10.7.0.1")}}})
	s.SetSites([]Site{
		{"example.com", device("198.19.129.7"), real, local},
		{"crm.example.com", device("198.19.128.9"), real, real},
		{"liar.example", device("203.0.113.1"), real, local},
		{"gone.example", gone, real, local},
	})
	const ok, fail, refused = dnsmessage.RCodeSuccess, dnsmessage.RCodeServerFailure, dnsmessage.RCodeRefused
	for _, c := range []struct {
		name string
		kind dnsmessage.Type
		code dnsmessage.RCode
		addr string
	}{
		{"example.com.", dnsmessage.TypeA, ok, "198.19.5.7"},
		{"WWW.Example.com.", dnsmessage.TypeA, ok, "198.19.5.7"},
		{"a.crm.example.com.", dnsmessage.TypeA, ok, "198.19.128.9"}, // the closest one
		{"example.com.", dnsmessage.TypeAAAA, ok, ""},
		{"notexample.com.", dnsmessage.TypeA, refused, ""},
		{"liar.example.", dnsmessage.TypeA, fail, ""}, // must not choose where people go
		{"gone.example.", dnsmessage.TypeA, fail, ""}, // must not open directly
		{"git.office.", dnsmessage.TypeA, ok, "10.7.0.1"},
	} {
		a, later := s.handle("udp", query(t, c.name, c.kind))
		if later != nil {
			a = later()
		}
		var m dnsmessage.Message
		if err := m.Unpack(a); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := ""
		if len(m.Answers) > 0 {
			got = netip.AddrFrom4(m.Answers[0].Body.(*dnsmessage.AResource).A).String()
		}
		if m.RCode != c.code || got != c.addr {
			t.Errorf("%s %v: got %v %s", c.name, c.kind, m.RCode, got)
		}
	}
}

func TestParseDomain(t *testing.T) {
	for in, want := range map[string]string{
		" *.CRM.Example.com. ": "crm.example.com", "bücher.example": "xn--bcher-kva.example", "git.corp.local": "git.corp.local",
		"me.github.io": "me.github.io", "com": "", "co.uk": "", "10.0.0.1": "", "git.office.sitka": "", "a b.com": "", "": "",
	} {
		if got, err := ParseDomain(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}
